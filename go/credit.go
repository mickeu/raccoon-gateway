package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// 今日积分概览：签到收入、消费、剩余可用。
type dayCredit struct {
	Fields       creditFields  `json:"fields"`
	Legacy       *creditLegacy `json:"legacy,omitempty"`
	Points       float64       `json:"points"`
	UsedToday    float64       `json:"used_today"`
	CheckinToday float64       `json:"checkin_today"`
	Accounts     int           `json:"accounts"`
	Errors       []string      `json:"errors,omitempty"`
	Updated      string        `json:"updated"`
	// Stale=true 表示这是上次运行落盘的旧值，后台正在补刷新。
	Stale         bool   `json:"stale,omitempty"`
	Date          string `json:"date"`
	Known         bool   `json:"known"`
	AccountsOK    int    `json:"accounts_ok"`
	WindowLimited bool   `json:"window_limited"`
}

const (
	creditTTL    = 3 * time.Minute
	creditWorker = 4
)

var bjLoc = time.FixedZone("Asia/Shanghai", 8*3600)

// 上游按北京时间算「今天」，本地时区无关。
func bjNow() time.Time { return time.Now().In(bjLoc) }

var (
	creditMu    sync.Mutex
	creditCache dayCredit
	creditAt    time.Time
	// 每账号当日收支，账号页要用；和 creditCache 一起更新。
	creditPer map[string]struct{ Earned, Spent float64 }
)

// 上游只认这几个头，带 UA 是为了不被风控当脚本。
func creditGet(ctx context.Context, path, token string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Origin", "https://xiaohuanxiong.com")
	req.Header.Set("Referer", "https://xiaohuanxiong.com/")
	req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15")
	resp, err := upstreamClient(ctx, 25*time.Second).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(body) > 4<<20 {
		return nil, fmt.Errorf("credit response too large")
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return body, nil
}

// 单账号：余额 + 今日收入/支出。
// 上游账单默认按时间倒序只回最近 100 条，消耗高峰会把当天的「每日积分发放」挤出窗口
// 导致收入恒 0，所以两类分开取：income 全天精确；expense 按 bill_id 增量累加。
func (p *Pool) creditOne(ctx context.Context, phone, tok string) (balance, income, spent float64, err error) {
	return p.creditOneDay(ctx, phone, tok, bjNow().Format("2006-01-02"))
}
func (p *Pool) creditOneDay(ctx context.Context, phone, tok, today string) (balance, income, spent float64, err error) {
	bal, berr := fetchBalance(ctx, tok)
	if berr != nil {
		return 0, 0, 0, berr
	}
	balance = bal
	in, ierr := p.billSum(ctx, tok, "income", today)
	if ierr != nil {
		return 0, 0, 0, ierr
	}
	income = in
	spent, err = p.spentTrack(ctx, phone, tok, today)
	return
}

// creditItems 取某类账单条目（上游硬上限 100 条，offset 无效）。
func creditItems(ctx context.Context, tok, typ string) ([]map[string]any, error) {
	url := pointsBase + "/bills?paging.limit=100&paging.offset=0"
	if typ != "" { // 空 typ = 收入支出混排，面板「流水」页要的就是全部
		url = pointsBase + "/bills?type=" + typ + "&paging.limit=100&paging.offset=0"
	}
	body, err := creditGet(ctx, url, tok)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, fmt.Errorf("empty bills response")
	}
	if err := creditResponseStatus(m); err != nil {
		return nil, err
	}
	d, _ := m["data"].(map[string]any)
	var arr []any
	found := false
	for _, k := range []string{"list", "items", "records"} {
		if v, ok := d[k].([]any); ok {
			arr = v
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("bills missing list")
	}
	out := make([]map[string]any, 0, len(arr))
	for _, it := range arr {
		im, ok := it.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("bill item must be an object")
		}
		if _, err := creditNumber(im["points"]); err != nil {
			return nil, err
		}
		if _, err := billDate(im); err != nil {
			return nil, err
		}
		out = append(out, im)
	}
	return out, nil
}

func creditNumber(v any) (float64, error) {
	n, ok := v.(float64)
	if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, fmt.Errorf("points must be a finite JSON number")
	}
	return n, nil
}
func validCreditDate(s string) bool {
	t, err := time.ParseInLocation("2006-01-02", s, bjLoc)
	return err == nil && t.Format("2006-01-02") == s
}
func billDate(im map[string]any) (string, error) {
	for _, k := range []string{"created_at", "create_time", "time", "created"} {
		v, exists := im[k]
		if !exists {
			continue
		}
		s, ok := v.(string)
		if !ok {
			return "", fmt.Errorf("bill date must be string")
		}
		if validCreditDate(s) {
			return s, nil
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t.In(bjLoc).Format("2006-01-02"), nil
		}
		for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
			if t, err := time.ParseInLocation(layout, s, bjLoc); err == nil {
				return t.Format("2006-01-02"), nil
			}
		}
		return "", fmt.Errorf("invalid bill date")
	}
	return "", fmt.Errorf("bill missing date")
}
func billDay(im map[string]any) string { d, _ := billDate(im); return d }

func (p *Pool) billSum(ctx context.Context, tok, typ, today string) (float64, error) {
	if !validCreditDate(today) {
		return 0, fmt.Errorf("invalid business date")
	}
	items, err := creditItems(ctx, tok, typ)
	if err != nil {
		return 0, err
	}
	var sum float64
	for _, im := range items {
		if billDay(im) != today {
			continue
		}
		n, _ := creditNumber(im["points"])
		sum += n
	}
	if math.IsInf(sum, 0) {
		return 0, fmt.Errorf("bill sum overflow")
	}
	if sum < 0 {
		sum = -sum
	}
	return sum, nil
}

// 支出增量累加：单次窗口 100 条，按 bill_id 去重后多次刷新可拼出全天。
type spendRec struct {
	Date  string   `json:"date"`
	Total float64  `json:"total"`
	Seen  []string `json:"seen"`
}

var spendMu sync.Mutex

func spendPath() string { return filepath.Join(dataDir, "credit_spend.json") }

func (p *Pool) spentTrack(ctx context.Context, phone, tok, today string) (float64, error) {
	items, err := creditItems(ctx, tok, "expense")
	if err != nil {
		return 0, err
	}
	spendMu.Lock()
	defer spendMu.Unlock()
	total, raw, err := p.prepareSpent(phone, today, items)
	if err != nil {
		return 0, err
	}
	if err = atomicWrite(filepath.Join(p.dir, "credit_spend.json"), raw); err != nil {
		return 0, err
	}
	return total, nil
}
func (p *Pool) prepareSpent(phone, today string, items []map[string]any) (float64, []byte, error) {
	if !validCreditDate(today) {
		return 0, nil, fmt.Errorf("invalid ledger date")
	}
	all := map[string]*spendRec{}
	path := filepath.Join(p.dir, "credit_spend.json")
	if b, e := os.ReadFile(path); e == nil {
		if err := json.Unmarshal(b, &all); err != nil {
			return 0, nil, err
		}
		if all == nil {
			return 0, nil, fmt.Errorf("null spend ledger")
		}
		var obj map[string]map[string]any
		if json.Unmarshal(b, &obj) != nil {
			return 0, nil, fmt.Errorf("invalid ledger fields")
		}
		for _, v := range obj {
			if _, err := creditNumber(v["total"]); err != nil {
				return 0, nil, err
			}
		}

	} else if !os.IsNotExist(e) {
		return 0, nil, e
	}
	for _, v := range all {
		if v == nil || !validCreditDate(v.Date) || math.IsNaN(v.Total) || math.IsInf(v.Total, 0) || v.Total < 0 {
			return 0, nil, fmt.Errorf("invalid spend ledger")
		}
	}
	idKey := accountID(phone)
	rec := all[idKey]
	if rec == nil {
		rec = all[phone]
		delete(all, phone)
	}
	if rec == nil || rec.Date != today {
		rec = &spendRec{Date: today}
		all[idKey] = rec
	}
	seen := make(map[string]bool, len(rec.Seen))
	for _, id := range rec.Seen {
		if id == "" || seen[id] {
			return 0, nil, fmt.Errorf("invalid ledger seen IDs")
		}
		seen[id] = true
	}
	for _, im := range items {
		if billDay(im) != today {
			continue
		}
		id, _ := im["bill_id"].(string)
		if id == "" {
			return 0, nil, fmt.Errorf("expense missing bill_id")
		}
		if seen[id] {
			continue
		}
		if pts, _ := creditNumber(im["points"]); pts < 0 {
			rec.Total += -pts
		}
		if id != "" {
			seen[id] = true
			rec.Seen = append(rec.Seen, id)
		}
	}
	all[idKey] = rec
	if math.IsInf(rec.Total, 0) {
		return 0, nil, fmt.Errorf("spend overflow")
	}
	b, err := json.Marshal(all)
	return rec.Total, b, err
}

// 今日签到：踩 setting_info 让上游发放当日积分（幂等，重复调不多给）。
func (p *Pool) triggerCheckin(ctx context.Context, phone, tok string) {
	if tok == "" {
		return
	}
	_ = checkinAccount(ctx, p, phone)
}

// 汇总所有账号；refresh=false 且缓存未过期时直接返缓存。
type creditField struct {
	Value   float64 `json:"value"`
	Known   bool    `json:"known"`
	Date    string  `json:"date"`
	Updated string  `json:"updated"`
	Error   string  `json:"error,omitempty"`
	Legacy  bool    `json:"legacy,omitempty"`
}
type creditFields struct {
	Balance creditField `json:"balance"`
	Income  creditField `json:"income"`
	Expense creditField `json:"expense"`
}
type creditAccount struct {
	Date                   string       `json:"date"`
	Balance, Earned, Spent float64      // v1 snapshot compatibility only
	Fields                 creditFields `json:"fields"`
}
type creditLegacy struct {
	Date                  string `json:"date"`
	Points, Earned, Spent float64
	Boundary              string `json:"boundary"`
}

var creditLast = map[string]creditAccount{}
var creditFlightMu sync.Mutex
var creditFlight chan struct{}

func mergeCreditField(old creditField, value float64, err error, date, updated string) creditField {
	if err == nil {
		return creditField{Value: value, Known: true, Date: date, Updated: updated}
	}
	if old.Date != date {
		old = creditField{Date: date}
	}
	old.Error = clip(err.Error(), 140)
	return old
}
func sumCreditField(dst *creditField, f creditField, date string) {
	if f.Known && f.Date == date {
		dst.Value += f.Value
		if dst.Updated == "" || f.Updated < dst.Updated {
			dst.Updated = f.Updated
		}
	} else {
		dst.Known = false
		dst.Updated = ""
	}
	if math.IsInf(dst.Value, 0) {
		dst.Known = false
		dst.Value = 0
		dst.Error = "aggregate overflow"
	}
	if f.Error != "" {
		dst.Error = "one or more accounts failed"
	}
}
func (p *Pool) creditToday(ctx context.Context, refresh, doCheckin bool) dayCredit {
	if p != pool || ctx.Err() != nil {
		return dayCredit{Stale: true, Errors: []string{"credit canceled or old pool"}}
	}
	if rt := runtimeFromContext(ctx); rt != nil && (rt.pool != p || rt.ctx.Err() != nil) {
		return dayCredit{Stale: true, Errors: []string{"credit generation mismatch"}}
	}
	loadCreditSnap()
	var done chan struct{}
	for {
		creditFlightMu.Lock()
		if creditFlight == nil {
			done = make(chan struct{})
			creditFlight = done
			creditFlightMu.Unlock()
			break
		}
		flight := creditFlight
		creditFlightMu.Unlock()
		select {
		case <-flight:
		case <-ctx.Done():
		}
		creditMu.Lock()
		c, invalid := creditCache, creditNeedsRefresh
		creditMu.Unlock()
		if ctx.Err() != nil {
			c.Known = false
			c.Stale = true
			c.Errors = append(append([]string(nil), c.Errors...), "refresh canceled")
			return c
		}
		// A synchronous leader may have discarded an obsolete configuration.
		// Elect a replacement rather than treating its completion as a refresh.
		if !invalid || p != pool {
			return c
		}
		if rt := runtimeFromContext(ctx); rt != nil && (rt.pool != p || rt.ctx.Err() != nil) {
			return dayCredit{Stale: true, Errors: []string{"credit generation mismatch"}}
		}
	}
	defer func() { creditFlightMu.Lock(); close(done); creditFlight = nil; creditFlightMu.Unlock() }()
	today := bjNow().Format("2006-01-02")
	creditMu.Lock()
	if !refresh && !creditNeedsRefresh && creditCache.Date == today && !creditAt.IsZero() && time.Since(creditAt) < creditTTL {
		c := creditCache
		creditMu.Unlock()
		return c
	}
	previous := make(map[string]creditAccount, len(creditLast))
	for id, v := range creditLast {
		previous[id] = v
	}
	legacy := creditCache.Legacy
	creditMu.Unlock()
	p.mu.Lock()
	phones := append([]string(nil), p.phones...)
	version := p.version
	p.mu.Unlock()
	type attempt struct {
		fields     creditFields
		expenses   []map[string]any
		expenseErr error
	}
	attempts := map[string]attempt{}
	updated := bjNow().Format(time.RFC3339Nano)
	for _, ph := range phones {
		if ctx.Err() != nil {
			break
		}
		id := accountID(ph)
		old := previous[id].Fields
		tok, tokenErr := p.token(ctx, ph)
		var bal, in float64
		berr, ierr, eerr := tokenErr, tokenErr, tokenErr
		var items []map[string]any
		if tokenErr == nil {
			bal, berr = fetchBalance(ctx, tok)
			if ctx.Err() == nil {
				in, ierr = p.billSum(ctx, tok, "income", today)
			} else {
				ierr = ctx.Err()
			}
			if ctx.Err() == nil {
				items, eerr = creditItems(ctx, tok, "expense")
			} else {
				eerr = ctx.Err()
			}
		}
		attempts[id] = attempt{creditFields{Balance: mergeCreditField(old.Balance, bal, berr, today, updated), Income: mergeCreditField(old.Income, in, ierr, today, updated)}, items, eerr}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	creditMu.Lock()
	defer creditMu.Unlock()
	rt := runtimeFromContext(ctx)
	if bjNow().Format("2006-01-02") != today || ctx.Err() != nil || version != p.version || pool != p || (rt != nil && (rt.pool != p || rt.ctx.Err() != nil)) {
		c := creditCache
		c.Known = false
		c.Stale = true
		c.Errors = append(append([]string(nil), c.Errors...), "refresh canceled, generation/pool or business date changed")
		return c
	}
	checkCommit := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if bjNow().Format("2006-01-02") != today || pool != p || version != p.version {
			return fmt.Errorf("credit batch expired")
		}
		if rt != nil && rt.ctx.Err() != nil {
			return rt.ctx.Err()
		}
		return nil
	}
	out := dayCredit{Accounts: len(phones), Date: today, Known: true, WindowLimited: true, Updated: updated, Legacy: legacy}
	zero := creditField{Known: true, Date: today, Updated: updated}
	out.Fields = creditFields{zero, zero, zero}
	pending := map[string]creditAccount{}
	per := map[string]struct{ Earned, Spent float64 }{}
	// The identity barrier is held through ledger and snapshot commits.
	spendMu.Lock()
	for _, ph := range phones {
		id := accountID(ph)
		a := attempts[id]
		old := previous[id].Fields
		var spent float64
		if a.expenseErr == nil {
			var raw []byte
			spent, raw, a.expenseErr = p.prepareSpent(ph, today, a.expenses)
			if a.expenseErr == nil {
				a.expenseErr = atomicWriteChecked(filepath.Join(p.dir, "credit_spend.json"), raw, checkCommit)
			}
		}
		a.fields.Expense = mergeCreditField(old.Expense, spent, a.expenseErr, today, updated)
		fresh := true
		for _, f := range []creditField{a.fields.Balance, a.fields.Income, a.fields.Expense} {
			if f.Error != "" {
				out.Errors = append(out.Errors, maskPhone(ph)+": "+f.Error)
				out.Stale = true
				fresh = false
			}
		}
		if fresh {
			out.AccountsOK++
		}
		sumCreditField(&out.Fields.Balance, a.fields.Balance, today)
		sumCreditField(&out.Fields.Income, a.fields.Income, today)
		sumCreditField(&out.Fields.Expense, a.fields.Expense, today)
		pending[id] = creditAccount{Date: today, Fields: a.fields}
		if a.fields.Income.Known && a.fields.Expense.Known {
			per[id] = struct{ Earned, Spent float64 }{a.fields.Income.Value, a.fields.Expense.Value}
		}
	}
	spendMu.Unlock()
	out.Points, out.CheckinToday, out.UsedToday = out.Fields.Balance.Value, out.Fields.Income.Value, out.Fields.Expense.Value
	out.Known = out.Fields.Balance.Known && out.Fields.Income.Known && out.Fields.Expense.Known
	if err := checkCommit(); err != nil {
		c := creditCache
		c.Stale = true
		c.Known = false
		c.Errors = append(append([]string(nil), c.Errors...), "credit batch expired before publication")
		return c
	}
	ids := make([]string, 0, len(phones))
	for _, ph := range phones {
		ids = append(ids, accountID(ph))
	}
	// Keep successful observations even when persistence fails, and report that failure.
	raw, err := json.Marshal(creditSnap{IDs: ids, Version: 2, At: time.Now().Unix(), Cache: out, Per: per, Last: pending})
	if err == nil {
		err = atomicWriteChecked(filepath.Join(p.dir, "credit_snapshot.json"), raw, checkCommit)
	}
	if err != nil {
		out.Errors = append(out.Errors, "snapshot persistence failed")
		out.Stale = true
	}
	if e := checkCommit(); e != nil {
		c := creditCache
		c.Stale = true
		c.Known = false
		c.Errors = append(append([]string(nil), c.Errors...), "credit batch canceled before publication")
		return c
	}
	creditLast, creditCache, creditAt, creditPer = pending, out, time.Now(), per
	creditNeedsRefresh = false
	return out
}

// 快照落盘：iOS 会在后台把 App 挂起甚至杀掉，纯内存缓存一冷就回零值，
// 面板要等一轮上游刷新（蜂窝下 18 账号 × 3 次调用可达 15-30 秒）才出数字。
// 落盘后首屏立刻能显示上次的值，标记 stale 让前端加密轮询等新值。
type creditSnap struct {
	IDs     []string                                   `json:"account_ids,omitempty"`
	Version int                                        `json:"version,omitempty"`
	At      int64                                      `json:"at"`
	Cache   dayCredit                                  `json:"cache"`
	Per     map[string]struct{ Earned, Spent float64 } `json:"per"`
	Last    map[string]creditAccount                   `json:"last,omitempty"`
}

func creditSnapPath() string { return filepath.Join(dataDir, "credit_snapshot.json") }

func saveCreditSnap(c dayCredit, per map[string]struct{ Earned, Spent float64 }) error {
	b, err := json.Marshal(creditSnap{Version: 2, At: time.Now().Unix(), Cache: c, Per: per, Last: creditLast})
	if err != nil {
		return err
	}
	return atomicWrite(creditSnapPath(), b)
}

var creditSnapOnce sync.Once

// Account identity invalidation overrides TTL without discarding proven history.
var creditNeedsRefresh bool

// 冷启动只读一次；内存里已有更新数据时不覆盖。
func loadCreditSnap() {
	creditSnapOnce.Do(func() {
		b, err := os.ReadFile(creditSnapPath())
		if err != nil {
			return
		}
		s, err := decodeCreditSnap(b)
		needsRefresh := false
		if err == nil && s.Version == 2 && pool != nil {
			current := map[string]bool{}
			for _, ph := range pool.phonesSnapshot() {
				current[accountID(ph)] = true
			}
			match := len(s.IDs) == len(current)
			for _, id := range s.IDs {
				if !current[id] {
					match = false
				}
				delete(current, id)
			}
			if !match || len(current) != 0 {
				needsRefresh = true
				s.Cache.Stale = true
				s.Cache.Known = false
				s.Cache.Fields = creditFields{}
				s.Cache.Errors = append(s.Cache.Errors, "snapshot account set differs; refresh required")
			}
		}
		creditMu.Lock()
		defer creditMu.Unlock()
		if !creditAt.IsZero() {
			return
		}
		if err != nil {
			creditCache.Stale = true
			creditCache.Errors = []string{"invalid credit snapshot"}
			return
		}
		s.Cache.Stale = true
		if creditNeedsRefresh {
			// An account edit may have invalidated the aggregate while this
			// snapshot was being read. Never restore its old known fields.
			s.Cache.Known = false
			s.Cache.Fields = creditFields{}
			s.Cache.Errors = append(s.Cache.Errors, "account configuration changed; refresh required")
		}
		creditCache, creditPer, creditLast = s.Cache, s.Per, s.Last
		creditAt = time.Unix(s.At, 0)
		creditNeedsRefresh = creditNeedsRefresh || needsRefresh

	})
}

// earnedTodayOf / spentTodayOf 读最近一次 creditToday 的每账号结果（可能为空）。
func earnedTodayOf(masked string) float64 {
	creditMu.Lock()
	defer creditMu.Unlock()
	for ph, v := range creditPer {
		if ph == masked && creditCache.Date == bjNow().Format("2006-01-02") {
			return v.Earned
		}
	}
	return 0
}

func spentTodayOf(masked string) float64 {
	creditMu.Lock()
	defer creditMu.Unlock()
	for ph, v := range creditPer {
		if ph == masked && creditCache.Date == bjNow().Format("2006-01-02") {
			return v.Spent
		}
	}
	return 0
}

// creditCached 只读缓存，绝不打上游：面板首屏和定时轮询都走它。
//
// creditToday 冷启动要串 18 个账号 × 3 次上游（余额/收入/支出），实测 15 秒级，
// 直接放进 HTTP 处理里会把面板卡死。这里改为：缓存有值就给缓存，没值立即返回零值，
// 同时后台补一次。所有「够用就行」的展示口径都用它，只有用户点「刷新」才强制同步。
func (p *Pool) creditCached(ctx context.Context) dayCredit {
	if p != pool || ctx.Err() != nil {
		return dayCredit{Stale: true, Errors: []string{"credit request canceled or old pool"}}
	}
	if rt := runtimeFromContext(ctx); rt != nil && (rt.pool != p || rt.ctx.Err() != nil) {
		return dayCredit{Stale: true, Errors: []string{"credit generation mismatch"}}
	}
	loadCreditSnap() // 冷启动先读上次落盘的值，别回零值
	creditMu.Lock()
	if !creditAt.IsZero() {
		c, at, needsRefresh := creditCache, creditAt, creditNeedsRefresh
		creditMu.Unlock()
		// 过期就顺带后台续期，不阻塞返回。
		if needsRefresh || time.Since(at) >= creditTTL || c.Date != bjNow().Format("2006-01-02") {
			c.Stale = true
			if c.Date != bjNow().Format("2006-01-02") {
				c.Known = false
				c.Fields.Balance.Known = false
				c.Fields.Income.Known = false
				c.Fields.Expense.Known = false
			}
			p.kickCreditRefresh(ctx)
		}
		return c
	}
	creditMu.Unlock()
	p.kickCreditRefresh(ctx)
	return dayCredit{Accounts: p.count(), Updated: "刷新中", Stale: true}
}

var creditRefreshing int32

// Startup and account-edit admission use the same invalidation predicate as
// reads. No timer/TTL delay is appropriate for an explicitly mismatched pool.
func (p *Pool) refreshInvalidCredit(ctx context.Context) {
	if p == nil || p != pool || ctx.Err() != nil {
		return
	}
	loadCreditSnap()
	creditMu.Lock()
	needsRefresh := creditNeedsRefresh
	creditMu.Unlock()
	if needsRefresh {
		p.kickCreditRefresh(ctx)
	}
}

// The scheduler lock makes merging a new version and retiring the worker one
// transaction. Repeated reads/failures do not enqueue retries of the same version.
var creditRefreshMu sync.Mutex
var creditRefreshJob *creditRefreshRequest

type creditRefreshRequest struct {
	pool    *Pool
	rt      *serviceRuntime
	version uint64
}

func (p *Pool) kickCreditRefresh(ctx context.Context) {
	rt := runtimeFromContext(ctx)
	if p == nil || ctx.Err() != nil || p != pool || rt == nil || rt.pool != p || rt.ctx.Err() != nil {
		return
	}
	creditRefreshMu.Lock()
	defer creditRefreshMu.Unlock()
	version := p.revision()
	if job := creditRefreshJob; job != nil {
		if job.pool == p && job.rt == rt && version > job.version {
			job.version = version
		}
		return
	}
	job := &creditRefreshRequest{pool: p, rt: rt, version: version}
	creditRefreshJob = job
	atomic.StoreInt32(&creditRefreshing, 1)
	clear := func() {
		if creditRefreshJob == job {
			creditRefreshJob = nil
			atomic.StoreInt32(&creditRefreshing, 0)
		}
	}
	if !startTask(ctx, func(ctx context.Context) {
		defer func() { creditRefreshMu.Lock(); clear(); creditRefreshMu.Unlock() }()
		for {
			creditRefreshMu.Lock()
			attempted := job.version
			creditRefreshMu.Unlock()
			p.creditToday(ctx, true, false)
			creditRefreshMu.Lock()
			creditMu.Lock()
			invalid := creditNeedsRefresh
			creditMu.Unlock()
			again := job.version > attempted && invalid && ctx.Err() == nil && rt.ctx.Err() == nil && p == pool
			if !again {
				clear()
			}
			creditRefreshMu.Unlock()
			if !again {
				return
			}
		}
	}) {
		clear()
	}
}

func creditAccountFields(id string) creditFields {
	creditMu.Lock()
	defer creditMu.Unlock()
	f := creditLast[id].Fields
	today := bjNow().Format("2006-01-02")
	for _, v := range []*creditField{&f.Balance, &f.Income, &f.Expense} {
		if v.Date != today {
			v.Known = false
		}
	}
	return f
}
func creditAccountValues(id string) (earned, spent any, known bool) {
	f := creditAccountFields(id)
	if f.Income.Known {
		earned = f.Income.Value
	}
	if f.Expense.Known {
		spent = f.Expense.Value
	}
	return earned, spent, f.Income.Known && f.Expense.Known
}

// v1 masked per-account keys cannot identify accounts. Preserve their aggregate
// evidence separately; never distribute a historical total across today's pool.
func decodeCreditSnap(raw []byte) (creditSnap, error) {
	var s creditSnap
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, err
	}
	if s.At <= 0 || s.At > time.Now().Add(5*time.Minute).Unix() {
		return s, fmt.Errorf("invalid snapshot time")
	}
	if s.Cache.Date == "" && s.Version < 2 {
		s.Cache.Date = time.Unix(s.At, 0).In(bjLoc).Format("2006-01-02")
	}
	if !validCreditDate(s.Cache.Date) {
		return s, fmt.Errorf("invalid snapshot date")
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil {
		return s, fmt.Errorf("invalid snapshot")
	}
	cache, _ := obj["cache"].(map[string]any)
	for _, k := range []string{"points", "checkin_today", "used_today"} {
		if _, err := creditNumber(cache[k]); err != nil {
			return s, err
		}
	}
	if s.Last == nil {
		s.Last = map[string]creditAccount{}
	}
	if s.Version < 2 {
		s.Cache.Legacy = &creditLegacy{Date: s.Cache.Date, Points: s.Cache.Points, Earned: s.Cache.CheckinToday, Spent: s.Cache.UsedToday, Boundary: "historical aggregate only; account balances and completeness cannot be inferred"}
		s.Cache.Known = false
		s.Cache.Updated = time.Unix(s.At, 0).In(bjLoc).Format(time.RFC3339Nano)
		oldLast, _ := obj["last"].(map[string]any)
		mapped := map[string]creditAccount{}
		for id, v := range s.Last {
			entry, _ := oldLast[id].(map[string]any)
			if !validCreditDate(v.Date) || !stableCreditID(id) {
				continue
			}
			good := true
			for _, key := range []string{"Balance", "Earned", "Spent"} {
				if _, err := creditNumber(entry[key]); err != nil {
					good = false
				}
			}
			if !good {
				continue
			}
			f := func(n float64) creditField {
				return creditField{Value: n, Known: true, Date: v.Date, Updated: s.Cache.Updated, Legacy: true}
			}
			v.Fields = creditFields{f(v.Balance), f(v.Earned), f(v.Spent)}
			mapped[id] = v
		}
		// Only stable IDs / exact current phones are recoverable. Never match masks.
		rawPer, _ := obj["per"].(map[string]any)
		for key, v := range s.Per {
			fields, _ := rawPer[key].(map[string]any)
			if _, e := creditNumber(fields["Earned"]); e != nil {
				continue
			}
			if _, e := creditNumber(fields["Spent"]); e != nil {
				continue
			}
			id := key
			if !stableCreditID(id) {
				id = ""
				if pool != nil {
					for _, ph := range pool.phonesSnapshot() {
						if ph == key {
							id = accountID(ph)
							break
						}
					}
				}
			}
			if id == "" {
				continue
			}
			a := mapped[id]
			if !a.Fields.Income.Known {
				a.Date = s.Cache.Date
				a.Fields.Income = creditField{Value: v.Earned, Known: true, Date: a.Date, Updated: s.Cache.Updated, Legacy: true}
				a.Fields.Expense = creditField{Value: v.Spent, Known: true, Date: a.Date, Updated: s.Cache.Updated, Legacy: true}
				mapped[id] = a
			}
		}
		s.Last = mapped
		s.Per = nil
	} else {
		if s.Version != 2 {
			return s, fmt.Errorf("unsupported credit snapshot")
		}
		if err := validateCreditFieldsRaw(cache["fields"]); err != nil {
			return s, err
		}
		rawLast, _ := obj["last"].(map[string]any)
		for id, a := range s.Last {
			objAccount, _ := rawLast[id].(map[string]any)
			if err := validateCreditFieldsRaw(objAccount["fields"]); err != nil {
				return s, err
			}
			if !stableCreditID(id) {
				return s, fmt.Errorf("invalid account identity")
			}
			for _, f := range []creditField{a.Fields.Balance, a.Fields.Income, a.Fields.Expense} {
				if f.Known && (!validCreditDate(f.Date) || f.Updated == "" || math.IsInf(f.Value, 0) || math.IsNaN(f.Value)) {
					return s, fmt.Errorf("invalid credit field")
				}
				if f.Known {
					if _, err := time.Parse(time.RFC3339Nano, f.Updated); err != nil {
						return s, err
					}
				}
			}
		}
	}
	return s, nil
}
func stableCreditID(id string) bool {
	if len(id) != 34 || id[:2] != "a_" {
		return false
	}
	for _, c := range id[2:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func creditNullable(f creditField) any {
	if f.Known {
		return f.Value
	}
	return nil
}

func validateCreditFieldsRaw(raw any) error {
	obj, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("missing credit fields")
	}
	for _, name := range []string{"balance", "income", "expense"} {
		f, ok := obj[name].(map[string]any)
		if !ok {
			return fmt.Errorf("missing credit field")
		}
		known, ok := f["known"].(bool)
		if !ok {
			return fmt.Errorf("invalid known flag")
		}
		if _, err := creditNumber(f["value"]); err != nil {
			return err
		}
		date, ok := f["date"].(string)
		if !ok {
			return fmt.Errorf("invalid field date")
		}
		updated, ok := f["updated"].(string)
		if !ok {
			return fmt.Errorf("invalid field time")
		}
		if known {
			at, err := time.Parse(time.RFC3339Nano, updated)
			if !validCreditDate(date) || err != nil || at.In(bjLoc).Format("2006-01-02") != date {
				return fmt.Errorf("field date/time mismatch")
			}
		}
	}
	return nil
}
func creditResponseStatus(m map[string]any) error {
	if v, ok := m["success"]; ok && v != true {
		return fmt.Errorf("credit business failure")
	}
	if v, ok := m["code"]; ok && v != float64(0) && v != float64(200) && v != "0" {
		return fmt.Errorf("credit business failure")
	}
	if v, ok := m["error"]; ok && v != nil && v != "" {
		return fmt.Errorf("credit business failure")
	}
	return nil
}
