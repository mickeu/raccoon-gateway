package main

// panel_v2.go — 原越狱机 Python 面板那套 UI 的接口层（前缀 /panel/api/v2/）。
//
// 前端直接搬自 panel/app.js，字段名保持原样，避免改 UI 代码；
// 数据全部来自手机本地（按次用量 + 上游账单），不再经越狱机。

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
	"time"
)

//go:embed webpanel
var webPanelFS embed.FS

func webPanelFile(name string) ([]byte, bool) {
	b, err := fs.ReadFile(webPanelFS, "webpanel/"+name)
	return b, err == nil
}

func handlePanelV2Page(w http.ResponseWriter, r *http.Request) {
	// /gw 是旧版面板(/gw/)的路径，保留别名让老 PWA 快捷方式不至于 404。
	switch r.URL.Path {
	case "/panel", "/panel/", "/panel/index.html", "/gw", "/gw/", "/gw/index.html":
		b, ok := webPanelFile("index.html")
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		w.Write(b)
	default:
		http.NotFound(w, r)
	}
}

// handlePanelAsset 托管 app.js / app.css / 图标等静态资源。
func handlePanelAsset(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	// 尾斜杠 / index.html / 旧 /gw 别名都交给页面，否则 PWA 和书签会 404。
	switch p {
	case "/panel", "/panel/", "/panel/index.html", "/gw", "/gw/", "/gw/index.html":
		handlePanelV2Page(w, r)
		return
	}
	name := p
	for _, pre := range []string{"/panel/", "/gw/"} {
		if strings.HasPrefix(name, pre) {
			name = strings.TrimPrefix(name, pre)
			break
		}
	}
	if name == "" || strings.Contains(name, "..") || strings.Contains(name, "/") {
		http.NotFound(w, r)
		return
	}
	b, ok := webPanelFile(name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	switch {
	case strings.HasSuffix(name, ".js"):
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	case strings.HasSuffix(name, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case strings.HasSuffix(name, ".png"):
		w.Header().Set("Content-Type", "image/png")
	case strings.HasSuffix(name, ".webmanifest"):
		w.Header().Set("Content-Type", "application/manifest+json")
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	// 一律禁缓存：服务就在 127.0.0.1，省下的那点流量毫无意义，而 ?v= 短缓存
	// 会让 WKWebView 留着旧 app.js 配新 index.html —— 元素找不到、按钮全部点不动。
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Write(b)
}

// handlePanelV2API 分发 /panel/api/v2/<name>（含 ?query）。
func handlePanelV2API(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/panel/api/v2/")
	if name == "" {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	switch {
	case name == "overview":
		handleV2Overview(w, r)
	case name == "usage/daily":
		handleUsageDaily(w, r)
	case name == "usage/overview":
		handleUsageOverview(w, r)
	case name == "usage/model":
		handleUsageModel(w, r)
	case name == "accounts":
		handleAccountsList(w, r)
	case name == "models":
		handlePanelModels(w, r)
	case name == "log":
		handleUsageLog(w, r)
	case name == "checkin":
		handleCheckinOverview(w, r)
	case strings.HasPrefix(name, "account/"):
		rel := strings.TrimPrefix(name, "account/")
		p := "/panel/api/account/" + rel
		r2 := r.Clone(r.Context())
		r2.URL.Path = p
		switch {
		case strings.HasSuffix(rel, "/bills"):
			handleAccountBills(w, r2)
		case strings.HasSuffix(rel, "/probe"):
			handleAccountProbe(w, r2)
		case strings.HasSuffix(rel, "/checkin"):
			handleAccountCheckin(w, r2)
		default:
			writeJSON(w, 404, map[string]any{"error": "not found"})
		}
	default:
		writeJSON(w, 404, map[string]any{"error": "not found"})
	}
}

// handleV2Overview 概览页：今日用量 + 积分流水 + 签到状态。
func handleV2Overview(w http.ResponseWriter, r *http.Request) {
	day := bjNow().Format("2006-01-02")
	todayStart := timeTodayStart()
	recs := usageRange(todayStart)
	var p, c, ca, calls int64
	for _, x := range recs {
		p += x.P
		c += x.C
		ca += x.Ca
		calls += x.calls()
	}
	var flow map[string]any
	var totalPoints float64
	if pool != nil {
		cr := pool.creditCached(r.Context())
		flow = map[string]any{
			"fields": cr.Fields, "legacy": cr.Legacy,
			"spent":       cr.UsedToday,
			"earned":      cr.CheckinToday,
			"net":         cr.CheckinToday - cr.UsedToday,
			"accounts_ok": cr.AccountsOK,
			"known":       cr.Known, "date": cr.Date, "errors": cr.Errors, "window_limited": cr.WindowLimited,
			"stale":   cr.Stale,
			"updated": cr.Updated,
		}
		totalPoints = cr.Points
	}
	accs := []Account{}
	if pool != nil {
		accs, _, _, _ = pool.accounts()
	}
	ckStat := checkinStatus()
	signed, _ := ckStat["ok"].(bool)
	writeJSON(w, 200, map[string]any{
		"persistence":  usagePersistenceStatus(),
		"service":      "RaccoonGW",
		"flow":         flow,
		"accounts":     len(accs),
		"tokenized":    len(accs),
		"total_points": totalPoints,
		"today": map[string]any{
			"day": day, "prompt_tokens": p, "completion_tokens": c,
			"cached_tokens": ca, "cost_points": 0, "calls": calls,
		},
		"checkin": map[string]any{
			"date": day, "done": signed,
			"signed":  ckStat["signed"],
			"total":   ckStat["total"],
			"manual":  ckStat["manual_count"],
			"claimed": ckStat["claimed_points"],
		},
	})
}

func timeTodayStart() int64 {
	return time.Date(bjNow().Year(), bjNow().Month(), bjNow().Day(), 0, 0, 0, 0, bjLoc).Unix()
}

func panelSignedToday() bool {
	ck := checkinStatus()
	v, _ := ck["ok"].(bool)
	return v
}
