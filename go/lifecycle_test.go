package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func lifecycleConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"listen":"127.0.0.1:0"}`), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func awaitLifecycle(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(8 * time.Second):
		t.Fatalf("timed out: %s", what)
	}
}
func awaitState(t *testing.T, want int) {
	t.Helper()
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		if State() == want {
			return
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatalf("state=%d want=%d", State(), want)
		}
	}
}
func lifecycleGET(t *testing.T, path string) *http.Response {
	t.Helper()
	c := &http.Client{Timeout: time.Second}
	resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d%s", currentPort(), path))
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestLifecycleStartStopStartJoinsOldWriters(t *testing.T) {
	Stop()
	cfgA, cfgB := lifecycleConfig(t), lifecycleConfig(t)
	if err := Start(cfgA, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(Stop)
	old := runtimeFromContext(serviceContext())
	resp := lifecycleGET(t, "/readyz")
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("ready: %d", resp.StatusCode)
	}
	entered, cancelled, release, written := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	if !startTask(old.ctx, func(ctx context.Context) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-release
		_ = os.WriteFile(filepath.Join(old.dir, "last-write"), []byte("A"), 0600)
		close(written)
	}) {
		t.Fatal("admission")
	}
	awaitLifecycle(t, entered, "task entry")
	stopped := make(chan struct{})
	go func() { Stop(); close(stopped) }()
	awaitLifecycle(t, cancelled, "root cancellation")
	if State() != stateStopping {
		t.Fatalf("stopped before join: %d", State())
	}
	if startTask(old.ctx, func(context.Context) { t.Error("sealed task ran") }) {
		t.Error("admitted after seal")
	}
	started := make(chan struct{})
	startErr := make(chan error, 1)
	go func() { startErr <- Start(cfgB, 0); close(started) }()
	select {
	case <-started:
		t.Error("new generation crossed join barrier")
	default:
	}
	select {
	case <-stopped:
		t.Error("Stop returned before writer")
	default:
	}
	close(release)
	awaitLifecycle(t, written, "old final write")
	awaitLifecycle(t, stopped, "Stop completion")
	awaitLifecycle(t, started, "new Start")
	if err := <-startErr; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(cfgA), "last-write")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(cfgB), "last-write")); !os.IsNotExist(err) {
		t.Fatal("old write crossed directory")
	}
	now := runtimeFromContext(serviceContext())
	if now == old || now.id <= old.id {
		t.Fatal("generation did not advance")
	}
	old.fail(errors.New("delayed Serve error"))
	stopGeneration(old)
	if State() != stateRunning || runtimeFromContext(serviceContext()) != now {
		t.Fatal("old callback cleared new generation")
	}
	if LastErrorText() != "" {
		t.Fatal("old error replaced new status")
	}
}

func TestLifecycleBackgroundLoopsCancel(t *testing.T) {
	if err := Start(lifecycleConfig(t), 0); err != nil {
		t.Fatal(err)
	}
	rt := runtimeFromContext(serviceContext())
	exited := make(chan struct{})
	var calls atomic.Int32
	startTask(rt.ctx, func(ctx context.Context) {
		defer close(exited)
		for waitContext(ctx, time.Hour) {
			calls.Add(1)
		}
	})
	Stop()
	awaitLifecycle(t, exited, "periodic exit")
	if calls.Load() != 0 || State() != stateStopped || currentPort() != 0 {
		t.Fatal("timer survived Stop")
	}
	if !errors.Is(serviceContext().Err(), context.Canceled) {
		t.Fatal("stopped context is live")
	}
}

// A real localhost server using the same admission wrapper/HTTP shutdown path,
// with a controllable handler instead of any external account endpoint.
func startLifecycleHandler(t *testing.T, h http.Handler) *serviceRuntime {
	t.Helper()
	Stop()
	controlMu.Lock()
	defer controlMu.Unlock()
	initRuntimeData(t.TempDir())
	generation++
	rt := newServiceRuntime(generation)
	rt.pool = pool
	rt.dir = dataDir
	rt.started = time.Now()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rt.listener = ln
	rt.port = ln.Addr().(*net.TCPAddr).Port
	rt.srv = &http.Server{Handler: rt.handler(h), BaseContext: func(net.Listener) context.Context { return rt.ctx }}
	svcMu.Lock()
	curRT, curSrv, curPort = rt, rt.srv, rt.port
	serviceState = stateRunning
	svcMu.Unlock()
	go func() {
		defer close(rt.serveDone)
		err := rt.srv.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			rt.fail(err)
		}
	}()
	t.Cleanup(Stop)
	return rt
}

func TestLifecycleSSEAndHandlerJoin(t *testing.T) {
	upstreamCancelled := make(chan struct{})
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(upstreamCancelled)
	}))
	defer fake.Close()
	entered, exited := make(chan struct{}), make(chan struct{})
	startLifecycleHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(exited)
		req, _ := http.NewRequestWithContext(r.Context(), "GET", fake.URL, nil)
		resp, err := upstreamClient(r.Context(), time.Minute).Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		close(entered)
		_, _ = io.Copy(w, resp.Body)
	}))
	resp := lifecycleGET(t, "/sse")
	defer resp.Body.Close()
	awaitLifecycle(t, entered, "SSE entry")
	Stop()
	awaitLifecycle(t, exited, "handler join")
	awaitLifecycle(t, upstreamCancelled, "upstream cancellation")
	if State() != stateStopped {
		t.Fatal("not stopped")
	}
}

func TestLifecycleCloseUnblocksSlowBody(t *testing.T) {
	entered, exited := make(chan struct{}), make(chan struct{})
	rt := startLifecycleHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		defer close(exited)
		_, _ = io.Copy(io.Discard, r.Body)
	}))
	conn, err := net.Dial("tcp", rt.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = fmt.Fprint(conn, "POST / HTTP/1.1\r\nHost: localhost\r\nContent-Length: 1000\r\n\r\na")
	awaitLifecycle(t, entered, "body reader")
	Stop()
	awaitLifecycle(t, exited, "forced Close handler join")
}

func TestLifecycleRequestDisconnectCancelsUpstream(t *testing.T) {
	entered, exited := make(chan struct{}), make(chan struct{})
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(entered); <-r.Context().Done(); close(exited) }))
	defer fake.Close()
	handlerDone := make(chan struct{})
	rt := startLifecycleHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(handlerDone)
		req, _ := http.NewRequestWithContext(r.Context(), "GET", fake.URL, nil)
		resp, err := upstreamClient(r.Context(), time.Minute).Do(req)
		if err == nil {
			resp.Body.Close()
		}
	}))
	conn, err := net.Dial("tcp", rt.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(conn, strings.NewReader("GET / HTTP/1.1\r\nHost: localhost\r\n\r\n"))
	awaitLifecycle(t, entered, "upstream entered")
	conn.Close()
	awaitLifecycle(t, exited, "upstream disconnected")
	awaitLifecycle(t, handlerDone, "disconnected handler")
}

func TestLifecycleServeFailureDrains(t *testing.T) {
	rt := startLifecycleHandler(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	exited := make(chan struct{})
	startTask(rt.ctx, func(ctx context.Context) { <-ctx.Done(); close(exited) })
	_ = rt.listener.Close() // Force an actual non-ErrServerClosed Serve result.
	awaitState(t, stateStopped)
	awaitLifecycle(t, exited, "failed Serve task drain")
	if LastErrorText() == "" {
		t.Fatal("Serve failure invisible")
	}
}

func TestLifecycleRealChatSSEStopNoRetryAndRestart(t *testing.T) {
	Stop()
	upstreamEntered, upstreamExited := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) != 1 {
			t.Error("cancelled chat retried")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		close(upstreamEntered)
		<-r.Context().Done()
		close(upstreamExited)
	}))
	defer fake.Close()
	cfgA, cfgB := lifecycleConfig(t), lifecycleConfig(t)
	dir := filepath.Dir(cfgA)
	if err := os.WriteFile(filepath.Join(dir, "accounts.json"), []byte(`{"phones":["synthetic-A"],"password":"synthetic-only"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tokens.json"), []byte(fmt.Sprintf(`{"synthetic-A":{"access":"synthetic-only","exp":%d}}`, time.Now().Add(time.Hour).Unix())), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Start(cfgA, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(Stop)
	rt := runtimeFromContext(serviceContext())
	// Route every upstream dial to localhost. No real upstream is contacted.
	localAddr := strings.TrimPrefix(fake.URL, "http://")
	rt.transport.Proxy = nil
	rt.transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, localAddr)
	}
	rt.transport.DialTLSContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, localAddr)
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Post(fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", currentPort()), "application/json", strings.NewReader(`{"stream":true,"model":"synthetic-model"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	awaitLifecycle(t, upstreamEntered, "real chat upstream")
	Stop()
	awaitLifecycle(t, upstreamExited, "real chat upstream cancellation")
	if calls.Load() != 1 {
		t.Fatal("retry after cancellation")
	}
	if err := Start(cfgB, 0); err != nil {
		t.Fatal(err)
	}
	if len(usageRange(0)) != 0 {
		t.Fatal("old chat usage crossed directory")
	}
	// Both storage seals must reject late submissions from a retained callback.
	if startTask(rt.ctx, func(context.Context) { t.Error("old callback admitted") }) {
		t.Fatal("old task admitted")
	}
}

func TestLifecycleStartingObservableAndBadConfigRollsBack(t *testing.T) {
	Stop()
	path := lifecycleConfig(t)
	// The known config lock is a deterministic initialization gate; State must
	// remain readable while Start is blocked in configuration publication.
	cfgMu.Lock()
	entered := make(chan struct{})
	result := make(chan error, 1)
	go func() { close(entered); result <- Start(path, 0) }()
	awaitLifecycle(t, entered, "Start dispatched")
	awaitState(t, stateStarting)
	cfgMu.Unlock()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	Stop()
	bad := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(bad, []byte("{"), 0600)
	if err := Start(bad, 0); err == nil {
		t.Fatal("bad config accepted")
	}
	if State() != stateStopped || currentPort() != 0 || LastErrorText() == "" {
		t.Fatal("failed start left live state")
	}
	if err := Start(path, 0); err != nil {
		t.Fatal(err)
	}
	Stop()
}

func TestLifecycleCatalogCacheResetOnNewDirectory(t *testing.T) {
	Stop()
	dirA, dirB := t.TempDir(), t.TempDir()
	initRuntimeData(dirA)
	saveCatalogCache(dirA, []catalogModel{{ID: "only-A"}})
	closeRuntimeData()
	initRuntimeData(dirB)
	if len(catalogSnapshot()) != 0 || catalogError() != "" {
		t.Fatal("new runtime inherited catalog")
	}
	closeRuntimeData()
}
