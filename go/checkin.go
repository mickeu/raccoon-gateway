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
	Date     string             `json:"date"`
	Signed   []string           `json:"signed"` // stable account IDs; legacy phone values are accepted
	Failed   []string           `json:"failed"`
	At       string             `json:"at"`
	Errors   map[string]string  `json:"errors,omitempty"`
	Manual   []string           `json:"manual,omitempty"`   // 今日需人工过验证码领取
	Settled  []string           `json:"settled,omitempty"`  // 今日上游说没额度/已领，无需再动
	Worker   string             `json:"worker,omitempty"`   // 领取器版本，换了版本要重判闸门
	Attempts map[string]int     `json:"attempts,omitempty"` // 今日每号试过的次数
	Claimed  map[string]float64 `json:"claimed,omitempty"`  // 今日实际领到的积分
	Probe    string             `json:"probe,omitempty"`    // "manual" = 验证码闸门已确认，当天别再试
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
	out.Manual = nil
	for _, v := range r.Manual {
		if id := toID(v); id != "" && !seen[id] {
			seen[id] = true
			out.Manual = append(out.Manual, id)
		}
	}
	out.Settled = nil
	for _, v := range r.Settled {
		if id := toID(v); id != "" && !seen[id] {
			seen[id] = true
			out.Settled = append(out.Settled, id)
		}
	}
	if len(out.Attempts) > 0 {
		m := map[string]int{}
		for id, n := range out.Attempts {
			if nid := toID(id); nid != "" && n > m[nid] {
				m[nid] = n
			}
		}
		out.Attempts = m
	}
	if len(out.Claimed) > 0 {
		kept := map[string]float64{}
		for id, pts := range out.Claimed {
			if nid := toID(id); nid != "" {
				kept[nid] = pts
			}
		}
		out.Claimed = kept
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
		// 旧版只会走 HTTP，「manual」是那个结论。现在多了 WebView 这条路，
		// 旧结论作废，当天重新判定一次（只多一次探测）。
		marker := claimWorkerMarker()
		if r.Probe == "manual" || (marker != "" && r.Worker != marker) {
			r.Probe = ""
			r.Manual = nil
		}
		if marker != "" {
			r.Worker = marker
		}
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
		// 只继承「有领取记录」的 signed。旧版本只看 setting_info 成功就写
		// signed，那份名单会把 manual / settled 全过滤掉，必须丢弃。
		for _, id := range ckLast.Signed {
			if _, ok := ckLast.Claimed[id]; ok {
				seen[id] = true
			}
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
	// 人工领取名单：已被 signed 覆盖的不再算待办，同一业务日跨次调用要继承。
	manual := map[string]string{}
	if ckLast.Date == r.Date {
		for _, id := range ckLast.Manual {
			manual[id] = ckLast.Errors[id]
		}
	}
	for _, id := range r.Manual {
		manual[id] = r.Errors[id]
	}
	r.Manual = nil
	for id, msg := range manual {
		if !seen[id] {
			r.Manual = append(r.Manual, id)
			if r.Errors[id] == "" && msg != "" {
				r.Errors[id] = msg
			}
		}
	}
	sort.Strings(r.Manual)
	settled := map[string]bool{}
	if ckLast.Date == r.Date {
		for _, id := range ckLast.Settled {
			settled[id] = true
		}
	}
	for _, id := range r.Settled {
		settled[id] = true
	}
	r.Settled = nil
	for id := range settled {
		if !seen[id] {
			r.Settled = append(r.Settled, id)
		}
	}
	sort.Strings(r.Settled)
	if ckLast.Date == r.Date && len(ckLast.Claimed) > 0 {
		merged := map[string]float64{}
		for id, v := range ckLast.Claimed {
			merged[id] = v
		}
		for id, v := range r.Claimed {
			merged[id] = v
		}
		r.Claimed = merged
	}
	if r.Probe == "" && ckLast.Date == r.Date {
		r.Probe = ckLast.Probe
	}
	if ckLast.Date == r.Date && len(ckLast.Attempts) > 0 {
		merged := map[string]int{}
		for id, n := range ckLast.Attempts {
			merged[id] = n
		}
		for id, n := range r.Attempts {
			if n > merged[id] {
				merged[id] = n
			}
		}
		r.Attempts = merged
	}
	if len(r.Errors) == 0 {
		r.Errors = nil
	}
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

// 今天需要人工过验证码领取的账号；同一天内不再重复撞上游。
func manualToday() map[string]bool {
	d := bjNow().Format("2006-01-02")
	ckMu.Lock()
	defer ckMu.Unlock()
	out := map[string]bool{}
	if ckLast.Date != d {
		return out
	}
	for _, p := range ckLast.Manual {
		out[p] = true
	}
	return out
}

// 今天各账号实际领取到的积分合计与明细。
func claimedToday() (total float64, per map[string]float64) {
	d := bjNow().Format("2006-01-02")
	ckMu.Lock()
	defer ckMu.Unlock()
	per = map[string]float64{}
	if ckLast.Date != d {
		return 0, per
	}
	for id, v := range ckLast.Claimed {
		per[id] = v
		total += v
	}
	return total, per
}

func claimedTodayPer() map[string]float64 {
	_, per := claimedToday()
	return per
}

// 上游回「今天没额度/已领」的账号；同样不再重试。
func settledToday() map[string]bool {
	d := bjNow().Format("2006-01-02")
	ckMu.Lock()
	defer ckMu.Unlock()
	out := map[string]bool{}
	if ckLast.Date != d {
		return out
	}
	for _, p := range ckLast.Settled {
		out[p] = true
	}
	return out
}

// 领取失败计数：进程内即可，重启后重来也只多撞一次。
var (
	claimTryMu  sync.Mutex
	claimTries  = map[string]int{}
	claimTryDay string
)

func claimTryKey(day, id string) string {
	claimTryMu.Lock()
	defer claimTryMu.Unlock()
	if claimTryDay != day {
		claimTries = map[string]int{}
		claimTryDay = day
	}
	return day + ":" + id
}

func claimTryCount(day, id string) int {
	k := claimTryKey(day, id)
	claimTryMu.Lock()
	defer claimTryMu.Unlock()
	return claimTries[k]
}

func claimTryBump(day, id string) {
	k := claimTryKey(day, id)
	claimTryMu.Lock()
	defer claimTryMu.Unlock()
	claimTries[k]++
}

// 当天账单里有正收入，就当这个号已经领到——人工领完不会通知网关。
// 必须按业务日比对，隔夜的缓存不能被当成今天的入账。
func claimedByIncome(id string) bool {
	f := creditAccountFields(id)
	return f.Income.Known && f.Income.Date == bjNow().Format("2006-01-02") && f.Income.Value > 0
}

// 当天已经确认要人工过验证码时，后续账号直接判 manual，不再各撞一次风控。
func checkinClaim(ctx context.Context, token string) claimOutcome {
	d := bjNow().Format("2006-01-02")
	ckMu.Lock()
	probe := ckLast.Probe
	if ckLast.Date != d {
		probe = ""
	}
	ckMu.Unlock()
	_ = probe
	// 宿主有 WebView 就直接交给它：HTTP 那条必定被验证码挡回，省一次请求。
	if probe == "web_ok" || nativeClaimAvailable() {
		return claimOutcome{State: claimManual, Msg: "交给 WebView 领取"}
	}
	return claimDaily(ctx, token)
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
	// 旧的「已签到」记录不能当凭证：那份记录只看 setting_info 成功，
	// 正是「显示已签、积分没涨」的来源。只有真入账过才跳过。
	if _, ok := claimedTodayPer()[id]; ok {
		return nil
	}
	if claimedByIncome(id) {
		return nil
	}
	if manualToday()[id] {
		return nil
	}
	if settledToday()[id] {
		return nil
	}
	// 重试不设上限：领到为止（Attempts 只做统计）。
	p.mu.Lock()
	present := p.phonePresentLocked(phone)
	p.mu.Unlock()
	if !present {
		return fmt.Errorf("account removed")
	}
	tok, err := p.token(ctx, phone)
	out := claimOutcome{State: claimFailed}
	usedNative := false
	if err == nil {
		// setting_info 照旧踩一脚：老账号、部分端上它仍会自动发放。
		if err = checkinOne(ctx, tok); err == nil {
			out = checkinClaim(ctx, tok)
			// HTTP 直接被验证码拦下时，让宿主 WebView 走真实页面领取。
			if out.State == claimManual {
				if res, ok := nativeClaim(ctx, id, phone, tok); ok {
					usedNative = true
					out = res
				}
			}
		}
	}
	rec := checkinRecord{Date: day, At: bjNow().Format("15:04:05")}
	switch {
	case err != nil:
		rec.Failed = []string{id}
		rec.Errors = map[string]string{id: clip(err.Error(), 140)}
	case out.State == claimGranted:
		rec.Signed = []string{id}
		rec.Claimed = map[string]float64{id: out.Points}
		if usedNative {
			rec.Probe = "web_ok"
		}
		logf("领取 %s +%.0f 分", maskPhone(phone), out.Points)
	case out.State == claimManual:
		rec.Manual = []string{id}
		rec.Errors = map[string]string{id: clip(out.Msg, 140)}
		rec.Probe = "web_failed"
		logf("领取 %s 需验证码：%s", maskPhone(phone), clip(out.Msg, 60))
	case out.State == claimFailed:
		rec.Failed = []string{id}
		rec.Errors = map[string]string{id: clip(out.Msg, 140)}
		if usedNative {
			// WebView 也过不去：今天到此为止，别让 18 个号各耗 90 秒。
			rec.Probe = "web_failed"
		}
		logf("领取 %s 失败：%s", maskPhone(phone), clip(out.Msg, 80))
	default: // already：上游说今天没额度/已领，别再重试
		rec.Settled = []string{id}
	}
	if err == nil && out.State == claimFailed {
		rec.Attempts = map[string]int{id: attemptCount(id) + 1}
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
		// 白天随时补；凌晨上游账单未同步，等 08:00 之后再跑。
		if bjNow().Hour() >= 8 && checkinStatus()["resolved"] != true {
			runCheckin(ctx, false)
			// 还有漏网的就快点补：等 10 分钟再试，用户早上看到的就是「没签」。
			if !waitContext(ctx, 3*time.Minute) {
				return
			}
			continue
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
	manual := manualToday()
	settled := settledToday()
	claimPer := claimedTodayPer()
	missing := make([]string, 0, len(phones))
	needs := make([]string, 0, len(phones))
	granted, doneCount := 0, 0
	for _, ph := range phones {
		id := accountID(ph)
		// 只有「领到过」或「当天真有入账」才算已领；旧记录的 signed 不算凭证。
		if claimPer[id] > 0 || claimedByIncome(id) {
			granted++
			doneCount++
			continue
		}
		if manual[id] {
			needs = append(needs, maskPhone(ph))
			continue
		}
		if settled[id] {
			doneCount++
			continue
		}
		missing = append(missing, maskPhone(ph))
	}
	claimTotal, claimPer := claimedToday()
	ckMu.Lock()
	at := ckLast.At
	date := ckLast.Date
	probe := ckLast.Probe
	errors := map[string]string{}
	if date == bjNow().Format("2006-01-02") {
		for id, e := range ckLast.Errors {
			errors[id] = e
		}
	}
	ckMu.Unlock()
	return map[string]any{
		"date":           bjNow().Format("2006-01-02"),
		"total":          len(phones),
		"signed":         granted,
		"settled":        doneCount - granted,
		"missing":        missing,
		"manual":         needs,
		"manual_count":   len(needs),
		"claimed_points": claimTotal,
		"claimed":        claimPer,
		"probe":          probe,
		"at":             at,
		"last_date":      date,
		"errors":         errors,
		// resolved：今天我们这边没活干了（含已判定要人工领的），用来停掉重试。
		"resolved": len(missing) == 0,
		"ok":       len(missing) == 0 && len(needs) == 0,
	}
}

const claimMaxAttempts = 3

// 今日该号已试过的领取次数（落盘，重启不丢）。
func attemptCount(id string) int {
	d := bjNow().Format("2006-01-02")
	ckMu.Lock()
	defer ckMu.Unlock()
	if ckLast.Date != d {
		return 0
	}
	return ckLast.Attempts[id]
}
