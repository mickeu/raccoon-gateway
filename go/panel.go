package main

// panel.go — 面板页面与 /panel/api/* 接口。

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"time"
)

// Go runtime 内存指标：iOS 读不到进程 RSS，这里给 Go 视角的真实占用（Sys=向系统申请量）。
func handlePanelMem(w http.ResponseWriter, _ *http.Request) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	writeJSON(w, 200, map[string]any{
		"sys_bytes":     m.Sys,
		"heap_bytes":    m.HeapAlloc,
		"heap_inuse":    m.HeapInuse,
		"stack_inuse":   m.StackInuse,
		"total_alloc":   m.TotalAlloc,
		"sys_mb":        int(m.Sys >> 20),
		"heap_mb":       int(m.HeapAlloc >> 20),
		"goroutines":    runtime.NumGoroutine(),
		"num_gc":        m.NumGC,
		"next_gc_bytes": m.NextGC,
	})
}

func handlePanelStatus(w http.ResponseWriter, _ *http.Request) {
	c := getCfg()
	var accounts []Account
	healthy, cooling, disabled := 0, 0, 0
	if pool != nil {
		accounts, healthy, cooling, disabled = pool.accounts()
	}
	writeJSON(w, 200, map[string]any{
		"running":     true,
		"port":        currentPort(),
		"listen":      c.Listen,
		"uptime":      UptimeSeconds(),
		"uptime_text": fmtDur(time.Since(startTime)),
		"accounts":    len(accounts),
		"healthy":     healthy,
		"cooling":     cooling,
		"disabled":    disabled,
		"stats":       st.snapshot(),
	})
}

func handlePanelOverview(w http.ResponseWriter, _ *http.Request) {
	list := []map[string]any{}
	healthy, cooling, disabled := 0, 0, 0
	if pool != nil {
		accs, h, c, d := pool.accounts()
		healthy, cooling, disabled = h, c, d
		for i, a := range accs {
			list = append(list, map[string]any{
				"uid":       i,
				"nickname":  a.Masked,
				"account":   a.Masked,
				"credits":   a.Points,
				"cooling":   a.Cooling,
				"cool_in":   a.CoolIn,
				"disabled":  a.Disabled,
				"reason":    a.Reason,
				"last_err":  a.LastErr,
				"ok":        a.OK,
				"fail":      a.Fail,
				"last_used": a.LastUsed,
			})
		}
	}
	ck := checkinStatus()
	writeJSON(w, 200, map[string]any{
		"total": len(list), "healthy": healthy, "cooling": cooling, "disabled": disabled,
		"accounts":    list,
		"uptime_text": fmtDur(time.Since(startTime)),
		"port":        currentPort(),
		// 签到状态：面板顶部 chip 读 ov.checkin.done，缺了它就恒显示「未签到」。
		"checkin": map[string]any{
			"done":    ck["ok"],
			"signed":  ck["signed"],
			"total":   ck["total"],
			"missing": ck["missing"],
			"at":      ck["at"],
		},
	})
}

func handlePanelCreditToday(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("checkin") != "" && !requirePost(w, r) {
		return
	}
	if q.Get("checkin") != "" {
		runCheckin(r.Context(), false)
	}
	var c dayCredit
	if pool != nil {
		c = pool.creditToday(r.Context(), q.Get("refresh") != "", false)
	}
	snap := st.snapshot()
	// 全部以本实例自己的日计数为准。越狱机那份 Python 面板已不再参与，
	// 公式和网页面板/用量页同源（都出自 daySnapshot），不会再出现两边对不上。
	reqToday, tokToday := daySnapshot()
	statsSource := "local"
	ck := checkinStatus()
	writeJSON(w, 200, map[string]any{
		"net_change":      c.CheckinToday - c.UsedToday,
		"today_requests":  reqToday,
		"today_tokens":    tokToday,
		"stats_source":    statsSource,
		"stats_err":       "",
		"checkin_signed":  ck["signed"],
		"checkin_total":   ck["total"],
		"checkin_missing": ck["missing"],
		"checkin_ok":      ck["ok"],
		"fields":          c.Fields, "legacy": c.Legacy, "persistence": usagePersistenceStatus(),
		"points":        c.Points,
		"used_today":    c.UsedToday,
		"checkin_today": c.CheckinToday,
		"accounts":      c.Accounts,
		"errors":        c.Errors,
		"stale":         c.Stale, "known": c.Known, "date": c.Date, "accounts_ok": c.AccountsOK,
		"updated":     c.Updated,
		"requests":    snap["total"],
		"ok":          snap["ok"],
		"fail":        snap["fail"],
		"avg_ms":      snap["avg_ms"],
		"uptime_text": fmtDur(time.Since(startTime)),
		"uptime":      int64(time.Since(startTime).Seconds()),
	})
}

func handlePanelRefreshBalance(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	if pool == nil {
		writeJSON(w, 503, map[string]any{"ok": false, "error": "网关未运行"})
		return
	}
	startTask(r.Context(), func(ctx context.Context) { pool.refreshBalances(ctx) })
	writeJSON(w, 200, checkinStatus())
}

func handlePanelCheckin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	if pool == nil {
		writeJSON(w, 503, map[string]any{"ok": false, "error": "网关未运行"})
		return
	}
	runCheckin(r.Context(), false)

	writeJSON(w, 200, checkinStatus())
}

// checkinOne 触发当日签到（上游按天幂等）。
func checkinOne(ctx context.Context, token string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hostRoot+"/api/web/office/v3/setting_info", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", upstreamUA)
	cli := upstreamClient(ctx, 20*time.Second)
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if readErr != nil {
		return readErr
	}
	if len(raw) > 1<<20 {
		return fmt.Errorf("setting_info too large")
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("setting_info http %d", resp.StatusCode)
	}
	return validateCheckinResponse(raw)
}

// 今日签到进度：App 用来显示「已签 n/m」，漏签会写明缺哪几个号。
func handlePanelCheckinStatus(w http.ResponseWriter, r *http.Request) {
	st := checkinStatus()
	if r.Method == http.MethodPost {
		runCheckin(r.Context(), false)
		st = checkinStatus()
	}
	writeJSON(w, 200, st)
}
