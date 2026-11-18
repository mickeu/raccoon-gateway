package main

import (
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
	"syscall"
	"testing"
	"time"
)

type faultAtomicFile struct {
	atomicFile
	mode string
}

func (f *faultAtomicFile) Write(b []byte) (int, error) {
	switch f.mode {
	case "write":
		return 0, syscall.ENOSPC
	case "short":
		n, e := f.atomicFile.Write(b[:len(b)/2])
		return n, e
	case "partial":
		n, _ := f.atomicFile.Write(b[:len(b)/2])
		return n, syscall.ENOSPC
	}
	return f.atomicFile.Write(b)
}
func (f *faultAtomicFile) Sync() error {
	if f.mode == "sync" {
		return syscall.EIO
	}
	return f.atomicFile.Sync()
}
func (f *faultAtomicFile) Close() error {
	e := f.atomicFile.Close()
	if f.mode == "close" {
		return syscall.EIO
	}
	return e
}
func injectAtomic(t *testing.T, mode string) func() {
	t.Helper()
	create, rename := atomicCreate, atomicRename
	atomicCreate = func(dir, pattern string) (atomicFile, error) {
		f, e := create(dir, pattern)
		if e != nil {
			return nil, e
		}
		return &faultAtomicFile{f, mode}, nil
	}
	if mode == "rename" {
		atomicRename = func(string, string) error { return syscall.ENOSPC }
	}
	restore := func() { atomicCreate, atomicRename = create, rename }
	t.Cleanup(restore)
	return restore
}
func TestDataFollowupUsageFaultRecovery(t *testing.T) {
	for _, mode := range []string{"write", "short", "partial", "sync", "close", "rename"} {
		t.Run(mode, func(t *testing.T) {
			p := dataSetup(t, "A")
			before, _ := os.ReadFile(p.accountsPath())
			ts := time.Now().Unix()
			if err := usageWrite(usageRec{Ts: ts, Model: "base", St: "ok"}); err != nil {
				t.Fatal(err)
			}
			if err := usageFlush(); err != nil {
				t.Fatal(err)
			}
			path := usageDayFile(bjNow().Format("2006-01-02"))
			base, _ := os.ReadFile(path)
			restore := injectAtomic(t, mode)
			usageWrite(usageRec{Ts: ts, Model: "tail", St: "ok"})
			if usageFlush() == nil {
				t.Fatal("fault hidden")
			}
			disk, _ := os.ReadFile(path)
			if string(disk) != string(base) {
				t.Fatal("failed commit changed day file")
			}
			if got := usageRange(0); len(got) != 2 {
				t.Fatalf("pending invisible or duplicate: %d", len(got))
			}
			if err := p.setAccounts([]byte(`{"phones":["B"]}`)); err == nil {
				t.Fatal("accounts commit fault ignored")
			}
			after, _ := os.ReadFile(p.accountsPath())
			if string(after) != string(before) || p.phonesSnapshot()[0] != "A" {
				t.Fatal("accounts changed on failed write")
			}
			dayAddTokens(17)
			if closeRuntimeData() == nil {
				t.Fatal("close falsely reported durable")
			}
			if usageWrite(usageRec{Ts: ts, Model: "late"}) == nil {
				t.Fatal("accepted after seal")
			}
			if usagePersistenceStatus()["pending"].(int) != 1 {
				t.Fatal("close discarded tail")
			}
			restore()
			if err := closeRuntimeData(); err != nil {
				t.Fatal(err)
			}
			got := usageRange(0)
			if len(got) != 2 || got[1].Model != "tail" {
				t.Fatalf("recovery lost/duplicated records: %+v", got)
			}
			usageFlush()
			if len(usageRange(0)) != 2 {
				t.Fatal("retry duplicate")
			}
			var d dayFile
			b, _ := os.ReadFile(dayPath)
			json.Unmarshal(b, &d)
			if d.Tokens != 17 {
				t.Fatal("day recovery lost")
			}
		})
	}
}
func TestDataFollowupUsageRecoveryAcrossDirectory(t *testing.T) {
	dataSetup(t, "A")
	oldDir := usageDir
	restore := injectAtomic(t, "write")
	usageWrite(usageRec{Ts: time.Now().Unix(), Model: "old", St: "ok"})
	usageClose()
	initRuntimeData(t.TempDir())
	if len(usageRange(0)) != 0 {
		t.Fatal("old pending crossed directory")
	}
	restore()
	if err := usageFlush(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(oldDir, bjNow().Format("2006-01-02")+".jsonl"))
	if err != nil || !strings.Contains(string(b), "old") {
		t.Fatal("old tail dropped at restart")
	}
}
func TestDataFollowupUsageQueueBound(t *testing.T) {
	dataSetup(t, "A")
	restore := injectAtomic(t, "write")
	// Fill the byte bound using a handful of large records, avoiding thousands of I/O attempts.
	accepted := 0
	for i := 0; i < 20; i++ {
		err := usageWrite(usageRec{Ts: time.Now().Unix(), Model: strings.Repeat("x", 600000), St: "ok"})
		if err != nil {
			break
		}
		accepted++
	}
	st := usagePersistenceStatus()
	if accepted == 20 || st["pending_bytes"].(int) > usageQueueBytes || st["rejected"].(uint64) == 0 {
		t.Fatal("queue unbounded or overflow invisible")
	}
	restore()
	if err := usageClose(); err != nil {
		t.Fatal(err)
	}
	if len(usageRange(0)) != accepted {
		t.Fatal("accepted records lost")
	}
}
func TestDataFollowupCreditPerFieldAndRestart(t *testing.T) {
	p := dataSetup(t, "A")
	today := bjNow().Format("2006-01-02")
	phase := 0
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/balance") {
			if phase == 1 {
				return dataResponse(503, `{}`), nil
			}
			return dataResponse(200, `{"data":{"points":100}}`), nil
		}
		if r.URL.Query().Get("type") == "income" {
			return dataResponse(200, fmt.Sprintf(`{"data":{"list":[{"points":%d,"created_at":"%s"}]}}`, 30+phase, today)), nil
		}
		if phase == 0 {
			return dataResponse(503, `{}`), nil
		}
		return dataResponse(200, fmt.Sprintf(`{"data":{"list":[{"bill_id":"b","points":-7,"created_at":"%s"}]}}`, today)), nil
	})
	c := p.creditToday(context.Background(), true, false)
	if c.Known || !c.Fields.Balance.Known || !c.Fields.Income.Known || c.Fields.Expense.Known || c.Points != 100 || c.CheckinToday != 30 {
		t.Fatalf("first partial lost %+v", c)
	}
	old := creditAccountFields(accountID("A")).Balance
	phase = 1
	c = p.creditToday(context.Background(), true, false)
	f := creditAccountFields(accountID("A"))
	if !c.Known || c.Points != 100 || c.CheckinToday != 31 || c.UsedToday != 7 || f.Balance.Updated != old.Updated || f.Balance.Error == "" {
		t.Fatalf("independent merge failed %+v", c)
	}
	dir := p.dir
	closeRuntimeData()
	initRuntimeData(dir)
	loadCreditSnap()
	f = creditAccountFields(accountID("A"))
	if !f.Balance.Known || f.Balance.Value != 100 || !f.Expense.Known || f.Expense.Value != 7 {
		t.Fatal("snapshot field restart lost")
	}
	creditMu.Lock()
	a := creditLast[accountID("A")]
	a.Fields.Balance.Date = bjNow().AddDate(0, 0, -1).Format("2006-01-02")
	creditLast[accountID("A")] = a
	creditMu.Unlock()
	pool.tokens["A"] = &tokenRec{Access: "synthetic-token", Exp: time.Now().Add(time.Hour).Unix()}
	c = pool.creditToday(context.Background(), true, false)
	if c.Fields.Balance.Known || c.Points != 0 || !c.Fields.Income.Known {
		t.Fatal("yesterday value reused")
	}
}
func TestDataFollowupCreditLegacyAndStrictTypes(t *testing.T) {
	p := dataSetup(t, "A")
	today := bjNow().Format("2006-01-02")
	legacy := fmt.Sprintf(`{"at":%d,"cache":{"points":90,"checkin_today":12,"used_today":4},"per":{"masked***":{"Earned":12,"Spent":4}}}`, time.Now().Unix())
	s, err := decodeCreditSnap([]byte(legacy))
	if err != nil || s.Cache.Legacy == nil || s.Cache.Legacy.Points != 90 || len(s.Last) != 0 || s.Cache.Known {
		t.Fatalf("legacy aggregate fabricated accounts: %+v %v", s, err)
	}
	last := fmt.Sprintf(`{"at":%d,"cache":{"date":"%s","points":90,"checkin_today":12,"used_today":4},"last":{"%s":{"date":"%s","Balance":90,"Earned":12,"Spent":4}}}`, time.Now().Unix(), today, accountID("A"), today)
	s, err = decodeCreditSnap([]byte(last))
	if err != nil || !s.Last[accountID("A")].Fields.Balance.Known {
		t.Fatal("provable legacy last not migrated")
	}
	for _, body := range []string{`{"data":{"points":"19"}}`, `{"data":{"points":null}}`, `{"data":{"points":true}}`} {
		dataMock(t, func(*http.Request) (*http.Response, error) { return dataResponse(200, body), nil })
		if _, err := fetchBalance(context.Background(), "synthetic"); err == nil {
			t.Fatal("bad balance accepted", body)
		}
	}
	for _, item := range []string{`{"points":"12","created_at":"2026-11-14"}`, `{"points":null,"created_at":"2026-11-14"}`, `{"points":1,"created_at":"2026-02-30"}`, `{"points":1,"created_at":"2026-11-14junk"}`, `null`} {
		http.DefaultTransport = dataTransport(func(*http.Request) (*http.Response, error) {
			return dataResponse(200, `{"data":{"list":[`+item+`]}}`), nil
		})
		if _, err := p.billSum(context.Background(), "synthetic", "income", today); err == nil {
			t.Fatal("bad bill accepted", item)
		}
	}
	d, err := billDate(map[string]any{"created_at": "2026-11-13T17:00:00Z"})
	if err != nil || d != "2026-11-14" {
		t.Fatal("UTC not converted to Beijing")
	}
}

func TestDataFollowupSSEEventsChoicesAndPartial(t *testing.T) {
	dataSetup(t, "A")
	cases := []struct {
		name, body     string
		expected, code int
		seen, final    bool
	}{
		{"CRLF multiline comments", ": keep alive\r\nevent: message\r\ndata: {\r\ndata: \"usage\":{\"prompt_tokens\":2,\"completion_tokens\":3}}\r\n\r\ndata: [DONE]\r\n\r\n", 1, 200, true, true},
		{"first choice only", "data: {\"choices\":[{\"index\":0,\"finish_reason\":\"stop\"},{\"index\":1,\"finish_reason\":null}]}\n\n", 2, 502, false, false},
		{"both choices", "data: {\"choices\":[{\"index\":0,\"finish_reason\":\"stop\"},{\"index\":1,\"finish_reason\":null}]}\n\ndata: {\"choices\":[{\"index\":1,\"finish_reason\":\"length\"}],\"usage\":{\"prompt_tokens\":0,\"completion_tokens\":0}}\n\n", 2, 200, true, true},
		{"expected unseen choice", "data: {\"choices\":[{\"index\":0,\"finish_reason\":\"stop\"}]}\n\n", 2, 502, false, false},
		{"done compatibility", "data: [DONE]\n\n", 2, 200, false, false},
		{"partial usage", "data: {\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":9}}\n\n", 1, 502, true, false},
		{"no dispatch at EOF", "data: [DONE]\n", 1, 502, false, false},
		{"invalid multi data", "data: {\"usage\":{}}\ndata: {\"usage\":{}}\n\n", 1, 502, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := &usageAcc{expected: tc.expected}
			w := httptest.NewRecorder()
			code, _ := relayStream(w, httptest.NewRequest("POST", "/chat", nil), dataResponse(200, tc.body), u)
			if code != tc.code || u.seen != tc.seen || u.final != tc.final {
				t.Fatalf("got %d %+v", code, u)
			}
			if w.Body.String() != tc.body {
				t.Fatal("wire data modified")
			}
		})
	}
	dataMock(t, func(*http.Request) (*http.Response, error) { return dataResponse(200, cases[5].body), nil })
	handleChat(httptest.NewRecorder(), httptest.NewRequest("POST", "/chat", strings.NewReader(`{"stream":true}`)))
	rows := usageRange(0)
	_, tk := daySnapshot()
	if len(rows) != 1 || rows[0].Known || rows[0].Final || !rows[0].Partial || rows[0].PartialP != 7 || rows[0].P != 0 || rows[0].St != "error" || tk != 0 {
		t.Fatalf("partial counted as final: %+v %d", rows, tk)
	}
}
func TestDataFollowupChatCancellationStages(t *testing.T) {
	for _, stage := range []string{"before-pick", "auth", "connection", "before-retry"} {
		t.Run(stage, func(t *testing.T) {
			p := dataSetup(t, "A")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var calls atomic.Int32
			if stage == "before-pick" {
				cancel()
			}
			if stage == "auth" {
				p.tokens = map[string]*tokenRec{}
			}
			dataMock(t, func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				cancel()
				if stage == "before-retry" {
					return dataResponse(503, `{}`), nil
				}
				return nil, context.Canceled
			})
			r := httptest.NewRequest("POST", "/chat", strings.NewReader(`{"stream":true}`)).WithContext(ctx)
			handleChat(httptest.NewRecorder(), r)
			got := usageRange(0)
			if len(got) != 1 || got[0].St != "error" || got[0].Known {
				t.Fatalf("canceled request missing failure: %+v", got)
			}
			expected := int32(1)
			if stage == "before-pick" {
				expected = 0
			}
			if calls.Load() != expected {
				t.Fatal("cancel retried", calls.Load())
			}
		})
	}
}

// This writer fails if a write deadline was armed during the upstream body read.
// It models a slow body consuming the budget without a 35s wall-clock test.
type deadlineWriter struct {
	*httptest.ResponseRecorder
	deadline time.Time
	poisoned bool
	calls    int
}

func (w *deadlineWriter) SetWriteDeadline(d time.Time) error { w.deadline = d; w.calls++; return nil }
func (w *deadlineWriter) Write(b []byte) (int, error) {
	if w.poisoned || w.deadline.IsZero() || !w.deadline.After(time.Now()) {
		return 0, os.ErrDeadlineExceeded
	}
	return w.ResponseRecorder.Write(b)
}
func (w *deadlineWriter) FlushError() error {
	if w.poisoned {
		return os.ErrDeadlineExceeded
	}
	w.ResponseRecorder.Flush()
	return nil
}

type deadlineBody struct {
	reader io.Reader
	w      *deadlineWriter
	once   sync.Once
}

func (b *deadlineBody) Read(p []byte) (int, error) {
	b.once.Do(func() {
		if !b.w.deadline.IsZero() {
			b.w.poisoned = true
		}
	})
	return b.reader.Read(p)
}
func (b *deadlineBody) Close() error { return nil }
func TestDataFollowupRelayWriteDeadlineBudget(t *testing.T) {
	for _, stream := range []bool{false, true} {
		w := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
		text := `{"usage":{"prompt_tokens":1,"completion_tokens":2}}`
		if stream {
			text = "data: " + text + "\n\ndata: [DONE]\n\n"
		}
		resp := dataResponse(200, "")
		resp.Body = &deadlineBody{reader: strings.NewReader(text), w: w}
		var code int
		u := &usageAcc{}
		req := httptest.NewRequest("POST", "/chat", nil)
		if stream {
			code, _ = relayStream(w, req, resp, u)
		} else {
			code, _ = relayBuffered(w, req, resp, u)
		}
		if code != 200 || w.poisoned || w.calls < 2 || !u.final {
			t.Fatalf("deadline consumed during upstream read: %d %+v", code, w)
		}
	}
}
func TestDataFollowupCreditOldContextCannotRefresh(t *testing.T) {
	p := dataSetup(t, "A")
	old := newServiceRuntime(1)
	old.pool = p
	old.dir = p.dir
	old.cancel()
	initRuntimeData(t.TempDir())
	current := pool
	before := creditRefreshing
	p.creditCached(old.ctx)
	p.kickCreditRefresh(old.ctx)
	current.creditCached(context.Background()) // no runtime cannot borrow a live generation
	if creditRefreshing != before {
		t.Fatal("refresh slot leaked or old context admitted")
	}
	if !creditAt.IsZero() || len(creditLast) != 0 {
		t.Fatal("old pool published into new runtime")
	}
}
func TestDataFollowupCreditCommitFailurePreservesSnapshot(t *testing.T) {
	p := dataSetup(t, "A")
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/balance") {
			return dataResponse(200, `{"data":{"points":8}}`), nil
		}
		return dataResponse(200, `{"data":{"list":[]}}`), nil
	})
	p.creditToday(context.Background(), true, false)
	path := creditSnapPath()
	old, _ := os.ReadFile(path)
	restore := injectAtomic(t, "rename")
	c := p.creditToday(context.Background(), true, false)
	if !c.Stale || len(c.Errors) == 0 || !c.Fields.Balance.Known || c.Fields.Balance.Value != 8 {
		t.Fatal("commit failure hid successful observation or error")
	}
	now, _ := os.ReadFile(path)
	if string(now) != string(old) {
		t.Fatal("failed snapshot partially replaced")
	}
	restore()
}

func TestDataFollowupCreditCanceledBatchNoFiles(t *testing.T) {
	p := dataSetup(t, "A")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/balance") {
			return dataResponse(200, `{"data":{"points":9}}`), nil
		}
		if r.URL.Query().Get("type") == "expense" {
			cancel()
		}
		return dataResponse(200, `{"data":{"list":[]}}`), nil
	})
	c := p.creditToday(ctx, true, false)
	if c.Known || !c.Stale || len(creditLast) != 0 {
		t.Fatal("canceled batch published")
	}
	for _, name := range []string{"credit_snapshot.json", "credit_spend.json"} {
		if _, err := os.Stat(filepath.Join(p.dir, name)); !os.IsNotExist(err) {
			t.Fatal("canceled batch wrote", name)
		}
	}
}
func TestDataFollowupCreditSnapshotStrictAndPoolChange(t *testing.T) {
	p := dataSetup(t, "A")
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/balance") {
			return dataResponse(200, `{"data":{"points":9}}`), nil
		}
		return dataResponse(200, `{"data":{"list":[]}}`), nil
	})
	p.creditToday(context.Background(), true, false)
	raw, _ := os.ReadFile(creditSnapPath())
	for _, replacement := range []string{`"value":null`, `"value":"9"`, `"value":true`} {
		bad := strings.Replace(string(raw), `"value":9`, replacement, 1)
		if _, err := decodeCreditSnap([]byte(bad)); err == nil {
			t.Fatal("invalid snapshot accepted", replacement)
		}
	}
	for _, badDate := range []string{"2026-02-30", "not-a-date"} {
		bad := strings.ReplaceAll(string(raw), bjNow().Format("2006-01-02"), badDate)
		if _, err := decodeCreditSnap([]byte(bad)); err == nil {
			t.Fatal("invalid date accepted")
		}
	}
	// An account edit plus restart must not reload a former pool's known aggregate.
	p.setAccounts([]byte(`{"phones":["B"]}`))
	dir := p.dir
	closeRuntimeData()
	initRuntimeData(dir)
	c := pool.creditCached(context.Background())
	if c.Known || c.Fields.Balance.Known || len(c.Errors) == 0 {
		t.Fatal("old account set aggregate shown as current")
	}
}

type failOnReadBody struct {
	read   bool
	closed bool
}

func (b *failOnReadBody) Read([]byte) (int, error) {
	b.read = true
	return 0, errors.New("must not read")
}
func (b *failOnReadBody) Close() error { b.closed = true; return nil }
func TestDataFollowupCanceledRelayDoesNotRead(t *testing.T) {
	for _, stream := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		body := &failOnReadBody{}
		resp := dataResponse(200, "")
		resp.Body = body
		req := httptest.NewRequest("POST", "/chat", nil).WithContext(ctx)
		u := &usageAcc{}
		var code int
		if stream {
			code, _ = relayStream(httptest.NewRecorder(), req, resp, u)
		} else {
			code, _ = relayBuffered(httptest.NewRecorder(), req, resp, u)
		}
		if code != 499 || body.read || !body.closed {
			t.Fatal("canceled relay continued consuming")
		}
	}
}

func TestDataFollowupCreditOldContextWhileNewRunning(t *testing.T) {
	Stop()
	cfgA, cfgB := lifecycleConfig(t), lifecycleConfig(t)
	if err := Start(cfgA, 0); err != nil {
		t.Fatal(err)
	}
	old := runtimeFromContext(serviceContext())
	Stop()
	if err := Start(cfgB, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(Stop)
	now := runtimeFromContext(serviceContext())
	if err := now.pool.setAccounts([]byte(`{"phones":["synthetic"]}`)); err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int32
	// No upstream request should be admitted. Trap HTTP at the runtime transport.
	now.transport.RegisterProtocol("https", dataTransport(func(*http.Request) (*http.Response, error) {
		reads.Add(1)
		return nil, errors.New("unexpected refresh")
	}))
	old.pool.creditCached(old.ctx)
	old.pool.kickCreditRefresh(old.ctx)
	now.pool.creditCached(old.ctx)
	now.pool.kickCreditRefresh(old.ctx)
	now.pool.creditCached(context.Background())
	canceled, cancel := context.WithCancel(now.ctx)
	cancel()
	now.pool.creditCached(canceled)
	if atomic.LoadInt32(&creditRefreshing) != 0 || reads.Load() != 0 {
		t.Fatal("stale/canceled/unowned context borrowed runtime")
	}
	if len(creditLast) != 0 || !creditAt.IsZero() {
		t.Fatal("old callback changed credit cache")
	}
}
func TestDataFollowupUsageQueryRetriesAndStatus(t *testing.T) {
	dataSetup(t, "A")
	restore := injectAtomic(t, "write")
	usageWrite(usageRec{Ts: time.Now().Unix(), Model: "retry-query", St: "ok"})
	w := httptest.NewRecorder()
	handleUsageOverview(w, httptest.NewRequest("GET", "/usage?range=all", nil))
	var failed struct {
		Persistence struct {
			Pending int
			Error   string
			Durable bool
		}
		Totals struct{ Requests int }
	}
	if json.Unmarshal(w.Body.Bytes(), &failed) != nil || failed.Persistence.Pending != 1 || failed.Persistence.Error == "" || failed.Persistence.Durable || failed.Totals.Requests != 1 {
		t.Fatal("query hid persistence failure", w.Body.String())
	}
	restore()
	w = httptest.NewRecorder()
	handleUsageOverview(w, httptest.NewRequest("GET", "/usage?range=all", nil))
	if json.Unmarshal(w.Body.Bytes(), &failed) != nil || failed.Persistence.Pending != 0 || failed.Persistence.Error != "" || !failed.Persistence.Durable || failed.Totals.Requests != 1 {
		t.Fatal("normal query did not recover once", w.Body.String())
	}
}

func TestDataFollowupMaintenanceRetriesFailure(t *testing.T) {
	dataSetup(t, "A")
	restore := injectAtomic(t, "write")
	usageWrite(usageRec{Ts: time.Now().Unix(), Model: "maintenance-retry", St: "ok"})
	if usageFlush() == nil {
		t.Fatal("fault hidden")
	}
	restore()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { dataMaintenance(ctx); close(done) }()
	timer := time.NewTimer(3200 * time.Millisecond)
	<-timer.C
	cancel()
	<-done
	b, err := os.ReadFile(usageDayFile(bjNow().Format("2006-01-02")))
	if err != nil || strings.Count(string(b), "maintenance-retry") != 1 {
		t.Fatal("maintenance failed to recover exactly once")
	}
}
func TestDataFollowupEarlyUsageNotFinalAfterMoreChoices(t *testing.T) {
	body := "data: {\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":3}}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"more\"}}]}\n\ndata: [DONE]\n\n"
	u := &usageAcc{}
	code, _ := relayStream(httptest.NewRecorder(), httptest.NewRequest("POST", "/chat", nil), dataResponse(200, body), u)
	if code != 200 || !u.seen || u.final {
		t.Fatal("early cumulative falsely made final")
	}
}

func TestDataFollowupSameDirectoryFaultRestartNoSeedDuplicate(t *testing.T) {
	p := dataSetup(t, "A")
	restore := injectAtomic(t, "write")
	dayAddReq()
	dayAddTokens(13)
	usageWrite(usageRec{Ts: time.Now().Unix(), Model: "tail-only", P: 13, St: "ok"})
	if closeRuntimeData() == nil {
		t.Fatal("fault missing")
	}
	initRuntimeData(p.dir)
	rq, tk := daySnapshot()
	if rq != 1 || tk != 13 {
		t.Fatal("same-directory pending day stats discarded")
	}
	if usagePersistenceStatus()["pending"].(int) != 1 {
		t.Fatal("historical seed duplicated pending request")
	}
	restore()
	if err := closeRuntimeData(); err != nil {
		t.Fatal(err)
	}
	if rows := usageRange(0); len(rows) != 1 || rows[0].Model != "tail-only" {
		t.Fatal("fault restart duplicate", rows)
	}
}
