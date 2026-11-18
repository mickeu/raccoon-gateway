package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func lifecycleSyntheticConfig(t *testing.T) string {
	t.Helper()
	path := lifecycleConfig(t)
	dir := filepath.Dir(path)
	if err := os.WriteFile(filepath.Join(dir, "accounts.json"), []byte(`{"phones":["synthetic-A"],"password":"synthetic-only"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tokens.json"), []byte(fmt.Sprintf(`{"synthetic-A":{"access":"synthetic-only","exp":%d}}`, time.Now().Add(time.Hour).Unix())), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func lifecycleLocalUpstream(rt *serviceRuntime, url string) {
	addr := strings.TrimPrefix(url, "http://")
	rt.transport.Proxy = nil
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	rt.transport.DialContext, rt.transport.DialTLSContext = dial, dial
}

func TestLifecycleCatalogRejectsOldCancelledAndUnowned(t *testing.T) {
	Stop()
	if err := Start(lifecycleConfig(t), 0); err != nil {
		t.Fatal(err)
	}
	old := serviceContext()
	Stop()
	var calls atomic.Int32
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.WriteString(w, `{"data":{"categories":[{"models":[{"name":"forbidden"}]}]}}`)
	}))
	defer fake.Close()
	if err := Start(lifecycleSyntheticConfig(t), 0); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	rt := runtimeFromContext(serviceContext())
	lifecycleLocalUpstream(rt, fake.URL)
	saveCatalogCache(rt.dir, []catalogModel{{ID: "B-original"}})
	loadCatalogCache()
	before, err := os.ReadFile(filepath.Join(rt.dir, "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(rt.ctx)
	cancel()
	for _, ctx := range []context.Context{old, context.WithoutCancel(old), cancelled, context.Background(), nil} {
		catalogModels(ctx, true)
		if _, ok := kickCatalogRefresh(ctx); ok {
			t.Fatal("invalid source admitted")
		}
	}
	rt.catalogMu.Lock()
	active := rt.catalogDone != nil
	rt.catalogMu.Unlock()
	after, err := os.ReadFile(filepath.Join(rt.dir, "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	if active || calls.Load() != 0 || string(before) != string(after) || catalogSnapshot()[0].ID != "B-original" {
		t.Fatal("rejected source changed B requests/cache/task slot")
	}
}

func TestLifecycleCatalogConcurrentForceSharesResult(t *testing.T) {
	Stop()
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		io.WriteString(w, `{"data":{"categories":[{"models":[{"name":"shared-result"}]}]}}`)
	}))
	defer fake.Close()
	if err := Start(lifecycleSyntheticConfig(t), 0); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	rt := runtimeFromContext(serviceContext())
	lifecycleLocalUpstream(rt, fake.URL)
	done, ok := kickCatalogRefresh(rt.ctx)
	if !ok {
		t.Fatal("admission")
	}
	awaitLifecycle(t, entered, "catalog request")
	var wg sync.WaitGroup
	results := make(chan []catalogModel, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- catalogModels(rt.ctx, true) }()
	}
	for i := 0; i < 12; i++ {
		shared, ok := kickCatalogRefresh(rt.ctx)
		if !ok || shared != done {
			t.Fatal("force did not share flight")
		}
	}
	// Let all concurrent calls block on the held upstream before releasing it.
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	close(results)
	for ms := range results {
		if len(ms) != 1 || ms[0].ID != "shared-result" {
			t.Fatal("force did not receive shared result")
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("requests=%d", calls.Load())
	}
}

func TestLifecycleCatalogRequestReturnAndRootCancel(t *testing.T) {
	Stop()
	entered, cancelled := make(chan struct{}), make(chan struct{})
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(entered); <-r.Context().Done(); close(cancelled) }))
	defer fake.Close()
	if err := Start(lifecycleSyntheticConfig(t), 0); err != nil {
		t.Fatal(err)
	}
	rt := runtimeFromContext(serviceContext())
	lifecycleLocalUpstream(rt, fake.URL)
	request, cancel := context.WithCancel(rt.ctx)
	done, ok := kickCatalogRefresh(request)
	if !ok {
		t.Fatal("admission")
	}
	awaitLifecycle(t, entered, "root-owned refresh")
	cancel()
	select {
	case <-done:
		t.Fatal("request cancel ended admitted refresh")
	case <-time.After(20 * time.Millisecond):
	}
	Stop()
	awaitLifecycle(t, done, "refresh joined")
	awaitLifecycle(t, cancelled, "upstream cancelled")
	if len(catalogSnapshot()) != 0 || catalogError() != "" {
		t.Fatal("cancelled refresh published cache/error")
	}
	if _, err := os.Stat(filepath.Join(rt.dir, "catalog.json")); !os.IsNotExist(err) {
		t.Fatal("cancelled refresh wrote cache")
	}
	rt.catalogMu.Lock()
	active := rt.catalogDone != nil
	rt.catalogMu.Unlock()
	if active {
		t.Fatal("refresh slot not released")
	}
}

func TestLifecycleCatalogRejectedAdmissionReleasesSlot(t *testing.T) {
	rt := newServiceRuntime(999)
	defer rt.cancel()
	// A sealed but not-yet-cancelled runtime is the real seal/cancel interleaving.
	rt.mu.Lock()
	rt.sealed = true
	rt.mu.Unlock()
	done, ok := kickCatalogRefresh(rt.ctx)
	if ok || done == nil {
		t.Fatal("expected rejected admission after slot reservation")
	}
	awaitLifecycle(t, done, "rejected flight close")
	rt.catalogMu.Lock()
	active := rt.catalogDone != nil
	rt.catalogMu.Unlock()
	if active {
		t.Fatal("rejection leaked slot")
	}
	rt.tasks.Wait()
}

func TestLifecycleRealStartListenerFailureDrains(t *testing.T) {
	Stop()
	if err := Start(lifecycleConfig(t), 0); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	rt := runtimeFromContext(serviceContext())
	entered, exited := make(chan struct{}), make(chan struct{})
	if !startTask(rt.ctx, func(ctx context.Context) { close(entered); <-ctx.Done(); close(exited) }) {
		t.Fatal("admission")
	}
	awaitLifecycle(t, entered, "real Start task")
	if err := rt.listener.Close(); err != nil {
		t.Fatal(err)
	}
	awaitState(t, stateStopped)
	awaitLifecycle(t, rt.serveDone, "actual Start Serve callback finished")
	awaitLifecycle(t, exited, "actual Start task joined")
	if LastErrorText() == "" {
		t.Fatal("listener error not retained")
	}
	if err := Start(lifecycleConfig(t), 0); err != nil {
		t.Fatal(err)
	}
	now := runtimeFromContext(serviceContext())
	rt.fail(errors.New("late old listener failure"))
	stopGeneration(rt)
	if State() != stateRunning || runtimeFromContext(serviceContext()) != now || LastErrorText() != "" {
		t.Fatal("late identity changed new runtime")
	}
}

func TestLifecycleRealStartWaitsForServeErrorTail(t *testing.T) {
	Stop()
	entered, release, tail := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	err := startService(lifecycleConfig(t), 0, startupDependencies{serveError: func(rt *serviceRuntime, err error) {
		rt.fail(err)
		close(entered)
		<-release
		// This is deliberately after fail has already dispatched its Stop barrier.
		rt.fail(errors.New("late callback tail"))
		close(tail)
	}})
	if err != nil {
		t.Fatal(err)
	}
	rt := runtimeFromContext(serviceContext())
	if err := rt.listener.Close(); err != nil {
		t.Fatal(err)
	}
	awaitLifecycle(t, entered, "Serve callback tail entered")
	stopped := make(chan struct{})
	go func() { Stop(); close(stopped) }()
	select {
	case <-rt.serveDone:
		t.Fatal("Serve done preceded callback tail")
	case <-time.After(20 * time.Millisecond):
	}
	select {
	case <-stopped:
		t.Fatal("Stop escaped callback tail")
	default:
	}
	if State() != stateStopping {
		t.Fatal("tail not in Stopping")
	}
	unblock()
	awaitLifecycle(t, tail, "callback finished")
	awaitLifecycle(t, stopped, "Stop joined callback")
	if err := Start(lifecycleConfig(t), 0); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	now := runtimeFromContext(serviceContext())
	rt.fail(errors.New("old tail after restart"))
	stopGeneration(rt)
	if runtimeFromContext(serviceContext()) != now || State() != stateRunning || LastErrorText() != "" {
		t.Fatal("old callback crossed identity")
	}
}

func TestLifecycleStopDuringStartingWaitsForInitialization(t *testing.T) {
	Stop()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	path := lifecycleConfig(t)
	result := make(chan error, 1)
	go func() {
		result <- startService(path, 0, startupDependencies{initData: func(dir string) {
			close(entered)
			<-release
			initRuntimeData(dir)
		}})
	}()
	awaitLifecycle(t, entered, "initialization gate")
	if State() != stateStarting {
		t.Fatal("Starting not observable")
	}
	called, stopped := make(chan struct{}), make(chan struct{})
	go func() { close(called); Stop(); close(stopped) }()
	awaitLifecycle(t, called, "concurrent Stop dispatched")
	select {
	case <-stopped:
		t.Fatal("Stop returned while synchronous init blocked")
	case <-time.After(20 * time.Millisecond):
	}
	if State() != stateStarting {
		t.Fatal("Stop altered serialized Starting")
	}
	unblock()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	awaitLifecycle(t, stopped, "Stop after initialization")
	if State() != stateStopped || currentPort() != 0 {
		t.Fatal("not stopped after serialized startup")
	}
}

func TestLifecycleInitializationPanicClosesResourcesAndRestarts(t *testing.T) {
	Stop()
	path := lifecycleConfig(t)
	var bound net.Listener
	err := startService(path, 0, startupDependencies{
		listen: func(network, addr string) (net.Listener, error) {
			var err error
			bound, err = net.Listen(network, addr)
			return bound, err
		},
		initData: func(dir string) {
			initRuntimeData(dir)
			dayAddReq()
			dayAddTokens(19)
			if err := usageWrite(usageRec{Ts: time.Now().Unix(), Model: "before-init-panic", P: 19, St: "ok"}); err != nil {
				panic("test write failure")
			}
			panic("sensitive injected value")
		},
	})
	if err == nil || !strings.Contains(err.Error(), "gateway initialization panic") || strings.Contains(err.Error(), "sensitive") {
		t.Fatal("panic not safely converted")
	}
	if State() != stateStopped || currentPort() != 0 || LastErrorText() == "" {
		t.Fatal("panic left runtime active")
	}
	again, e := net.Listen("tcp", bound.Addr().String())
	if e != nil {
		t.Fatalf("listener leaked: %v", e)
	}
	again.Close()
	if e := usageWrite(usageRec{Ts: time.Now().Unix(), Model: "must-reject"}); e == nil {
		t.Fatal("panic rollback did not seal usage")
	}
	req, tok := daySnapshot()
	dayAddReq()
	dayAddTokens(7)
	r2, t2 := daySnapshot()
	if req != r2 || tok != t2 {
		t.Fatal("panic rollback did not seal day")
	}
	if err := Start(path, 0); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	rows := usageRange(0)
	if len(rows) != 1 || rows[0].Model != "before-init-panic" {
		t.Fatal("partial initialized storage not flushed")
	}
}

func TestLifecycleRegisteredTaskPanicRetiresAndKeepsError(t *testing.T) {
	Stop()
	if err := Start(lifecycleConfig(t), 0); err != nil {
		t.Fatal(err)
	}
	rt := runtimeFromContext(serviceContext())
	sibling := make(chan struct{})
	if !startTask(rt.ctx, func(ctx context.Context) { <-ctx.Done(); close(sibling) }) {
		t.Fatal("sibling admission")
	}
	if !startTask(rt.ctx, func(context.Context) { panic("do not disclose") }) {
		t.Fatal("panic task admission")
	}
	awaitState(t, stateStopped)
	awaitLifecycle(t, sibling, "panic sibling cancellation")
	if LastErrorText() != "background task panic" {
		t.Fatalf("wrong panic error: %q", LastErrorText())
	}
	if usageWrite(usageRec{Ts: time.Now().Unix()}) == nil {
		t.Fatal("panic did not seal usage")
	}
	if err := Start(lifecycleConfig(t), 0); err != nil {
		t.Fatal(err)
	}
	Stop()
}

func TestLifecycleLastWriterUsageDayJoinSealAndDirectoryIsolation(t *testing.T) {
	Stop()
	cfgA, cfgB := lifecycleConfig(t), lifecycleConfig(t)
	if err := Start(cfgA, 0); err != nil {
		t.Fatal(err)
	}
	old := runtimeFromContext(serviceContext())
	cancelled, release, written := make(chan struct{}), make(chan struct{}), make(chan struct{})
	writeErr := make(chan error, 1)
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	if !startTask(old.ctx, func(ctx context.Context) {
		<-ctx.Done()
		close(cancelled)
		<-release
		dayAddReq()
		dayAddTokens(41)
		writeErr <- usageWrite(usageRec{Ts: time.Now().Unix(), Model: "A-final", P: 41, Known: true, Final: true, St: "ok"})
		close(written)
	}) {
		t.Fatal("writer admission")
	}
	stopped := make(chan struct{})
	go func() { Stop(); close(stopped) }()
	awaitLifecycle(t, cancelled, "last writer cancellation")
	if State() != stateStopping {
		t.Fatal("stopped before writer join")
	}
	status := usagePersistenceStatus()
	if status["closed"] == true {
		t.Fatal("storage sealed before writer joined")
	}
	started := make(chan error, 1)
	go func() { started <- Start(cfgB, 0) }()
	select {
	case <-stopped:
		t.Fatal("Stop escaped last writer")
	case <-time.After(20 * time.Millisecond):
	}
	select {
	case <-started:
		t.Fatal("new directory crossed old writer")
	default:
	}
	unblock()
	awaitLifecycle(t, written, "final usage/day submitted")
	if err := <-writeErr; err != nil {
		t.Fatalf("writer rejected before join: %v", err)
	}
	awaitLifecycle(t, stopped, "writer join and seal")
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	defer Stop()
	if len(usageRange(0)) != 0 {
		t.Fatal("A usage leaked into B")
	}
	req, tok := daySnapshot()
	if req != 0 || tok != 0 {
		t.Fatal("A day leaked into B")
	}
	if startTask(old.ctx, func(context.Context) { t.Error("old callback entered B") }) {
		t.Fatal("old callback admitted")
	}
	dirA := filepath.Dir(cfgA)
	raw, err := os.ReadFile(filepath.Join(dirA, "stats_day.json"))
	if err != nil {
		t.Fatal(err)
	}
	var df dayFile
	if json.Unmarshal(raw, &df) != nil || df.Req != 1 || df.Tokens != 41 {
		t.Fatal("last day write not durable")
	}
	files, err := filepath.Glob(filepath.Join(dirA, "usage", "*.jsonl"))
	if err != nil || len(files) != 1 {
		t.Fatal("missing last usage file")
	}
	usageBefore, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var row usageRec
	if json.Unmarshal([]byte(strings.TrimSpace(string(usageBefore))), &row) != nil || row.Model != "A-final" || row.P != 41 {
		t.Fatal("last usage write not durable")
	}
	Stop()
	if usageWrite(usageRec{Ts: time.Now().Unix(), Model: "after-stop"}) == nil {
		t.Fatal("sealed store accepted late write")
	}
	dayAddReq()
	dayAddTokens(9)
	req, tok = daySnapshot()
	if req != 0 || tok != 0 {
		t.Fatal("sealed day accepted late write")
	}
	usageAfter, err := os.ReadFile(files[0])
	if err != nil || string(usageBefore) != string(usageAfter) {
		t.Fatal("B close changed A usage")
	}
	rawAfter, err := os.ReadFile(filepath.Join(dirA, "stats_day.json"))
	if err != nil || string(raw) != string(rawAfter) {
		t.Fatal("B close changed A day")
	}
}

func TestLifecycleCloseErrorRetainedWithoutStickingStopping(t *testing.T) {
	Stop()
	path := lifecycleConfig(t)
	if err := Start(path, 0); err != nil {
		t.Fatal(err)
	}
	rt := runtimeFromContext(serviceContext())
	if err := usageWrite(usageRec{Ts: time.Now().Unix(), Model: "retry-original-dir", St: "ok"}); err != nil {
		t.Fatal(err)
	}
	usagePath := filepath.Join(rt.dir, "usage")
	if err := os.Remove(usagePath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(usagePath, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	// Restore and flush even if an assertion fails, so queued test data cannot
	// contaminate the next test. This uses only the existing public data API.
	defer func() { os.Remove(usagePath); os.MkdirAll(usagePath, 0700); usageFlush(); Stop() }()
	rt.fail(errors.New("original runtime fault"))
	awaitState(t, stateStopped)
	text := LastErrorText()
	if !strings.Contains(text, "original runtime fault") || !strings.Contains(text, "not a directory") {
		t.Fatalf("close error not merged: %q", text)
	}
	if status := usagePersistenceStatus(); status["closed"] != true {
		t.Fatalf("failure did not seal: %v", status)
	}
}

func TestLifecycleInitializationPanicMergesCloseError(t *testing.T) {
	Stop()
	path := lifecycleConfig(t)
	usagePath := filepath.Join(filepath.Dir(path), "usage")
	defer func() { os.Remove(usagePath); os.MkdirAll(usagePath, 0700); usageFlush(); Stop() }()
	err := startService(path, 0, startupDependencies{initData: func(dir string) {
		initRuntimeData(dir)
		if err := usageWrite(usageRec{Ts: time.Now().Unix(), Model: "rollback-retry"}); err != nil {
			panic("setup")
		}
		if err := os.Remove(usagePath); err != nil {
			panic("setup")
		}
		if err := os.WriteFile(usagePath, []byte("blocked"), 0600); err != nil {
			panic("setup")
		}
		panic("initialization")
	}})
	if err == nil || !strings.Contains(err.Error(), "gateway initialization panic") || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("rollback errors not combined: %v", err)
	}
	if State() != stateStopped || LastErrorText() != err.Error() {
		t.Fatal("rollback status lost errors")
	}
}

func TestLifecycleCatalogSurvivesActualHTTPRequestReturn(t *testing.T) {
	Stop()
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	cancelled := make(chan struct{})
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			close(cancelled)
			return
		case <-release:
		}
		io.WriteString(w, `{"data":{"categories":[{"models":[{"name":"after-http-return"}]}]}}`)
	}))
	defer fake.Close()
	if err := Start(lifecycleSyntheticConfig(t), 0); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	rt := runtimeFromContext(serviceContext())
	lifecycleLocalUpstream(rt, fake.URL)
	resp := lifecycleGET(t, "/panel/api/models?refresh=1")
	_, err := io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	rt.catalogMu.Lock()
	done := rt.catalogDone
	rt.catalogMu.Unlock()
	if done == nil {
		t.Fatal("request return discarded in-flight refresh")
	}
	select {
	case <-cancelled:
		t.Fatal("HTTP return cancelled refresh root")
	default:
	}
	unblock()
	awaitLifecycle(t, done, "refresh after HTTP response")
	ms := catalogSnapshot()
	if len(ms) != 1 || ms[0].ID != "after-http-return" {
		t.Fatal("detached request task did not publish result")
	}
}

// Reports the initial precheck, allowing cancellation while admission is blocked
// on rt.mu. Err still delegates to a real cancellable context.
type lifecycleAdmissionContext struct {
	context.Context
	checked chan struct{}
	once    sync.Once
}

func (c *lifecycleAdmissionContext) Err() error {
	err := c.Context.Err()
	c.once.Do(func() { close(c.checked) })
	return err
}
func TestLifecycleCancellationWhileWaitingForAdmission(t *testing.T) {
	rt := newServiceRuntime(1000)
	defer rt.cancel()
	base, cancel := context.WithCancel(rt.ctx)
	defer cancel()
	source := &lifecycleAdmissionContext{Context: base, checked: make(chan struct{})}
	rt.mu.Lock()
	result := make(chan bool, 1)
	var ran atomic.Bool
	go func() { result <- startTask(source, func(context.Context) { ran.Store(true) }) }()
	awaitLifecycle(t, source.checked, "initial admission precheck")
	cancel()
	rt.mu.Unlock()
	if <-result {
		t.Fatal("cancelled source admitted after lock wait")
	}
	rt.tasks.Wait()
	if ran.Load() {
		t.Fatal("rejected task ran")
	}
}
