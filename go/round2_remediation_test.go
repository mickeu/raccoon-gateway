package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

func r2Healthy(t *testing.T, p *Pool) {
	t.Helper()
	for _, ph := range p.phonesSnapshot() {
		p.mu.Lock()
		s := *p.stateOf(ph)
		p.mu.Unlock()
		if s.Fails != 0 || s.Fail != 0 || s.CoolUntil != 0 {
			t.Fatalf("cancel punished %s: %+v", ph, s)
		}
	}
}
func TestR2AuthCancellationStages(t *testing.T) {
	for _, stage := range []string{"login", "refresh", "login-after-refresh"} {
		t.Run(stage, func(t *testing.T) {
			p := dataSetup(t, "A", "B")
			p.mu.Lock()
			delete(p.tokens, "A")
			if stage != "login" {
				p.tokens["A"] = &tokenRec{Refresh: "synthetic"}
			}
			p.mu.Unlock()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			dataMock(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if stage == "login-after-refresh" && calls == 1 {
					return dataResponse(401, `{}`), nil
				}
				cancel()
				return nil, ctx.Err()
			})
			handleChat(httptest.NewRecorder(), httptest.NewRequest("POST", "/chat", strings.NewReader(`{}`)).WithContext(ctx))
			want := 1
			if stage == "login-after-refresh" {
				want = 2
			}
			if calls != want {
				t.Fatalf("cancel admitted extra auth/chat calls: %d", calls)
			}
			r2Healthy(t, p)
			r2Healthy(t, newPool(p.dir))
			rows := usageRange(0)
			if len(rows) != 1 || rows[0].St != "error" {
				t.Fatalf("usage=%+v", rows)
			}
		})
	}
}
func TestR2AuthWaiterLeavesBeforeLeader(t *testing.T) {
	p := dataSetup(t, "A")
	p.mu.Lock()
	delete(p.tokens, "A")
	p.mu.Unlock()
	entered, release := make(chan struct{}), make(chan struct{})
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		close(entered)
		<-release
		return dataResponse(200, `{"data":{"access_token":"synthetic"}}`), nil
	})
	leader := make(chan error, 1)
	go func() { _, err := p.token(context.Background(), "A"); leader <- err }()
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		handleChat(httptest.NewRecorder(), httptest.NewRequest("POST", "/chat", strings.NewReader(`{}`)).WithContext(ctx))
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		close(release)
		<-leader
		t.Fatal("canceled waiter blocked on auth leader")
	}
	r2Healthy(t, p)
	close(release)
	if err := <-leader; err != nil {
		t.Fatal(err)
	}
}
func TestR2AuthRuntimeRootCancellation(t *testing.T) {
	for _, refresh := range []bool{false, true} {
		t.Run(fmt.Sprint(refresh), func(t *testing.T) {
			p := dataSetup(t, "A", "B")
			p.mu.Lock()
			delete(p.tokens, "A")
			if refresh {
				p.tokens["A"] = &tokenRec{Refresh: "synthetic"}
			}
			p.mu.Unlock()
			rt := newServiceRuntime(902)
			rt.pool = p
			rt.dir = p.dir
			entered := make(chan struct{})
			calls := 0
			rt.transport.RegisterProtocol("https", dataTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				close(entered)
				<-r.Context().Done()
				return nil, r.Context().Err()
			}))
			done := make(chan struct{})
			go func() {
				rt.handler(http.HandlerFunc(handleChat)).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/chat", strings.NewReader(`{}`)))
				close(done)
			}()
			<-entered
			rt.seal()
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("root cancel failed to release auth")
			}
			rt.tasks.Wait()
			rt.transport.CloseIdleConnections()
			if calls != 1 {
				t.Fatalf("calls=%d", calls)
			}
			r2Healthy(t, p)
			rows := usageRange(0)
			if len(rows) != 1 || rows[0].St != "error" {
				t.Fatalf("usage=%+v", rows)
			}
		})
	}
}
func TestR2AuthRealFailureStillCools(t *testing.T) {
	p := dataSetup(t, "A")
	p.mu.Lock()
	delete(p.tokens, "A")
	p.mu.Unlock()
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		return dataResponse(401, `{"error":"synthetic denied"}`), nil
	})
	handleChat(httptest.NewRecorder(), httptest.NewRequest("POST", "/chat", strings.NewReader(`{}`)))
	p.mu.Lock()
	s := *p.stateOf("A")
	p.mu.Unlock()
	if s.Fails != 1 || s.CoolUntil <= time.Now().Unix() {
		t.Fatalf("real 401 not cooled: %+v", s)
	}
}
func r2Overview(t *testing.T) (string, bool, bool, int64) {
	t.Helper()
	w := httptest.NewRecorder()
	handleUsageOverview(w, httptest.NewRequest("GET", "/panel/api/usage/overview?range=all", nil))
	var out struct {
		Persistence struct {
			Error    string
			Durable  bool
			Accepted bool `json:"accepted_durable"`
		}
		Totals struct{ Requests int64 }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Persistence.Error, out.Persistence.Durable, out.Persistence.Accepted, out.Totals.Requests
}
func TestR2UsageDirectoryTransientErrors(t *testing.T) {
	for _, fault := range []syscall.Errno{syscall.ENOTDIR, syscall.EACCES, syscall.EIO} {
		t.Run(fault.Error(), func(t *testing.T) {
			dataSetup(t, "A")
			if msg, durable, _, n := r2Overview(t); msg != "" || !durable || n != 0 {
				t.Fatal("normal empty directory unhealthy")
			}
			if err := usageWrite(usageRec{Ts: time.Now().Unix(), St: "ok", Model: "synthetic"}); err != nil {
				t.Fatal(err)
			}
			if err := usageFlush(); err != nil {
				t.Fatal(err)
			}
			original := usageReadDir
			t.Cleanup(func() { usageReadDir = original })
			usageReadDir = func(path string) ([]os.DirEntry, error) {
				return nil, &os.PathError{Op: "readdir", Path: path, Err: fault}
			}
			for i := 0; i < 2; i++ {
				msg, durable, accepted, _ := r2Overview(t)
				if !strings.Contains(msg, fault.Error()) || durable || !accepted {
					t.Fatalf("directory error hidden: %q durable=%t accepted=%t", msg, durable, accepted)
				}
				if err := usageFlush(); !errors.Is(err, fault) {
					t.Fatalf("empty flush lost source error: %v", err)
				}
			}
			usageReadDir = original
			if msg, durable, _, n := r2Overview(t); msg != "" || !durable || n != 1 {
				t.Fatalf("recovery not visible: %q %t %d", msg, durable, n)
			}
		})
	}
}

func TestR2CreditIdentityInvalidation(t *testing.T) {
	for _, mode := range []string{"cold-edited", "hot-edited", "same-pool-cold"} {
		t.Run(mode, func(t *testing.T) {
			p := dataSetup(t, "A")
			calls := 0
			dataMock(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if strings.Contains(r.URL.Path, "login_with_password") {
					return dataResponse(200, `{"data":{"access_token":"synthetic"}}`), nil
				}
				if strings.HasSuffix(r.URL.Path, "/balance") {
					return dataResponse(200, `{"data":{"points":100}}`), nil
				}
				return dataResponse(200, `{"data":{"list":[]}}`), nil
			})
			if !p.creditToday(context.Background(), true, false).Known {
				t.Fatal("fixture not fresh")
			}
			if mode != "same-pool-cold" {
				if err := p.setAccounts([]byte(`{"phones":["A","B"],"password":"synthetic"}`)); err != nil {
					t.Fatal(err)
				}
			}
			if mode != "hot-edited" {
				dir := p.dir
				closeRuntimeData()
				initRuntimeData(dir)
				p = pool
			}
			loadCreditSnap()
			f := creditAccountFields(accountID("A"))
			if !f.Balance.Known || f.Balance.Value != 100 {
				t.Fatal("proven A history discarded")
			}
			if mode != "same-pool-cold" && creditAccountFields(accountID("B")).Balance.Known {
				t.Fatal("B history fabricated")
			}
			before := calls
			out := p.creditToday(context.Background(), false, false)
			if mode == "same-pool-cold" {
				if calls != before {
					t.Fatal("same fresh pool refreshed")
				}
			} else {
				if calls == before || !out.Known || out.Accounts != 2 {
					t.Fatalf("invalid cache TTL reused: calls=%d out=%+v", calls-before, out)
				}
			}
		})
	}
}
func TestR2SSEExpectedChoiceMatrix(t *testing.T) {
	finish := func(indices string) string { return "data: {\"choices\":[" + indices + "]}\n\n" }
	usage := "data: {\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":9}}\n\n"
	c0 := `{"index":0,"finish_reason":"stop"}`
	c1 := `{"index":1,"finish_reason":"stop"}`
	c2 := `{"index":2,"finish_reason":"stop"}`
	for _, tc := range []struct {
		name string
		n    int
		body string
		ok   bool
	}{
		{"single-zero", 1, finish(c0) + usage, true},
		{"single-one-invalid", 1, usage + finish(c1), false},
		{"single-missing-index-compatible", 1, finish(`{"finish_reason":"stop"}`) + usage, true},
		{"pair-normal", 2, finish(c0+","+c1) + usage, true},
		{"pair-out-of-range", 2, usage + finish(c0+","+c2), false},
		{"pair-duplicate-event", 2, usage + finish(c0+","+c0), false},
		{"pair-duplicate-across-events", 2, finish(c0) + finish(c0) + usage, false},
		{"pair-missing", 2, finish(c1) + usage, false},
		{"pair-omitted-index", 2, usage + finish(`{"finish_reason":"stop"},{"finish_reason":"stop"}`), false},
		{"done-existing-contract", 2, usage + "data: [DONE]\n\n", true},
		{"zero-usage", 1, finish(c0) + "data: {\"usage\":{\"prompt_tokens\":0,\"completion_tokens\":0}}\n\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dataSetup(t, "A")
			dataMock(t, func(r *http.Request) (*http.Response, error) { return dataResponse(200, tc.body), nil })
			w := httptest.NewRecorder()
			handleChat(w, httptest.NewRequest("POST", "/chat", strings.NewReader(fmt.Sprintf(`{"n":%d,"stream":true}`, tc.n))))
			rows := usageRange(0)
			if len(rows) != 1 {
				t.Fatalf("rows=%d", len(rows))
			}
			row := rows[0]
			_, tokens := daySnapshot()
			if (row.St == "ok") != tc.ok || row.Final != tc.ok || row.Known != tc.ok {
				t.Fatalf("result=%+v", row)
			}
			if !tc.ok && (!row.Partial || tokens != 0 || row.PartialP != 7 || row.PartialC != 9) {
				t.Fatalf("partial lost or finalized: %+v tokens=%d", row, tokens)
			}
			if !strings.HasPrefix(tc.body, w.Body.String()) || w.Body.Len() == 0 {
				t.Fatal("wire bytes rewritten")
			}
			if tc.ok && w.Body.String() != tc.body {
				t.Fatal("complete wire truncated")
			}
			if tc.name == "zero-usage" && (tokens != 0 || row.P != 0 || row.C != 0) {
				t.Fatal("zero usage lost")
			}
		})
	}
}

func TestR2StartupInvalidSnapshotRefresh(t *testing.T) {
	p := dataSetup(t, "A")
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/balance") {
			return dataResponse(200, `{"data":{"points":100}}`), nil
		}
		return dataResponse(200, `{"data":{"list":[]}}`), nil
	})
	if !p.creditToday(context.Background(), true, false).Known {
		t.Fatal("fixture")
	}
	if err := p.setAccounts([]byte(`{"phones":["A","B"],"password":"synthetic"}`)); err != nil {
		t.Fatal(err)
	}
	path := p.dir + "/config.json"
	if err := os.WriteFile(path, []byte(`{"listen":"127.0.0.1:0","checkin_enabled":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{}, 10)
	tr := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("test forbids non-mock network")
	}}
	tr.RegisterProtocol("https", dataTransport(func(r *http.Request) (*http.Response, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	}))
	defer Stop()
	deps := startupDependencies{newRuntime: func(id uint64) *serviceRuntime {
		rt := newServiceRuntime(id)
		rt.transport.CloseIdleConnections()
		rt.transport = tr
		return rt
	}}
	if err := startService(path, 0, deps); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("startup did not immediately refresh mismatched snapshot")
	}
	Stop()
	r2Healthy(t, pool)
}
func TestR2StopCancelsAuthenticationWithoutCooling(t *testing.T) {
	for _, refresh := range []bool{false, true} {
		t.Run(fmt.Sprint(refresh), func(t *testing.T) {
			Stop()
			path := lifecycleConfig(t)
			if err := Start(path, 0); err != nil {
				t.Fatal(err)
			}
			defer Stop()
			rt := runtimeFromContext(serviceContext())
			p := rt.pool
			if err := p.setAccounts([]byte(`{"phones":["A","B"],"password":"synthetic"}`)); err != nil {
				t.Fatal(err)
			}
			p.mu.Lock()
			if refresh {
				p.tokens["A"] = &tokenRec{Refresh: "synthetic"}
			}
			p.mu.Unlock()
			entered := make(chan struct{})
			calls := 0
			rt.transport.RegisterProtocol("https", dataTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				close(entered)
				<-r.Context().Done()
				return nil, r.Context().Err()
			}))
			done := make(chan struct{})
			go func() {
				rt.handler(http.HandlerFunc(handleChat)).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/chat", strings.NewReader(`{}`)))
				close(done)
			}()
			<-entered
			Stop()
			<-done
			if State() != stateStopped || calls != 1 {
				t.Fatal("stop join/retry violation")
			}
			r2Healthy(t, p)
			r2Healthy(t, newPool(p.dir))
			rows := usageRange(0)
			if len(rows) != 1 || rows[0].St != "error" {
				t.Fatalf("stop usage=%+v", rows)
			}
		})
	}
}

func TestR2HotEditHandlerSchedulesRefresh(t *testing.T) {
	p := dataSetup(t, "A")
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/balance") {
			return dataResponse(200, `{"data":{"points":100}}`), nil
		}
		return dataResponse(200, `{"data":{"list":[]}}`), nil
	})
	if !p.creditToday(context.Background(), true, false).Known {
		t.Fatal("fixture")
	}
	rt := newServiceRuntime(905)
	rt.pool = p
	rt.dir = p.dir
	rt.transport.RegisterProtocol("https", dataTransport(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() }))
	defer func() { rt.seal(); rt.tasks.Wait(); rt.transport.CloseIdleConnections() }()
	w := httptest.NewRecorder()
	handlePanelAccounts(w, httptest.NewRequest("POST", "/panel/api/accounts", strings.NewReader(`{"phones":["A","B"],"password":"synthetic"}`)).WithContext(rt.ctx))
	if w.Code != 200 || creditRefreshing != 1 {
		t.Fatal("hot edit did not schedule refresh")
	}
	if creditAccountFields(accountID("B")).Balance.Known {
		t.Fatal("invented new-account history")
	}
}
func TestR2LateSnapshotDoesNotRestoreInvalidatedAggregate(t *testing.T) {
	p := dataSetup(t, "A")
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/balance") {
			return dataResponse(200, `{"data":{"points":100}}`), nil
		}
		return dataResponse(200, `{"data":{"list":[]}}`), nil
	})
	if !p.creditToday(context.Background(), true, false).Known {
		t.Fatal("fixture")
	}
	dir := p.dir
	closeRuntimeData()
	initRuntimeData(dir)
	p = pool
	// Edit credentials without changing IDs before the first snapshot load. The
	// old snapshot is identity-matched but still may not undo edit invalidation.
	if err := p.setAccounts([]byte(`{"phones":["A"],"password":"synthetic-edited"}`)); err != nil {
		t.Fatal(err)
	}
	loadCreditSnap()
	creditMu.Lock()
	known, needed := creditCache.Known, creditNeedsRefresh
	creditMu.Unlock()
	if known || !needed {
		t.Fatal("cold load undid hot edit invalidation")
	}
	if !creditAccountFields(accountID("A")).Balance.Known {
		t.Fatal("proven historical field discarded")
	}
}

func TestR2StopCancelsAuthWaiterBeforeLockRelease(t *testing.T) {
	Stop()
	if err := Start(lifecycleConfig(t), 0); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	rt := runtimeFromContext(serviceContext())
	p := rt.pool
	if err := p.setAccounts([]byte(`{"phones":["A"],"password":"synthetic"}`)); err != nil {
		t.Fatal(err)
	}
	p.authMu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			p.authMu.Unlock()
		}
	}()
	entered := make(chan struct{})
	done := make(chan struct{})
	go func() {
		rt.handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(entered); handleChat(w, r) })).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/chat", strings.NewReader(`{}`)))
		close(done)
	}()
	<-entered
	stopped := make(chan struct{})
	go func() { Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		p.authMu.Unlock()
		unlocked = true
		<-stopped
		t.Fatal("Stop waited on unrelated auth lock")
	}
	<-done
	r2Healthy(t, p)
	p.authMu.Unlock()
	unlocked = true
	rows := usageRange(0)
	if len(rows) != 1 || rows[0].St != "error" {
		t.Fatalf("usage=%+v", rows)
	}
}
func TestR2UsageRealDirectoryRecovery(t *testing.T) {
	dataSetup(t, "A")
	if err := usageWrite(usageRec{Ts: time.Now().Unix(), St: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := usageFlush(); err != nil {
		t.Fatal(err)
	}
	backup := usageDir + ".saved"
	if err := os.Rename(usageDir, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(usageDir, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	restored := false
	defer func() {
		if !restored {
			os.Remove(usageDir)
			os.Rename(backup, usageDir)
		}
	}()
	msg, durable, accepted, _ := r2Overview(t)
	if msg == "" || durable || !accepted {
		t.Fatal("real ENOTDIR hidden")
	}
	if err := os.Remove(usageDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(backup, usageDir); err != nil {
		t.Fatal(err)
	}
	restored = true
	if msg, durable, _, count := r2Overview(t); msg != "" || !durable || count != 1 {
		t.Fatalf("real restoration failed: %s %t %d", msg, durable, count)
	}
}
