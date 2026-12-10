package main

// accounts_api.go — 面板「账号」页数据结构（对齐原 Python 面板 api_accounts）。

import (
	"net/http"
	"time"
)

// handleAccountsList 账号列表：余额 + 今日用量 + 各区间消耗 + 签到状态。
func handleAccountsList(w http.ResponseWriter, r *http.Request) {
	if pool == nil {
		writeJSON(w, 503, map[string]any{"ok": false, "error": "网关未启动"})
		return
	}
	accs, _, _, _ := pool.accounts()
	ck := checkinStatus()
	// Every displayed window needs its complete range, irrespective of the requested view.
	since := time.Now().AddDate(0, 0, -30)
	// 本地只有按次用量，没有历史积分账单（上游 bills 窗口仅 100 条，重建不了过去
	// 的真实积分消耗）。所以这三格给的是请求次数，字段名沿用面板但语义在 UI 上标注。
	wins := map[string]struct{ d0, d3, d7, d30 float64 }{}
	todayStart := time.Date(bjNow().Year(), bjNow().Month(), bjNow().Day(), 0, 0, 0, 0, bjLoc).Unix()
	for _, x := range usageRange(since.Unix()) {
		if x.AcctID == "" {
			continue
		}
		v := wins[x.AcctID]
		n := float64(x.calls())
		if x.Ts >= todayStart {
			v.d0 += n
		}
		if x.Ts >= time.Now().AddDate(0, 0, -3).Unix() {
			v.d3 += n
		}
		if x.Ts >= time.Now().AddDate(0, 0, -7).Unix() {
			v.d7 += n
		}
		v.d30 += n
		wins[x.AcctID] = v
	}

	type u struct {
		Calls  int64
		Tokens int64
		LastTs int64
	}
	um := map[string]*u{}
	sinceDay := time.Date(bjNow().Year(), bjNow().Month(), bjNow().Day(), 0, 0, 0, 0, bjLoc).Unix()
	for _, x := range usageRange(sinceDay) {
		if x.AcctID == "" {
			continue
		}
		a := um[x.AcctID]
		if a == nil {
			a = &u{}
			um[x.AcctID] = a
		}
		a.Calls += x.calls()
		a.Tokens += x.P + x.C
		if x.Ts > a.LastTs {
			a.LastTs = x.Ts
		}
	}

	// 汇总条目（acct<0）没法分摊到具体账号，单独统计并告诉前端，
	// 否则「今日请求合计」会和概览页的今日总数对不上，看着像 bug。
	activeIDs := map[string]bool{}
	for _, a := range accs {
		activeIDs[accountID(a.Phone)] = true
	}
	var unattributed int64
	for _, x := range usageRange(sinceDay) {
		if x.AcctID == "" || !activeIDs[x.AcctID] {
			unattributed += x.calls()
		}
	}

	out := make([]map[string]any, 0, len(accs))
	var totCalls, totTok int64
	needManual := manualToday()
	settledSet := settledToday()
	_, claimedPer := claimedToday()
	for i, a := range accs {
		uu := um[accountID(a.Phone)]
		w := wins[accountID(a.Phone)]
		acctID := accountID(a.Phone)
		byIncome := claimedByIncome(acctID)
		calls, toks, last := int64(0), int64(0), int64(0)
		if uu != nil {
			calls, toks, last = uu.Calls, uu.Tokens, uu.LastTs
		}
		earned, spent, known := creditAccountValues(acctID)
		out = append(out, map[string]any{
			"i": i, "id": acctID, "phone": a.Masked, "tokenized": a.Points > 0,
			"points":        creditNullable(creditAccountFields(acctID).Balance),
			"credit_fields": creditAccountFields(acctID),
			"status":        statusOf(a),
			"signed":        claimedPer[acctID] > 0 || byIncome,
			"needs_manual":  needManual[acctID] && !byIncome,
			"settled_today": settledSet[acctID],
			"claimed_today": claimedPer[acctID],
			"earned_today":  earned,
			"spent_today":   spent,
			"credit_known":  known,
			"calls_today":   w.d0, "calls_3d": w.d3, "calls_7d": w.d7, "calls_30d": w.d30,
			"calls": calls, "tokens": toks, "last_ts": last,
		})
		totCalls += calls
		totTok += toks
	}
	cr := pool.creditCached(r.Context())
	writeJSON(w, 200, map[string]any{
		"credit":   cr,
		"accounts": out,
		"totals": map[string]any{
			"points":             creditNullable(cr.Fields.Balance),
			"spent":              creditNullable(cr.Fields.Expense),
			"earned":             creditNullable(cr.Fields.Income),
			"calls":              totCalls,
			"tokens":             totTok,
			"unattributed_calls": unattributed,
		},
		"checkin": ck,
	})
}

func statusOf(a Account) string {
	switch {
	case a.Disabled:
		return "disabled"
	case a.Cooling:
		return "cooling"
	case a.Points > 0:
		return "ok"
	}
	return "unknown"
}

func creditSpentToday() float64 {
	if pool == nil {
		return 0
	}
	creditMu.Lock()
	defer creditMu.Unlock()
	return creditCache.UsedToday
}

func creditEarnedToday() float64 {
	if pool == nil {
		return 0
	}
	creditMu.Lock()
	defer creditMu.Unlock()
	return creditCache.CheckinToday
}
