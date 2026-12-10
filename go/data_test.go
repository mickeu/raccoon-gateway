package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

type dataTransport func(*http.Request) (*http.Response, error)

func (f dataTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func dataResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
func dataSetup(t *testing.T, phones ...string) *Pool {
	t.Helper()
	Stop()
	dir := t.TempDir()
	initRuntimeData(dir)
	raw, _ := json.Marshal(map[string]any{"phones": phones, "password": "synthetic-only"})
	if err := pool.setAccounts(raw); err != nil {
		t.Fatal(err)
	}
	for _, ph := range phones {
		pool.tokens[ph] = &tokenRec{Access: "synthetic-token", Exp: time.Now().Add(time.Hour).Unix()}
	}
	t.Cleanup(func() { _ = closeRuntimeData() })
	return pool
}
func dataMock(t *testing.T, f dataTransport) {
	t.Helper()
	old := http.DefaultTransport
	http.DefaultTransport = f
	t.Cleanup(func() { http.DefaultTransport = old })
}

func TestDataAccountsValidationAtomicAndLegacy(t *testing.T) {
	p := dataSetup(t, "A", "B")
	before, _ := os.ReadFile(p.accountsPath())
	for _, raw := range []string{`null`, `{}`, `{"phones":17}`, `{"phones":null}`, `{"phones":[""]}`, `{"phones":["A","A"]}`} {
		w := httptest.NewRecorder()
		handlePanelAccounts(w, httptest.NewRequest("POST", "/panel/api/accounts", strings.NewReader(raw)))
		if w.Code != 400 {
			t.Fatalf("invalid accepted %s: %d", raw, w.Code)
		}
		now, _ := os.ReadFile(p.accountsPath())
		if string(now) != string(before) || p.count() != 2 {
			t.Fatal("invalid candidate changed live state")
		}
	}
	raw := []byte(`{"phones":[],"accounts":[{"phone":"A"}],"password":"synthetic-only"}`)
	if err := p.setAccounts(raw); err != nil {
		t.Fatal(err)
	}
	if p.count() != 0 || newPool(p.dir).count() != 0 {
		t.Fatal("deleted account resurrected")
	}
	b, _ := os.ReadFile(p.accountsPath())
	if strings.Contains(string(b), "accounts") {
		t.Fatal("legacy field not canonicalized")
	}
	if err := p.setAccountsVersion([]byte(`{"phones":["B"]}`), accountRevision(before)); err == nil {
		t.Fatal("stale revision accepted")
	}
	if err := p.setAccounts([]byte(`{"accounts":[{"phone":"C"}]}`)); err != nil || p.count() != 1 {
		t.Fatal("legacy import failed")
	}
	// Atomic rename failure must preserve the current pool.
	os.Remove(p.accountsPath())
	os.Mkdir(p.accountsPath(), 0700)
	if err := p.setAccounts([]byte(`{"phones":["D"]}`)); err == nil || p.phonesSnapshot()[0] != "C" {
		t.Fatal("failed disk commit changed memory")
	}
}

func TestDataCheckinSingleflightUnionAndIdentity(t *testing.T) {
	p := dataSetup(t, "A", "B")
	var calls atomic.Int32
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		// 单飞去重针对的是签到入口这次请求；领取还会多打一次 prepare。
		if strings.HasSuffix(r.URL.Path, "/setting_info") {
			calls.Add(1)
		}
		return dataResponse(200, `{"code":0,"data":{}}`), nil
	})
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := checkinAccount(context.Background(), p, "A"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("duplicate checkin calls %d", calls.Load())
	}
	if err := checkinAccount(context.Background(), p, "B"); err != nil {
		t.Fatal(err)
	}
	// 上游回 data:{} 表示今天没额度，记 settled 而不是 signed。
	if len(settledToday()) != 2 {
		t.Fatal("settled union lost")
	}
	if err := p.setAccounts([]byte(`{"phones":["A","C"]}`)); err != nil {
		t.Fatal(err)
	}
	if checkinStatus()["ok"] == true {
		t.Fatal("same-size replacement skipped")
	}
	w := httptest.NewRecorder()
	handleAccountsList(w, httptest.NewRequest("GET", "/list", nil))
	var result struct {
		Accounts []struct {
			Settled bool `json:"settled_today"`
		}
	}
	json.Unmarshal(w.Body.Bytes(), &result)
	if len(result.Accounts) != 2 || !result.Accounts[0].Settled || result.Accounts[1].Settled {
		t.Fatal("per-account settled state incorrect")
	}
	ckMu.Lock()
	ckLast.Date = bjNow().AddDate(0, 0, -1).Format("2006-01-02")
	ckMu.Unlock()
	if len(signedToday()) != 0 {
		t.Fatal("yesterday success treated as today")
	}
}

func TestDataCheckinRejectsBusinessErrorAndWriteFailure(t *testing.T) {
	p := dataSetup(t, "A")
	dataMock(t, func(r *http.Request) (*http.Response, error) { return dataResponse(200, `{"code":403,"data":{}}`), nil })
	if err := checkinAccount(context.Background(), p, "A"); err == nil || len(signedToday()) != 0 {
		t.Fatal("business refusal recorded success")
	}
	for _, raw := range []string{`null`, `{}`, `{"success":false,"data":{}}`, `broken`} {
		if validateCheckinResponse([]byte(raw)) == nil {
			t.Fatal("invalid setting_info accepted")
		}
	}
	os.Remove(ckPath())
	os.Mkdir(ckPath(), 0700)
	if err := saveCheckin(checkinRecord{Date: bjNow().Format("2006-01-02"), Signed: []string{accountID("A")}}); err == nil {
		t.Fatal("write failure ignored")
	}
	if signedToday()[accountID("A")] {
		t.Fatal("unpersisted success published")
	}
}

func TestDataUsageFlushIdentityAndClose(t *testing.T) {
	p := dataSetup(t, "A", "B")
	ts := time.Now().Unix()
	usageWrite(usageRec{Ts: ts, Acct: 0, Model: "legacy", P: 7, St: "ok"})
	usageWrite(usageRec{Ts: ts, Acct: -1, AcctID: accountID("A"), Model: "new", P: 11, Known: true, St: "ok"})
	if len(usageRange(0)) != 2 {
		t.Fatal("tail buffer invisible")
	}
	p.setAccounts([]byte(`{"phones":["B","A"]}`))
	w := httptest.NewRecorder()
	handleAccountsList(w, httptest.NewRequest("GET", "/list", nil))
	var out struct {
		Accounts []struct {
			Tokens int `json:"tokens"`
		}
		Totals struct {
			Unknown int `json:"unattributed_calls"`
		} `json:"totals"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.Accounts[0].Tokens != 0 || out.Accounts[1].Tokens != 11 || out.Totals.Unknown != 1 {
		t.Fatalf("identity mapped old indices: %s", w.Body.String())
	}
	dayAddReq()
	dayAddTokens(23)
	closeRuntimeData()
	var d dayFile
	b, _ := os.ReadFile(filepath.Join(p.dir, "stats_day.json"))
	json.Unmarshal(b, &d)
	if d.Tokens != 23 {
		t.Fatal("day tail not flushed")
	}
	old, _ := os.ReadFile(usageDayFile(bjNow().Format("2006-01-02")))
	usageWrite(usageRec{Ts: ts, Model: "after-close"})
	usageFlush()
	now, _ := os.ReadFile(usageDayFile(bjNow().Format("2006-01-02")))
	if string(old) != string(now) {
		t.Fatal("write after Close")
	}
	initDayStats(t.TempDir())
	rq, tk := daySnapshot()
	if rq != 0 || tk != 0 {
		t.Fatal("new directory inherited counters")
	}
	initUsageStore(t.TempDir())
	if len(usageRange(0)) != 0 {
		t.Fatal("new directory inherited cache")
	}
}

func TestDataSSEFinalUsageTruncationAndZero(t *testing.T) {
	dataSetup(t, "A")
	cases := []struct {
		body  string
		code  int
		known bool
		p     int64
	}{
		{"data: {\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":5}}\n\ndata: {\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":8}}\n\ndata: [DONE]\n\n", 200, true, 12},
		{"data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n", 502, false, 0},
		{"data: {\"usage\":{\"prompt_tokens\":0,\"completion_tokens\":0}}\n\ndata: [DONE]\n\n", 200, true, 0},
	}
	for _, c := range cases {
		u := &usageAcc{}
		code, _ := relayStream(httptest.NewRecorder(), httptest.NewRequest("POST", "/chat", nil), dataResponse(200, c.body), u)
		if code != c.code || u.seen != c.known || u.p != c.p {
			t.Fatalf("relay got code=%d usage=%+v", code, u)
		}
	}
	if _, err := readSSELine(bufio.NewReader(strings.NewReader(strings.Repeat("x", 128))), 32); err == nil {
		t.Fatal("unbounded SSE accepted")
	}
	if _, err := rewriteModel([]byte("null"), "model"); err == nil {
		t.Fatal("null request accepted")
	}
	_, tk := daySnapshot()
	if tk != 0 {
		t.Fatal("relay added cumulative usage multiple times")
	}
}

func TestDataChatRealHandlerFinalAccountingAnd400(t *testing.T) {
	dataSetup(t, "A")
	var code atomic.Int32
	code.Store(200)
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		if code.Load() == 400 {
			return dataResponse(400, `{"error":"synthetic"}`), nil
		}
		return dataResponse(200, "data: {\"usage\":{\"prompt_tokens\":4,\"completion_tokens\":6}}\n\ndata: {\"usage\":{\"prompt_tokens\":8,\"completion_tokens\":12}}\n\ndata: [DONE]\n\n"), nil
	})
	w := httptest.NewRecorder()
	handleChat(w, httptest.NewRequest("POST", "/chat", strings.NewReader(`{"stream":true}`)))
	_, tk := daySnapshot()
	rs := usageRange(0)
	if tk != 20 || len(rs) != 1 || rs[0].P+rs[0].C != 20 || !rs[0].Known {
		t.Fatal("final usage inconsistent")
	}
	code.Store(400)
	w = httptest.NewRecorder()
	handleChat(w, httptest.NewRequest("POST", "/chat", strings.NewReader(`{}`)))
	if w.Code != 400 || len(usageRange(0)) != 2 {
		t.Fatal("direct 400 missing usage record")
	}
}

func TestDataSideEffectsRequirePOSTAndShortErrors(t *testing.T) {
	dataSetup(t, "A")
	var called atomic.Int32
	dataMock(t, func(r *http.Request) (*http.Response, error) { called.Add(1); return nil, errors.New("short") })
	for _, fn := range []http.HandlerFunc{handleAccountProbe, handleAccountCheckin, handlePanelCheckin} {
		w := httptest.NewRecorder()
		fn(w, httptest.NewRequest("GET", "/panel/api/account/0/probe", nil))
		if w.Code != 405 {
			t.Fatal("GET action accepted")
		}
	}
	if called.Load() != 0 {
		t.Fatal("GET hit upstream")
	}
	w := httptest.NewRecorder()
	handleAccountBills(w, httptest.NewRequest("GET", "/panel/api/account/"+accountID("A")+"/bills", nil))
	if !strings.Contains(w.Body.String(), "error") {
		t.Fatal("short error not returned")
	}
}

func TestDataCreditErrorRetentionDateAndMalformed(t *testing.T) {
	p := dataSetup(t, "A")
	today := bjNow().Format("2006-01-02")
	var fail atomic.Bool
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/balance") {
			return dataResponse(200, `{"data":{"points":100}}`), nil
		}
		if r.URL.Query().Get("type") == "income" {
			return dataResponse(200, fmt.Sprintf(`{"data":{"list":[{"points":30,"created_at":"%s"}]}}`, today)), nil
		}
		if fail.Load() {
			return dataResponse(503, `{}`), nil
		}
		return dataResponse(200, fmt.Sprintf(`{"data":{"list":[{"bill_id":"synthetic-1","points":-4,"created_at":"%s"}]}}`, today)), nil
	})
	c := p.creditToday(context.Background(), true, false)
	if !c.Known || c.UsedToday != 4 || c.Points != 100 {
		t.Fatalf("first credit %+v", c)
	}
	fail.Store(true)
	c = p.creditToday(context.Background(), true, false)
	if c.UsedToday != 4 || c.Points != 100 || !c.Stale || len(c.Errors) == 0 || c.AccountsOK != 0 {
		t.Fatalf("failure replaced known values %+v", c)
	}
	creditMu.Lock()
	creditCache.Date = bjNow().AddDate(0, 0, -1).Format("2006-01-02")
	creditMu.Unlock()
	c = p.creditCached(context.Background())
	if !c.Stale || c.Known {
		t.Fatal("yesterday data marked today")
	}
	// null ledger must return an error, never panic or erase it.
	fail.Store(false)
	os.WriteFile(filepath.Join(p.dir, "credit_spend.json"), []byte("null"), 0600)
	if _, err := p.spentTrack(context.Background(), "A", "synthetic", today); err == nil {
		t.Fatal("null ledger accepted")
	}
}

func TestDataCreditMalformedAndBatchSingleflight(t *testing.T) {
	p := dataSetup(t, "A")
	var requests atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		if strings.HasSuffix(r.URL.Path, "/balance") {
			close(entered)
			<-release
			return dataResponse(200, `{"data":{"points":50}}`), nil
		}
		return dataResponse(200, `{"data":{"list":[]}}`), nil
	})
	first := make(chan dayCredit, 1)
	second := make(chan dayCredit, 1)
	go func() { first <- p.creditToday(context.Background(), true, false) }()
	<-entered
	go func() { second <- p.creditToday(context.Background(), true, false) }()
	// Ensure the second goroutine enters its wait before completing the owner.
	deadline := time.NewTimer(20 * time.Millisecond)
	<-deadline.C
	close(release)
	a, b := <-first, <-second
	if requests.Load() != 3 || a.Points != 50 || b.Points != 50 {
		t.Fatalf("batch not shared: %d", requests.Load())
	}
	http.DefaultTransport = dataTransport(func(r *http.Request) (*http.Response, error) { return dataResponse(200, `not json`), nil })
	if _, err := creditItems(context.Background(), "synthetic", "expense"); err == nil {
		t.Fatal("malformed JSON became successful empty bills")
	}
}

func TestDataMaintenanceFlushAndJoin(t *testing.T) {
	dataSetup(t, "A")
	dayAddReq()
	dayAddTokens(77)
	usageWrite(usageRec{Ts: time.Now().Unix(), AcctID: accountID("A"), Model: "test", St: "ok"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { dataMaintenance(ctx); close(done) }()
	timer := time.NewTimer(3200 * time.Millisecond)
	<-timer.C
	var f dayFile
	b, _ := os.ReadFile(dayPath)
	json.Unmarshal(b, &f)
	if f.Tokens != 77 {
		t.Fatal("periodic day flush absent")
	}
	b, _ = os.ReadFile(usageDayFile(bjNow().Format("2006-01-02")))
	if !strings.Contains(string(b), "test") {
		t.Fatal("periodic usage flush absent")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("maintenance did not join")
	}
}

func TestDataCreditRejectsChangedPoolBatch(t *testing.T) {
	p := dataSetup(t, "A")
	entered, release := make(chan struct{}), make(chan struct{})
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/balance") {
			close(entered)
			<-release
			return dataResponse(200, `{"data":{"points":90}}`), nil
		}
		return dataResponse(200, `{"data":{"list":[]}}`), nil
	})
	done := make(chan dayCredit, 1)
	go func() { done <- p.creditToday(context.Background(), true, false) }()
	<-entered
	if err := p.setAccounts([]byte(`{"phones":["B"]}`)); err != nil {
		t.Fatal(err)
	}
	close(release)
	c := <-done
	if c.Known || !c.Stale || len(c.Errors) == 0 {
		t.Fatal("old configuration batch published")
	}
	creditMu.Lock()
	defer creditMu.Unlock()
	if len(creditLast) != 0 || !creditAt.IsZero() {
		t.Fatal("rejected batch changed cache")
	}
}

func TestDataAccountsHTTPRevisionContract(t *testing.T) {
	dataSetup(t, "A")
	get := httptest.NewRecorder()
	handlePanelAccounts(get, httptest.NewRequest("GET", "/accounts", nil))
	tag := get.Header().Get("ETag")
	if tag == "" {
		t.Fatal("missing ETag")
	}
	req := httptest.NewRequest("POST", "/accounts", strings.NewReader(`{"phones":["B"]}`))
	req.Header.Set("If-Match", tag)
	first := httptest.NewRecorder()
	handlePanelAccounts(first, req)
	if first.Code != 200 {
		t.Fatal("matching revision rejected")
	}
	req = httptest.NewRequest("POST", "/accounts", strings.NewReader(`{"phones":["C"]}`))
	req.Header.Set("If-Match", tag)
	stale := httptest.NewRecorder()
	handlePanelAccounts(stale, req)
	if stale.Code != 409 || pool.phonesSnapshot()[0] != "B" {
		t.Fatal("stale editor overwrote account file")
	}
	legacy := httptest.NewRecorder()
	handlePanelAccounts(legacy, httptest.NewRequest("POST", "/accounts", strings.NewReader(`{"phones":["D"]}`)))
	if legacy.Code != 200 {
		t.Fatal("legacy headerless client incompatible")
	}
}

func TestDataCheckinConcurrentFailureShared(t *testing.T) {
	p := dataSetup(t, "A")
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		close(entered)
		<-release
		return dataResponse(503, `{}`), nil
	})
	done := make(chan error, 2)
	go func() { done <- checkinAccount(context.Background(), p, "A") }()
	<-entered
	go func() { done <- checkinAccount(context.Background(), p, "A") }()
	timer := time.NewTimer(20 * time.Millisecond)
	<-timer.C
	close(release)
	if <-done == nil || <-done == nil || calls.Load() != 1 {
		t.Fatal("concurrent failure was not shared")
	}
}
