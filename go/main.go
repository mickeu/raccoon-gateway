package main

// main.go — HTTP 网关：路由、鉴权、运行统计、iOS 内嵌启停。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"
)

var (
	startTime = time.Now()

	svcMu        sync.Mutex
	curRT        *serviceRuntime
	curSrv       *http.Server // compatibility snapshot; owned by curRT
	curPort      int
	serviceState = stateStopped
	generation   uint64
	lastErr      string
	pool         *Pool
	st           = &stats{recent: make([]reqRec, 0, 40)}
)

// iOS 沙盒里没有 /usr/share/zoneinfo，time.Local 会退回 UTC；中国无夏令时，
// 直接钉死 +08，让日志与 /readyz 的时间都是北京时间。
func init() { time.Local = bjLoc }

// ---- 日志 ----

var logMu sync.Mutex

// 面板「日志」页要读最近若干行；Go 的 log 输出直接写到宿主 fd（文件），
// 读不回来，所以这里同时留一份内存环形缓冲。
var (
	logRingMu sync.Mutex
	logRing   []string
)

const logRingMax = 2000

func logTail(n int) []string {
	logRingMu.Lock()
	defer logRingMu.Unlock()
	if n <= 0 || n > len(logRing) {
		n = len(logRing)
	}
	out := make([]string, n)
	copy(out, logRing[len(logRing)-n:])
	return out
}

func logf(format string, args ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	line := time.Now().Format("15:04:05") + " " + fmt.Sprintf(format, args...)
	log.Printf("[raccoon] "+format, args...)
	logRingMu.Lock()
	logRing = append(logRing, line)
	if len(logRing) > logRingMax {
		logRing = logRing[len(logRing)-logRingMax:]
	}
	logRingMu.Unlock()
}

// logFile owns only a dup; the host keeps the borrowed descriptor alive until
// AttachLog returns. The native log queue serializes attach against rotation.
var logFile *os.File

func AttachLog(fd int) {
	if fd < 0 {
		return
	}
	logMu.Lock()
	defer logMu.Unlock()
	owned, err := syscall.Dup(fd)
	if err != nil {
		return // Keep the previous writer on failure.
	}
	syscall.CloseOnExec(owned)
	f := os.NewFile(uintptr(owned), "wbgw.log")
	if f == nil {
		_ = syscall.Close(owned)
		return
	}
	old := logFile
	// SetOutput also joins direct log.Print writers via the logger's output lock.
	log.SetOutput(f)
	logFile = f
	if old != nil {
		_ = old.Close() // Disarms its finalizer; never closes a host-owned number.
	}
}

// ---- 统计 ----

type reqRec struct {
	At      int64  `json:"at"`
	Model   string `json:"model"`
	Account string `json:"account"`
	Code    int    `json:"code"`
	MS      int64  `json:"ms"`
	TTFB    int64  `json:"ttfb_ms"`
	Stream  bool   `json:"stream"`
	Note    string `json:"note,omitempty"`
}

type stats struct {
	mu     sync.Mutex
	total  int64
	ok     int64
	fail   int64
	sumMS  int64
	peakMS int64
	lastMS int64
	recent []reqRec
}

func (s *stats) add(r reqRec) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total++
	if r.Code >= 200 && r.Code < 300 {
		s.ok++
	} else {
		s.fail++
	}
	s.sumMS += r.MS
	s.lastMS = r.MS
	if r.MS > s.peakMS {
		s.peakMS = r.MS
	}
	s.recent = append(s.recent, r)
	if len(s.recent) > 40 {
		s.recent = s.recent[len(s.recent)-40:]
	}
}

func (s *stats) snapshot() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	avg := int64(0)
	if s.total > 0 {
		avg = s.sumMS / s.total
	}
	recent := make([]reqRec, len(s.recent))
	copy(recent, s.recent)
	return map[string]any{
		"total": s.total, "ok": s.ok, "fail": s.fail,
		"avg_ms": avg, "peak_ms": s.peakMS, "last_ms": s.lastMS,
		"recent": recent,
	}
}

// ---- HTTP 布尔/JSON 工具 ----

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func trimStr(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func withAuth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := getCfg().APIKey
		if key == "" {
			h(w, r)
			return
		}
		if r.Header.Get("X-Api-Key") == key || r.Header.Get("Authorization") == "Bearer "+key {
			h(w, r)
			return
		}
		writeJSON(w, 401, map[string]any{"error": map[string]string{
			"message": "无效的 API Key", "type": "invalid_request_error",
		}})
	}
}

// ---- 路由 ----

func buildHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/readyz", handleReady)
	mux.HandleFunc("/v1/models", withAuth(handleModels))
	mux.HandleFunc("/models", withAuth(handleModels))
	mux.HandleFunc("/v1/chat/completions", withAuth(handleChat))
	mux.HandleFunc("/chat/completions", withAuth(handleChat))
	mux.HandleFunc("/panel/api/status", handlePanelStatus)
	mux.HandleFunc("/panel/api/overview", handlePanelOverview)
	mux.HandleFunc("/panel/api/credit_today", handlePanelCreditToday)
	mux.HandleFunc("/panel/api/refresh_balance", handlePanelRefreshBalance)
	mux.HandleFunc("/panel/api/checkin_all", handlePanelCheckin)
	mux.HandleFunc("/panel/api/accounts", handlePanelAccounts)
	mux.HandleFunc("/panel/api/checkin_status", handlePanelCheckinStatus)
	mux.HandleFunc("/panel/api/models", handlePanelModels)
	mux.HandleFunc("/panel/api/mem", handlePanelMem)
	// 完整历史用量（原越狱机 Python 面板那套接口，前端直接搬过来）
	mux.HandleFunc("/panel/api/usage/overview", handleUsageOverview)
	mux.HandleFunc("/panel/api/usage/daily", handleUsageDaily)
	mux.HandleFunc("/panel/api/usage/model", handleUsageModel)
	mux.HandleFunc("/panel/api/log", handleUsageLog)
	mux.HandleFunc("/panel/api/pool", handlePanelAccounts)
	mux.HandleFunc("/panel/api/list", handleAccountsList)
	mux.HandleFunc("/panel/api/account/", handleAccountRouter)
	mux.HandleFunc("/panel/api/checkin", handleCheckinOverview)
	mux.HandleFunc("/panel/api/v2/", handlePanelV2API)
	mux.HandleFunc("/panel/", handlePanelAsset)
	mux.HandleFunc("/panel", handlePanelV2Page)
	// 旧面板路径别名：老 PWA / 书签写成 /gw/ 也能开。
	mux.HandleFunc("/gw/", handlePanelAsset)
	mux.HandleFunc("/gw", handlePanelV2Page)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/panel", http.StatusFound)
			return
		}
		http.NotFound(w, r)
	})
	return withTiming(mux)
}

// withTiming 记录页面请求的到达与耗时。
// 全部 /panel 请求都记：只有据此才能区分「慢在 WebKit 侧」还是「慢在网关处理」。
// 其它路径只记 >300ms 的慢请求，避免刷屏。
func withTiming(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t0 := time.Now()
		h.ServeHTTP(w, r)
		d := time.Since(t0)
		if strings.HasPrefix(r.URL.Path, "/panel") || strings.HasPrefix(r.URL.Path, "/gw") {
			logf("页面 %s %s %dms", r.Method, r.URL.RequestURI(), d.Milliseconds())
		} else if d > 300*time.Millisecond {
			logf("慢请求 %s %s %dms from %s", r.Method, r.URL.RequestURI(), d.Milliseconds(), r.RemoteAddr)
		}
	})
}

func handleReady(w http.ResponseWriter, _ *http.Request) {
	c := getCfg()
	s := State()
	code := http.StatusOK
	if s != stateRunning {
		code = http.StatusServiceUnavailable
	}
	up := UptimeSeconds()
	writeJSON(w, code, map[string]any{
		"ready":       s == stateRunning,
		"state":       s,
		"service":     "raccoon-gateway",
		"port":        currentPort(),
		"listen":      c.Listen,
		"accounts":    poolCount(),
		"uptime":      up,
		"uptime_text": fmtDur(time.Duration(up) * time.Second),
		"tz":          bjNow().Format("MST"),
		"tz_offset":   8,
	})
}

func handleModels(w http.ResponseWriter, r *http.Request) {
	// 目录来自上游 model_catalog，带倍率；拿不到才退回 fallbackModels。
	list := catalogModels(r.Context(), false)
	models := make([]map[string]any, 0, len(list))
	now := time.Now().Unix()
	for _, m := range list {
		models = append(models, map[string]any{
			"id": m.ID, "object": "model", "created": now, "owned_by": "raccoon",
			"name": m.Name, "multiplier": m.Mult, "billing_multiplier": m.Base,
			"billing_status": m.Status, "visible": m.Visible,
		})
	}
	writeJSON(w, 200, map[string]any{"object": "list", "data": models})
}

// handlePanelModels 给 App 的「模型」弹窗：目录 + 倍率 + 缓存时间。
func handlePanelModels(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	list := catalogModels(r.Context(), force)
	catMu.Lock()
	at := catAt
	catMu.Unlock()
	items := make([]map[string]any, 0, len(list))
	for _, m := range list {
		items = append(items, map[string]any{
			"id": m.ID, "model": m.ID, "name": m.Name, "multiplier": m.Mult,
			"effective_multiplier": m.Mult, // 面板模型页读这个（=实际计费倍率）
			"billing_multiplier":   m.Base, "billing_status": m.Status,
			"visible": m.Visible, "level": m.Level,
		})
	}
	upd := ""
	if !at.IsZero() {
		upd = bjNow().Format("2006-01-02 15:04")
	}
	writeJSON(w, 200, map[string]any{
		"total": len(items), "models": items, "updated": upd,
		"error": catalogError(),
	})
}

// ---- 启停 ----

func poolCount() int {
	if pool == nil {
		return 0
	}
	return pool.count()
}

func currentPort() int {
	svcMu.Lock()
	defer svcMu.Unlock()
	return curPort
}

// Start serializes against the entire old-generation shutdown barrier.
// Stop during Starting waits for initialization to return, then stops that
// generation. In particular it cannot cancel synchronous local filesystem I/O.
func Start(cfgPath string, portOverride int) error {
	return startService(cfgPath, portOverride, startupDependencies{})
}

// Per-call dependencies permit controlled initialization/listener failures
// without mutable global hooks or changing the exported lifecycle contract.
type startupDependencies struct {
	listen     func(string, string) (net.Listener, error)
	initData   func(string)
	serveError func(*serviceRuntime, error)
	newRuntime func(uint64) *serviceRuntime
}

func startService(cfgPath string, portOverride int, deps startupDependencies) (err error) {
	if deps.listen == nil {
		deps.listen = net.Listen
	}
	if deps.initData == nil {
		deps.initData = initRuntimeData
	}
	if deps.serveError == nil {
		deps.serveError = (*serviceRuntime).fail
	}
	if deps.newRuntime == nil {
		deps.newRuntime = newServiceRuntime
	}
	controlMu.Lock()
	defer controlMu.Unlock()
	svcMu.Lock()
	if curRT != nil && serviceState == stateRunning {
		svcMu.Unlock()
		return nil
	}
	old := curRT
	svcMu.Unlock()
	if old != nil {
		stopLocked(old)
	}
	svcMu.Lock()
	serviceState = stateStarting
	svcMu.Unlock()
	var ln net.Listener
	var rt *serviceRuntime
	dataInitialized, serving := false, false
	defer func() {
		if recover() != nil {
			err = errors.New("gateway initialization panic")
		}
		if err != nil {
			if serving {
				err = errors.Join(err, stopLocked(rt))
			} else {
				if ln != nil {
					_ = ln.Close()
				}
				if rt != nil {
					rt.seal()
					rt.transport.CloseIdleConnections()
				}
				if dataInitialized {
					err = errors.Join(err, closeRuntimeData())
				}
			}
			svcMu.Lock()
			lastErr = err.Error()
			serviceState = stateStopped
			svcMu.Unlock()
		}
	}()
	c, err := LoadConfig(cfgPath)
	if err != nil {
		return err
	}
	if portOverride > 0 {
		c.Listen = fmt.Sprintf("127.0.0.1:%d", portOverride)
	}
	dir := filepath.Dir(cfgPath)
	if err = os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ln, err = deps.listen("tcp", c.Listen)
	if err != nil {
		host, p, splitErr := net.SplitHostPort(c.Listen)
		base, parseErr := strconv.Atoi(p)
		if splitErr == nil && parseErr == nil && base > 0 {
			for i := 1; i <= 5 && err != nil && base+i <= 65535; i++ {
				ln, err = deps.listen("tcp", net.JoinHostPort(host, strconv.Itoa(base+i)))
			}
		}
		if err != nil {
			return err
		}
	}
	// Bind before touching persistent state. No previous generation survives
	// controlMu; business globals are exclusively owned until the next barrier.
	dataInitialized = true
	deps.initData(dir)
	svcMu.Lock()
	generation++
	id := generation
	svcMu.Unlock()
	rt = deps.newRuntime(id)
	rt.listener, rt.dir, rt.pool, rt.started = ln, dir, pool, time.Now()
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	rt.port, _ = strconv.Atoi(portStr)
	cfgMu.Lock()
	cfg.Listen = ln.Addr().String()
	cfgMu.Unlock()
	rt.srv = &http.Server{
		Handler:           rt.handler(buildHandler()),
		BaseContext:       func(net.Listener) context.Context { return rt.ctx },
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	svcMu.Lock()
	curRT, curSrv, curPort = rt, rt.srv, rt.port
	startTime = rt.started
	lastErr = ""
	serviceState = stateRunning
	svcMu.Unlock()
	go func() {
		// fail schedules the barrier asynchronously; join includes its complete
		// callback, without making this Serve goroutine wait for itself.
		defer close(rt.serveDone)
		if e := rt.srv.Serve(ln); e != nil {
			deps.serveError(rt, e)
		}
	}()
	serving = true
	startTask(rt.ctx, checkinLoop)
	startTask(rt.ctx, dataMaintenance)
	// A known account-set mismatch is invalid now, not after the old TTL.
	rt.pool.refreshInvalidCredit(rt.ctx)
	startTask(rt.ctx, func(ctx context.Context) {
		if !waitContext(ctx, 3*time.Second) {
			return
		}
		rt.pool.refreshBalances(ctx)
		if ctx.Err() == nil {
			catalogModels(ctx, true)
		}
	})
	startTask(rt.ctx, func(ctx context.Context) {
		for waitContext(ctx, 6*time.Hour) {
			catalogModels(ctx, true)
		}
	})
	startTask(rt.ctx, func(ctx context.Context) {
		for waitContext(ctx, 10*time.Minute) {
			rt.pool.refreshBalances(ctx)
		}
	})
	logf("网关已监听 %s（代 %d）", ln.Addr().String(), rt.id)
	return nil
}

func LastErrorText() string {
	svcMu.Lock()
	defer svcMu.Unlock()
	return lastErr
}

// CurrentGeneration is a read-only lifecycle identity for native status
// capture. It never changes join or error ownership semantics.
func CurrentGeneration() uint64 {
	svcMu.Lock()
	defer svcMu.Unlock()
	return generation
}

func UptimeSeconds() int64 {
	svcMu.Lock()
	defer svcMu.Unlock()
	if curRT == nil || serviceState != stateRunning {
		return 0
	}
	return int64(time.Since(curRT.started).Seconds())
}
