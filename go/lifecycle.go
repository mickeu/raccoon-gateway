package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	stateStopped = iota
	stateStarting
	stateRunning
	stateStopping
)

// Control operations serialize generations. State readers only take svcMu and
// remain responsive while initialization or shutdown is in progress.
var controlMu sync.Mutex

const shutdownGrace = 2 * time.Second

type runtimeContextKey struct{}

type serviceRuntime struct {
	id        uint64
	ctx       context.Context
	cancel    context.CancelFunc
	srv       *http.Server
	listener  net.Listener
	port      int
	started   time.Time
	pool      *Pool
	dir       string
	transport *http.Transport

	mu        sync.Mutex
	sealed    bool
	tasks     sync.WaitGroup
	serveDone chan struct{}

	catalogMu   sync.Mutex
	catalogDone chan struct{}
}

func newServiceRuntime(id uint64) *serviceRuntime {
	// Clone the standard transport when possible; do not panic if a test or
	// embedding host replaced DefaultTransport with a different RoundTripper.
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		base = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	rt := &serviceRuntime{id: id, serveDone: make(chan struct{}), transport: base.Clone()}
	root := context.WithValue(context.Background(), runtimeContextKey{}, rt)
	rt.ctx, rt.cancel = context.WithCancel(root)
	return rt
}

func runtimeFromContext(ctx context.Context) *serviceRuntime {
	if ctx == nil {
		return nil
	}
	rt, _ := ctx.Value(runtimeContextKey{}).(*serviceRuntime)
	return rt
}

var stoppedContext = func() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}()

func serviceContext() context.Context {
	svcMu.Lock()
	defer svcMu.Unlock()
	if curRT == nil {
		return stoppedContext
	}
	return curRT.ctx
}

func (rt *serviceRuntime) admit(source context.Context) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.sealed || rt.ctx.Err() != nil || source.Err() != nil {
		return false
	}
	rt.tasks.Add(1)
	return true
}

// startTask never looks up a new generation. The parent context must carry
// its owner, preventing an old callback from submitting work to a new runtime.
// Asynchronous work outlives its triggering HTTP request, but never its runtime.
func startTask(ctx context.Context, fn func(context.Context)) bool {
	rt := runtimeFromContext(ctx)
	if rt == nil || ctx.Err() != nil || !rt.admit(ctx) {
		return false
	}
	go func() {
		defer rt.tasks.Done()
		defer func() {
			if recover() != nil {
				// Do not expose panic values (which may contain credentials).
				rt.fail(errors.New("background task panic"))
			}
		}()
		fn(rt.ctx)
	}()
	return true
}

func waitContext(ctx context.Context, d time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return ctx.Err() == nil
	}
}

func (rt *serviceRuntime) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !rt.admit(r.Context()) {
			http.Error(w, "gateway stopping", http.StatusServiceUnavailable)
			return
		}
		defer rt.tasks.Done()
		// BaseContext normally supplies rt.ctx. Merge explicitly as well so
		// test handlers and future alternate transports preserve both owners.
		ctx, cancel := context.WithCancel(context.WithValue(r.Context(), runtimeContextKey{}, rt))
		stop := context.AfterFunc(rt.ctx, cancel)
		defer func() { stop(); cancel() }()
		if rt.ctx.Err() != nil {
			cancel()
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (rt *serviceRuntime) seal() {
	rt.mu.Lock()
	rt.sealed = true
	rt.mu.Unlock()
	rt.cancel()
}

func State() int {
	svcMu.Lock()
	defer svcMu.Unlock()
	return serviceState
}

func (rt *serviceRuntime) fail(err error) {
	svcMu.Lock()
	if curRT != rt || serviceState != stateRunning {
		svcMu.Unlock()
		return
	}
	lastErr = err.Error()
	serviceState = stateStopping
	rt.seal()
	svcMu.Unlock()
	// A worker cannot join itself. The control operation performs the barrier
	// after that worker returns; identity is rechecked after taking controlMu.
	go stopGeneration(rt)
}

func stopGeneration(want *serviceRuntime) {
	controlMu.Lock()
	defer controlMu.Unlock()
	stopLocked(want)
}

// stopLocked holds controlMu throughout the barrier. No new generation can
// replace business globals until every old writer and final flush has exited.
func stopLocked(want *serviceRuntime) error {
	svcMu.Lock()
	rt := curRT
	if rt == nil || (want != nil && rt != want) {
		svcMu.Unlock()
		return nil
	}
	serviceState = stateStopping
	rt.seal()
	svcMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	_ = rt.srv.Shutdown(ctx)
	cancel()
	// Shutdown does not force a stuck body read/downstream write to return.
	// Always close connections, then wait for handlers rather than assuming
	// that either HTTP API joins them.
	_ = rt.srv.Close()
	_ = rt.listener.Close()
	<-rt.serveDone
	rt.tasks.Wait()
	rt.transport.CloseIdleConnections()
	closeErr := closeRuntimeData()

	svcMu.Lock()
	if curRT == rt {
		if closeErr != nil {
			if lastErr != "" {
				closeErr = errors.Join(errors.New(lastErr), closeErr)
			}
			lastErr = closeErr.Error()
		}
		curRT, curSrv, curPort = nil, nil, 0
		serviceState = stateStopped
	}
	svcMu.Unlock()
	logf("网关已停止（代 %d，任务已退出）", rt.id)
	return closeErr
}

func Stop() { stopGeneration(nil) }

// Callers must create requests with ctx as well. The transport is owned by
// that generation and its idle sockets are closed after all users have joined.
func upstreamClient(ctx context.Context, timeout time.Duration) *http.Client {
	if rt := runtimeFromContext(ctx); rt != nil {
		return &http.Client{Timeout: timeout, Transport: rt.transport}
	}
	return &http.Client{Timeout: timeout}
}
