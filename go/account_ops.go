package main

// account_ops.go — 面板「账号页」的三个动作：流水、测活、单号签到。

import (
	"io"
	"net/http"
	"strings"
	"time"
)

// resolveAccountAction captures both pool and phone once, under the pool lock.
// Legacy numeric URLs require ?id=<displayed stable ID>; a bare or stale index
// cannot establish identity and returns 409 without making an upstream request.
// This contract is separate from the optional If-Match on configuration POST.
func resolveAccountAction(w http.ResponseWriter, r *http.Request, action string) (*Pool, string, bool) {
	p := pool
	if p == nil {
		writeJSON(w, 503, map[string]any{"ok": false, "error": "gateway stopped"})
		return nil, "", false
	}
	key := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/panel/api/account/"), "/"+action)
	p.mu.Lock()
	defer p.mu.Unlock()
	if i, err := parseInt(key); err == nil {
		expected := r.URL.Query().Get("id")
		if expected == "" || i < 0 || i >= len(p.phones) || accountID(p.phones[i]) != expected {
			writeJSON(w, 409, map[string]any{"ok": false, "error": "account identity changed or missing; refresh account list"})
			return nil, "", false
		}
		return p, p.phones[i], true
	}
	for _, phone := range p.phones {
		if accountID(phone) == key {
			return p, phone, true
		}
	}
	writeJSON(w, 404, map[string]any{"ok": false, "error": "no such account; refresh account list"})
	return nil, "", false
}

func handleAccountBills(w http.ResponseWriter, r *http.Request) {
	p, phone, ok := resolveAccountAction(w, r, "bills")
	if !ok {
		return
	}
	limit := 60
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, e := parseInt(v); e == nil && n > 0 {
			limit = n
		}
	}
	if limit > 100 {
		limit = 100
	}
	tok, e := p.token(r.Context(), phone)
	if e != nil || tok == "" {
		writeJSON(w, 200, map[string]any{"items": []any{}, "error": "no token"})
		return
	}
	items, err := creditItems(r.Context(), tok, "")
	if err != nil {
		writeJSON(w, 200, map[string]any{"items": []any{}, "error": clip(err.Error(), 140)})
		return
	}
	if len(items) > limit {
		items = items[:limit]
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, map[string]any{
			"created_at": it["created_at"],
			"event_name": it["event_name"],
			"points":     toFloat(it["points"]),
			"bill_id":    it["bill_id"],
		})
	}
	writeJSON(w, 200, map[string]any{"items": out, "count": len(out)})
}

func handleAccountProbe(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	p, phone, ok := resolveAccountAction(w, r, "probe")
	if !ok {
		return
	}
	tok, e := p.token(r.Context(), phone)
	if e != nil || tok == "" {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "no token"})
		return
	}
	model := r.URL.Query().Get("model")
	if model == "" {
		model = "raccoon-090dd3"
	}
	body := `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}],"max_tokens":1,"stream":false}`
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, llmBase+"/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("User-Agent", upstreamUA)
	req.Header.Set("Content-Type", "application/json")
	t0 := time.Now()
	cli := upstreamClient(r.Context(), 90*time.Second)
	resp, err := cli.Do(req)
	ms := time.Since(t0).Milliseconds()
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "model": model, "ms": ms, "error": clip(err.Error(), 140)})
		return
	}
	defer resp.Body.Close()
	n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	writeJSON(w, 200, map[string]any{
		"ok": resp.StatusCode == 200, "model": model,
		"status": resp.StatusCode, "ms": ms, "bytes": n,
	})
}

func handleAccountCheckin(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	p, phone, ok := resolveAccountAction(w, r, "checkin")
	if !ok {
		return
	}
	if err := checkinAccount(r.Context(), p, phone); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": clip(err.Error(), 140)})
		return
	}

	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleCheckinOverview 面板「签到」页：整体状态 + 可选立即执行。
func handleCheckinOverview(w http.ResponseWriter, r *http.Request) {
	ck := checkinStatus()
	// 前端「全部签到」是无参 GET/POST；原本只在 ?run= 时才跑，按钮点了什么都不做。
	if r.Method == http.MethodPost {
		runCheckin(r.Context(), false)
		ck = checkinStatus()
	}
	accounts := []map[string]any{}
	if pool != nil {
		accs, _, _, _ := pool.accounts()
		todayStart := time.Date(bjNow().Year(), bjNow().Month(), bjNow().Day(), 0, 0, 0, 0, bjLoc).Unix()
		got := map[string]bool{}
		for _, x := range usageRange(todayStart) {
			if x.AcctID != "" {
				got[x.AcctID] = true
			}
		}
		for i, a := range accs {
			accounts = append(accounts, map[string]any{
				"i": i, "phone": a.Masked,
				"signed": signedToday()[accountID(a.Phone)], "used": got[accountID(a.Phone)],
			})
		}
	}
	ck["accounts"] = accounts
	writeJSON(w, 200, ck)
}

// handleAccountRouter routes stable IDs (or legacy index + expected ID).
func handleAccountRouter(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/bills"):
		handleAccountBills(w, r)
	case strings.HasSuffix(r.URL.Path, "/probe"):
		handleAccountProbe(w, r)
	case strings.HasSuffix(r.URL.Path, "/checkin"):
		handleAccountCheckin(w, r)
	default:
		writeJSON(w, 404, map[string]any{"error": "not found"})
	}
}
