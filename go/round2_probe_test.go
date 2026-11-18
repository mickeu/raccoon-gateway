package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRound2CanceledAuthenticationMustNotCoolAccount(t *testing.T) {
	p := dataSetup(t, "A")
	p.mu.Lock()
	delete(p.tokens, "A")
	p.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dataMock(t, func(r *http.Request) (*http.Response, error) { cancel(); return nil, context.Canceled })
	handleChat(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"synthetic"}`)).WithContext(ctx))
	p.mu.Lock()
	s := *p.stateOf("A")
	p.mu.Unlock()
	rows := usageRange(0)
	if len(rows) != 1 || rows[0].St != "error" {
		t.Fatalf("request must still be accounted: %+v", rows)
	}
	reopened := newPool(p.dir)
	reopened.mu.Lock()
	restored := *reopened.stateOf("A")
	reopened.mu.Unlock()
	if s.Fails != 0 || s.CoolUntil > time.Now().Unix() || restored.Fails != 0 {
		t.Fatalf("client cancellation punished healthy account: fails=%d cooling=%t restored_fails=%d", s.Fails, s.CoolUntil > time.Now().Unix(), restored.Fails)
	}
}

func TestRound2ReadFailureMustRemainVisibleInOverview(t *testing.T) {
	dataSetup(t, "A")
	// A path that opens successfully but returns a read error, no permissions/root assumptions.
	path := usageDayFile(bjNow().Format("2006-01-02"))
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	handleUsageOverview(w, httptest.NewRequest("GET", "/panel/api/usage/overview?range=today", nil))
	var got struct {
		Persistence struct {
			Error   string `json:"error"`
			Durable bool   `json:"durable"`
		}
		Totals struct {
			Requests int64 `json:"requests"`
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Persistence.Error == "" || got.Persistence.Durable {
		t.Fatalf("read failure hidden: requests=%d durable=%t error_empty=%t", got.Totals.Requests, got.Persistence.Durable, got.Persistence.Error == "")
	}
}

func TestRound2MissingUsageDirectoryMustNotReportDurableEmptyHistory(t *testing.T) {
	dataSetup(t, "A")
	if err := usageWrite(usageRec{Ts: time.Now().Unix(), Model: "synthetic", St: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := usageFlush(); err != nil {
		t.Fatal(err)
	}
	old := usageDir + ".saved"
	if err := os.Rename(usageDir, old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(usageDir, []byte("synthetic path collision"), 0600); err != nil {
		t.Fatal(err)
	}
	defer func() { os.Remove(usageDir); os.Rename(old, usageDir) }()
	w := httptest.NewRecorder()
	handleUsageOverview(w, httptest.NewRequest("GET", "/panel/api/usage/overview?range=all", nil))
	var got struct {
		Persistence struct {
			Error   string `json:"error"`
			Durable bool   `json:"durable"`
		}
		Totals struct {
			Requests int64 `json:"requests"`
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Persistence.Error == "" || got.Persistence.Durable {
		t.Fatalf("directory read failed but API declares healthy empty history: requests=%d durable=%t error_empty=%t", got.Totals.Requests, got.Persistence.Durable, got.Persistence.Error == "")
	}
}

func TestRound2ChangedPoolColdSnapshotMustRequestRefresh(t *testing.T) {
	p := dataSetup(t, "A")
	today := bjNow().Format("2006-01-02")
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/balance") {
			return dataResponse(200, `{"data":{"points":100}}`), nil
		}
		return dataResponse(200, `{"data":{"list":[]}}`), nil
	})
	c := p.creditToday(context.Background(), true, false)
	if !c.Known {
		t.Fatalf("fixture not known: %+v", c)
	}
	if err := p.setAccounts([]byte(`{"phones":["A","B"],"password":"synthetic"}`)); err != nil {
		t.Fatal(err)
	}
	dir := p.dir
	closeRuntimeData()
	initRuntimeData(dir)
	// Production runtime owner without service listener; only mocked HTTP may run.
	rt := newServiceRuntime(888)
	rt.pool = pool
	rt.dir = dir
	rt.transport.RegisterProtocol("https", dataTransport(func(r *http.Request) (*http.Response, error) { return dataResponse(503, `{}`), nil }))
	t.Cleanup(func() { rt.seal(); rt.tasks.Wait(); rt.transport.CloseIdleConnections() })
	loadCreditSnap()
	cr := pool.creditCached(rt.ctx)
	// A mismatched set is already known stale, despite a recent saved timestamp.
	if !cr.Stale || cr.Known || cr.Date != today {
		t.Fatalf("fixture not invalidated: %+v", cr)
	}
	rt.mu.Lock()
	rt.mu.Unlock()
	// creditCached starts task synchronously before returning, observable via CAS flag.
	if creditRefreshing == 0 {
		t.Fatal("account-set mismatch remained stale without scheduling refresh until 3-minute TTL")
	}
	_ = fmt.Sprint(filepath.Base(dir))
}

func TestRound2ConcurrentCanceledLoginWaitersMustNotDisableAccount(t *testing.T) {
	p := dataSetup(t, "A")
	p.mu.Lock()
	delete(p.tokens, "A")
	p.mu.Unlock()
	entered := make(chan struct{})
	release := make(chan struct{})
	dataMock(t, func(r *http.Request) (*http.Response, error) { close(entered); <-release; return nil, context.Canceled })
	const n = 4
	cancels := make([]context.CancelFunc, n)
	done := make(chan struct{}, n)
	for i := 0; i < n; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		cancels[i] = cancel
		go func() {
			handleChat(httptest.NewRecorder(), httptest.NewRequest("POST", "/chat", strings.NewReader(`{}`)).WithContext(ctx))
			done <- struct{}{}
		}()
		if i == 0 {
			<-entered
		}
	}
	// Yield while the first login remains gated, allowing the other handlers to wait on authMu.
	time.Sleep(10 * time.Millisecond)
	for _, cancel := range cancels {
		cancel()
	}
	close(release)
	for i := 0; i < n; i++ {
		<-done
	}
	p.mu.Lock()
	s := *p.stateOf("A")
	p.mu.Unlock()
	if s.Fails != 0 {
		t.Fatalf("canceled login leader/waiters poisoned shared state: fails=%d fail=%d cooling=%t", s.Fails, s.Fail, s.CoolUntil > time.Now().Unix())
	}
}

func TestRound2CreditMismatchRealOverviewAndRefresh(t *testing.T) {
	p := dataSetup(t, "A")
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/balance") {
			return dataResponse(200, `{"data":{"points":100}}`), nil
		}
		return dataResponse(200, `{"data":{"list":[]}}`), nil
	})
	if !p.creditToday(context.Background(), true, false).Known {
		t.Fatal("snapshot setup")
	}
	if err := p.setAccounts([]byte(`{"phones":["A","B"],"password":"synthetic"}`)); err != nil {
		t.Fatal(err)
	}
	dir := p.dir
	closeRuntimeData()
	initRuntimeData(dir)
	rt := newServiceRuntime(889)
	rt.pool = pool
	rt.dir = dir
	upstreamCalls := 0
	rt.transport.RegisterProtocol("https", dataTransport(func(r *http.Request) (*http.Response, error) { upstreamCalls++; return dataResponse(503, `{}`), nil }))
	defer func() { rt.seal(); rt.tasks.Wait(); rt.transport.CloseIdleConnections() }()
	w := httptest.NewRecorder()
	handleV2Overview(w, httptest.NewRequest("GET", "/panel/api/v2/overview", nil).WithContext(rt.ctx))
	var got struct {
		Flow struct {
			Known  bool     `json:"known"`
			Errors []string `json:"errors"`
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Flow.Known || len(got.Flow.Errors) == 0 {
		t.Fatal("mismatch not surfaced")
	}
	// Real non-force credit API has the same TTL shortcut and returns no fields.
	legacy := pool.creditToday(rt.ctx, false, false)
	if creditRefreshing == 0 && upstreamCalls == 0 && legacy.Fields.Balance.Known == false {
		t.Fatal("both overview and non-force credit API serve invalidated account-set cache without refresh; no upstream call admitted")
	}
}

func TestRound2SSEOutOfRangeChoiceMustNotReplaceMissingChoice(t *testing.T) {
	dataSetup(t, "A")
	body := "data: {\"choices\":[{\"index\":0,\"finish_reason\":\"stop\"},{\"index\":2,\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":9}}\n\n"
	dataMock(t, func(r *http.Request) (*http.Response, error) { return dataResponse(200, body), nil })
	w := httptest.NewRecorder()
	handleChat(w, httptest.NewRequest("POST", "/chat", strings.NewReader(`{"n":2,"stream":true}`)))
	rows := usageRange(0)
	_, tokens := daySnapshot()
	if len(rows) != 1 {
		t.Fatalf("rows=%d", len(rows))
	}
	if rows[0].St == "ok" || rows[0].Final || rows[0].Known || tokens != 0 {
		t.Fatalf("unseen choice 1 replaced by invalid choice 2: status=%s known=%t final=%t daily_tokens=%d", rows[0].St, rows[0].Known, rows[0].Final, tokens)
	}
}
