package main

// usage_api.go — 面板的用量接口，返回结构对齐原 Python 面板（panel/app.js），
// 让前端整套 UI 可以直接搬到手机上跑，不再依赖越狱机。

import (
	"net/http"
	"sort"
	"strings"
	"time"
)

type rangeDef struct {
	Label  string
	Span   int64 // 0 = 今天；-1 = 全部历史
	Bucket int64
}

var ranges = map[string]rangeDef{
	"today": {"今天", 0, 3600},
	"24h":   {"近 24 小时", 86400, 3600},
	"3d":    {"近 3 天", 3 * 86400, 7200},
	"7d":    {"近 7 天", 7 * 86400, 21600},
	"30d":   {"近 30 天", 30 * 86400, 86400},
	"all":   {"全部历史", -1, 86400},
}

// rangeSince 按区间算起始时间戳；today 从东八区零点算。
func rangeSince(key string) (rangeDef, int64) {
	def, ok := ranges[key]
	if !ok {
		def = ranges["3d"]
	}
	now := time.Now()
	switch def.Span {
	case -1:
		return def, 0
	case 0:
		y, m, d := bjNow().Date()
		return def, time.Date(y, m, d, 0, 0, 0, 0, bjLoc).Unix()
	default:
		return def, now.Add(-time.Duration(def.Span) * time.Second).Unix()
	}
}

func handleUsageOverview(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("range")
	if key == "" {
		key = "3d"
	}
	def, since := rangeSince(key)
	recs := usageRange(since)

	type tot struct {
		Requests, Failed, Prompt, Completion, Cached, Cost, LatSum int64
		LatN                                                       int64
	}
	t := tot{}
	var unknownUsage, unattributed, partialUsage int64
	for _, x := range recs {
		t.Requests += x.calls()
		if x.Partial {
			partialUsage += x.calls()
		}
		if !x.Known {
			unknownUsage += x.calls()
		}
		if x.AcctID == "" {
			unattributed += x.calls()
		}
		t.Prompt += x.P
		t.Completion += x.C
		t.Cached += x.Ca
		if x.St != "ok" {
			t.Failed++
		} else if x.Lat > 0 {
			t.LatSum += x.Lat
			t.LatN++
		}
	}

	bucket := def.Bucket
	if bucket <= 0 {
		bucket = 3600
	}
	base := since
	if base <= 0 {
		base = usageFirstTs()
		if base > 0 {
			base = base - base%bucket
		}
	} else {
		base = base - base%bucket
	}
	bmap := map[int64]*struct {
		Prompt, Completion, Calls, Failed int64
	}{}
	for _, x := range recs {
		k := base + ((x.Ts-base)/bucket)*bucket
		b := bmap[k]
		if b == nil {
			b = &struct {
				Prompt, Completion, Calls, Failed int64
			}{}
			bmap[k] = b
		}
		b.Prompt += x.P
		b.Completion += x.C
		b.Calls += x.calls()
		if x.St != "ok" {
			b.Failed++
		}
	}
	keys := make([]int64, 0, len(bmap))
	for k := range bmap {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	series := make([]map[string]any, 0, len(keys))
	peak := int64(0)
	for _, k := range keys {
		b := bmap[k]
		if v := b.Prompt + b.Completion; v > peak {
			peak = v
		}
		series = append(series, map[string]any{
			"ts": k, "prompt": b.Prompt, "completion": b.Completion,
			"calls": b.Calls, "failed": b.Failed,
		})
	}

	mm := map[string]*struct {
		Calls, Prompt, Completion, Cost, Failed int64
	}{}
	am := map[string]*struct {
		Calls, Prompt, Completion, Cost int64
	}{}
	for _, x := range recs {
		if isAggregate(x) { // 「历史汇总」不是真实模型，别混进模型分布
			continue
		}
		m := mm[x.Model]
		if m == nil {
			m = &struct {
				Calls, Prompt, Completion, Cost, Failed int64
			}{}
			mm[x.Model] = m
		}
		m.Calls += x.calls()
		m.Prompt += x.P
		m.Completion += x.C
		if x.St != "ok" {
			m.Failed++
		}
		if x.AcctID == "" { // 未知账号不进账号分布
			continue
		}
		a := am[x.AcctID]
		if a == nil {
			a = &struct {
				Calls, Prompt, Completion, Cost int64
			}{}
			am[x.AcctID] = a
		}
		a.Calls += x.calls()
		a.Prompt += x.P
		a.Completion += x.C
	}

	mkeys := make([]string, 0, len(mm))
	for k := range mm {
		mkeys = append(mkeys, k)
	}
	sort.Slice(mkeys, func(i, j int) bool { return mm[mkeys[i]].Calls > mm[mkeys[j]].Calls })
	models := make([]map[string]any, 0, len(mkeys))
	for _, k := range mkeys {
		m := mm[k]
		models = append(models, map[string]any{
			"model": k, "calls": m.Calls, "prompt": m.Prompt,
			"completion": m.Completion, "failed": m.Failed,
		})
	}

	akeys := make([]string, 0, len(am))
	for k := range am {
		akeys = append(akeys, k)
	}
	sort.Strings(akeys)
	accounts := make([]map[string]any, 0, len(akeys))
	for _, k := range akeys {
		a := am[k]
		accounts = append(accounts, map[string]any{
			"id": k, "calls": a.Calls, "prompt": a.Prompt,
			"completion": a.Completion, "cost": a.Cost,
		})
	}

	lat := int64(0)
	if t.LatN > 0 {
		lat = t.LatSum / t.LatN
	}
	// 与原 Python 面板口径一致：tps = 总 completion ÷ 总耗时秒数（聚合吞吐），
	// 不是单请求速度。latency_ms 是成功请求的平均单次耗时，两者不是同一维度。
	tps := int64(0)
	if t.LatSum > 0 {
		tps = t.Completion * 1000 / t.LatSum
	}
	// Metadata also reads history. Report persistence after those reads so a
	// newly discovered source failure is visible in this very response.
	firstTs, totalRows, diskKB := usageFirstTs(), usageRows(), usageDiskKB()
	writeJSON(w, 200, map[string]any{
		"persistence": usagePersistenceStatus(),
		"range":       key, "label": def.Label, "since": since, "now": time.Now().Unix(),
		"bucket_sec": bucket, "buckets": len(series), "peak": peak,
		"totals": map[string]any{
			"requests": t.Requests, "failed": t.Failed,
			"usage_partial": partialUsage, "usage_unknown": unknownUsage, "unattributed_calls": unattributed,
			"prompt": t.Prompt, "completion": t.Completion, "cached": t.Cached,
			"cost": t.Cost, "latency_ms": lat, "tps": tps,
		},
		"series": series, "models": models, "accounts": accounts,
		"first_ts": firstTs, "total_rows": totalRows, "db_kb": diskKB,
	})
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// handleUsageDaily 每日汇总，面板「近 7 日表 + 概览趋势」用。
func handleUsageDaily(w http.ResponseWriter, r *http.Request) {
	days := 14
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := parseInt(v); err == nil && n > 0 && n <= 400 {
			days = n
		}
	}
	recs := usageRange(time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix())
	type agg struct{ P, C, Calls, Cost int64 }
	m := map[string]*agg{}
	for _, x := range recs {
		d := time.Unix(x.Ts, 0).In(bjLoc).Format("2006-01-02")
		a := m[d]
		if a == nil {
			a = &agg{}
			m[d] = a
		}
		a.P += x.P
		a.C += x.C
		a.Calls += x.calls()
	}
	out := []map[string]any{}
	today := bjNow().Format("2006-01-02")
	for i := days - 1; i >= 0; i-- {
		d := bjNow().AddDate(0, 0, -i).Format("2006-01-02")
		a := m[d]
		row := map[string]any{"day": d, "prompt_tokens": int64(0), "completion_tokens": int64(0), "calls": int64(0), "cost_points": nil, "credit_known": false}
		if a != nil {
			row["prompt_tokens"] = a.P
			row["completion_tokens"] = a.C
			row["calls"] = a.Calls
		}
		// 今天的消耗/获得取积分口径（跟上游账单一致），历史只给用量
		if d == today && pool != nil {
			c := pool.creditCached(r.Context())
			row["credit_known"] = c.Fields.Expense.Known && c.Fields.Expense.Date == today && c.Date == today
			row["errors"] = c.Errors
			row["credit_fields"] = c.Fields
			row["cost_points"] = creditNullable(c.Fields.Expense)
			row["earned"] = creditNullable(c.Fields.Income)
		}
		out = append(out, row)
	}
	writeJSON(w, 200, map[string]any{"days": out, "span": days})
}

// handleUsageModel 按模型汇总（面板模型页）。
func handleUsageModel(w http.ResponseWriter, r *http.Request) {
	days := 30
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := parseInt(v); err == nil && n > 0 {
			days = n
		}
	}
	recs := usageRange(time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix())
	type agg struct{ Calls, P, C, Cost int64 }
	m := map[string]*agg{}
	for _, x := range recs {
		a := m[x.Model]
		if a == nil {
			a = &agg{}
			m[x.Model] = a
		}
		a.Calls += x.calls()
		a.P += x.P
		a.C += x.C
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return m[keys[i]].Calls > m[keys[j]].Calls })
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		if k == "(历史汇总)" { // 合成条目不是模型，别出现在模型清单里
			continue
		}
		a := m[k]
		out = append(out, map[string]any{
			"model": k, "calls": a.Calls,
			"prompt_tokens": a.P, "completion_tokens": a.C, "cost_points": a.Cost,
		})
	}
	writeJSON(w, 200, map[string]any{"days": days, "models": out})
}

// handleUsageLog 最近日志行（面板「日志」页）。
func handleUsageLog(w http.ResponseWriter, r *http.Request) {
	n := 200
	if v := r.URL.Query().Get("lines"); v != "" {
		if x, err := parseInt(v); err == nil && x > 0 && x <= 2000 {
			n = x
		}
	}
	// 前端 loadLogs 读 d.log / d.text 字符串；lines 数组一并给，方便别处按行处理。
	lines := logTail(n)
	writeJSON(w, 200, map[string]any{"log": strings.Join(lines, "\n"), "lines": lines, "count": len(lines)})
}

func parseInt(s string) (int, error) {
	n := 0
	neg := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 0 && c == '-' {
			neg = true
			continue
		}
		if c < '0' || c > '9' {
			return 0, errBadInt
		}
		n = n*10 + int(c-'0')
	}
	if neg {
		n = -n
	}
	return n, nil
}

var errBadInt = &strErr{"invalid integer"}

type strErr struct{ s string }

func (e *strErr) Error() string { return e.s }
