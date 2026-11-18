package main

// checkin.go — 每日签到与漏签检测。
//
// 按业务日和稳定账号 ID 合并成功记录，只对未确认成功的账号补跑。
// 每天 08:00 后只要还有账号没签成功就重试，App 冷启时也会补一次。
import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// 签到状态落盘：既避免重启后重复打扰上游，也用来判断今天谁漏了。
type checkinRecord struct {
	Date   string            `json:"date"`
	Signed []string          `json:"signed"` // stable account IDs; legacy phone values are accepted
	Failed []string          `json:"failed"`
	At     string            `json:"at"`
	Errors map[string]string `json:"errors,omitempty"`
}

var (
	ckMu           sync.Mutex
	ckLast         checkinRecord
	dataDir        = "."
	checkinRunMu   sync.Mutex
	checkinFlights = map[string]*checkinFlight{}
)

func normalizeCheckinIDs(r checkinRecord) checkinRecord {
	if pool == nil {
		return r
	}
	phones := pool.phonesSnapshot()
	toID := func(v string) string {
		if strings.HasPrefix(v, "a_") && len(v) == 34 {
			return v
		}
		for _, ph := range phones {
			if v == ph || v == accountID(ph) {
				return accountID(ph)
			}
		}
		return ""
	}
	seen := map[string]bool{}
	out := r
	out.Signed = nil
	for _, v := range r.Signed {
		if id := toID(v); id != "" && !seen[id] {
			seen[id] = true
			out.Signed = append(out.Signed, id)
		}
	}
	out.Failed = nil
	for _, v := range r.Failed {
		if id := toID(v); id != "" && !seen[id] {
			out.Failed = append(out.Failed, id)
		}
	}
	return out
}

func ckPath() string { return filepath.Join(dataDir, "checkin_state.json") }

func loadCheckin() {
	b, err := os.ReadFile(ckPath())
	if err != nil {
		return
	}
	var r checkinRecord
	if json.Unmarshal(b, &r) == nil {
		ckMu.Lock()
		ckLast = normalizeCheckinIDs(r)
		ckMu.Unlock()
	}
}

func saveCheckin(r checkinRecord) error {
	ckMu.Lock()
	defer ckMu.Unlock()
	if r.Date != bjNow().Format("2006-01-02") {
		return fmt.Errorf("checkin date changed")
	}
	r = normalizeCheckinIDs(r)
	seen := map[string]bool{}
	if ckLast.Date == r.Date {
		for _, id := range ckLast.Signed {
			seen[id] = true
		}
	}
	for _, id := range r.Signed {
		seen[id] = true
	}
	r.Signed = nil
	for id := range seen {
		r.Signed = append(r.Signed, id)
	}
	sort.Strings(r.Signed)
	failures := map[string]string{}
	if ckLast.Date == r.Date {
		for _, id := range ckLast.Failed {
			failures[id] = ckLast.Errors[id]
		}
	}
	for _, id := range r.Failed {
		failures[id] = r.Errors[id]
	}
	r.Failed = nil
	r.Errors = map[string]string{}
	for id, msg := range failures {
		if !seen[id] {
			r.Failed = append(r.Failed, id)
			r.Errors[id] = msg
		}
	}
	sort.Strings(r.Failed)
	b, err := json.MarshalIndent(r, "", "  ")
	if err == nil {
		err = atomicWrite(ckPath(), b)
	}
	if err != nil {
		return err
	}
	ckLast = r
	return nil
}

// 今天（北京时区）已签成功的账号集合；跨天后自动视为空。
func signedToday() map[string]bool {
	now := bjNow()
	d := now.Format("2006-01-02")
	ckMu.Lock()
	defer ckMu.Unlock()
	out := map[string]bool{}
	if ckLast.Date != d {
		return out
	}
	for _, p := range ckLast.Signed {
		out[p] = true
	}
	return out
}

type checkinFlight struct {
	done chan struct{}
	err  error
}

// One in-flight operation per stable account/day, sharing failures as well as success.
func checkinAccount(ctx context.Context, p *Pool, phone string) (result error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	day := bjNow().Format("2006-01-02")
	id := accountID(phone)
	key := p.dir + ":" + day + ":" + id
	checkinRunMu.Lock()
	if f := checkinFlights[key]; f != nil {
		checkinRunMu.Unlock()
		select {
		case <-f.done:
			return f.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f := &checkinFlight{done: make(chan struct{})}
	checkinFlights[key] = f
	checkinRunMu.Unlock()
	defer func() {
		checkinRunMu.Lock()
		f.err = result
		delete(checkinFlights, key)
		close(f.done)
		checkinRunMu.Unlock()
	}()
	if signedToday()[id] {
		return nil
	}
	p.mu.Lock()
	present := p.phonePresentLocked(phone)
	p.mu.Unlock()
	if !present {
		return fmt.Errorf("account removed")
	}
	tok, err := p.token(ctx, phone)
	if err == nil {
		err = checkinOne(ctx, tok)
	}
	rec := checkinRecord{Date: day, At: bjNow().Format("15:04:05")}
	if err != nil {
		rec.Failed = []string{id}
		rec.Errors = map[string]string{id: clip(err.Error(), 140)}
	} else {
		rec.Signed = []string{id}
	}
	if saveErr := saveCheckin(rec); saveErr != nil {
		return fmt.Errorf("checkin persistence: %w", saveErr)
	}
	return err
}

// Confirmed successes are never replayed, even for a manual refresh.
func runCheckin(ctx context.Context, force bool) (okCount, total int) {
	p := pool
	if p == nil {
		return
	}
	phones := p.phonesSnapshot()
	total = len(phones)
	for _, ph := range phones {
		if err := checkinAccount(ctx, p, ph); err == nil {
			okCount++
		}
	}
	return
}

// 漏签检测：每天 08:00 之后仍有未签账号才动手，凌晨不打扰上游。
func checkinLoop(ctx context.Context) {
	if !waitContext(ctx, 25*time.Second) {
		return
	}
	for {
		if bjNow().Hour() >= 8 && checkinStatus()["ok"] != true {
			runCheckin(ctx, false)
		}
		if !waitContext(ctx, 10*time.Minute) {
			return
		}
	}
}

// 供 /panel/api/checkin_status 使用。
func checkinStatus() map[string]any {
	phones := []string{}
	if pool != nil {
		phones = pool.phonesSnapshot()
	}
	signed := signedToday()
	missing := make([]string, 0, len(phones))
	for _, ph := range phones {
		if !signed[accountID(ph)] {
			missing = append(missing, maskPhone(ph))
		}
	}
	ckMu.Lock()
	at := ckLast.At
	date := ckLast.Date
	errors := map[string]string{}
	if date == bjNow().Format("2006-01-02") {
		for id, e := range ckLast.Errors {
			errors[id] = e
		}
	}
	ckMu.Unlock()
	return map[string]any{
		"date":      bjNow().Format("2006-01-02"),
		"total":     len(phones),
		"signed":    len(phones) - len(missing),
		"missing":   missing,
		"at":        at,
		"last_date": date,
		"errors":    errors,
		"ok":        len(missing) == 0,
	}
}
