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
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Install directly on the owning runtime: Transport.Clone does not retain
// RegisterProtocol mocks. All non-mock dialing is forbidden, including redirects.
func r3Transport(f dataTransport) *http.Transport {
	tr := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("round3: non-mock network forbidden")
	}, DialTLSContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("round3: non-mock TLS forbidden")
	}}
	tr.RegisterProtocol("https", f)
	tr.RegisterProtocol("http", dataTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("round3: HTTP forbidden") }))
	return tr
}
func r3Runtime(t *testing.T, p *Pool, f dataTransport) *serviceRuntime {
	t.Helper()
	rt := newServiceRuntime(3001)
	rt.pool = p
	rt.dir = p.dir
	rt.transport.CloseIdleConnections()
	rt.transport = r3Transport(f)
	t.Cleanup(func() { rt.seal(); rt.tasks.Wait(); rt.transport.CloseIdleConnections() })
	return rt
}
func r3Post(t *testing.T, rt *serviceRuntime, edit int) {
	t.Helper()
	w := httptest.NewRecorder()
	// Exercise the real admission wrapper AND the real accounts POST handler.
	rt.handler(http.HandlerFunc(handlePanelAccounts)).ServeHTTP(w, httptest.NewRequest("POST", "/panel/api/accounts", strings.NewReader(fmt.Sprintf(`{"phones":["A"],"password":"synthetic-%d"}`, edit))))
	if w.Code != 200 {
		t.Fatalf("account POST status=%d", w.Code)
	}
}
func r3Join(t *testing.T, rt *serviceRuntime) {
	t.Helper()
	done := make(chan struct{})
	go func() { rt.tasks.Wait(); close(done) }()
	awaitLifecycle(t, done, "credit tasks joined")
}
func r3Known(t *testing.T, want float64) {
	t.Helper()
	creditMu.Lock()
	defer creditMu.Unlock()
	if creditNeedsRefresh || !creditCache.Known || creditCache.Points != want {
		t.Fatalf("latest config not refreshed: needed=%t known=%t points=%v", creditNeedsRefresh, creditCache.Known, creditCache.Points)
	}
}
func TestRound3CreditHotEditCoalesces(t *testing.T) {
	for _, syncLeader := range []bool{false, true} {
		for _, edits := range []int{1, 3} {
			t.Run(fmt.Sprintf("sync=%t/edits=%d", syncLeader, edits), func(t *testing.T) {
				p := dataSetup(t, "A")
				entered, release := make(chan struct{}), make(chan struct{})
				var balances atomic.Int32
				rt := r3Runtime(t, p, func(r *http.Request) (*http.Response, error) {
					if r.Context().Err() != nil {
						return nil, r.Context().Err()
					}
					if strings.HasSuffix(r.URL.Path, "/balance") {
						n := balances.Add(1)
						if n == 1 {
							close(entered)
							select {
							case <-release:
							case <-r.Context().Done():
								return nil, r.Context().Err()
							}
						}
						return dataResponse(200, fmt.Sprintf(`{"data":{"points":%d}}`, n*100)), nil
					}
					return dataResponse(200, `{"data":{"list":[]}}`), nil
				})
				leader := make(chan struct{})
				if syncLeader {
					go func() {
						rt.handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p.creditToday(r.Context(), true, false) })).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/credit", nil))
						close(leader)
					}()
				} else {
					p.kickCreditRefresh(rt.ctx)
					close(leader)
				}
				awaitLifecycle(t, entered, "slow balance entered")
				for i := 0; i < edits; i++ {
					r3Post(t, rt, i)
				}
				if _, err := os.Stat(filepath.Join(p.dir, "credit_snapshot.json")); !os.IsNotExist(err) {
					t.Fatal("obsolete in-flight batch published")
				}
				close(release)
				awaitLifecycle(t, leader, "synchronous leader exited")
				r3Join(t, rt)
				// No GET or creditCached call after editing: completion must be autonomous.
				r3Known(t, 200)
				if n := balances.Load(); n != 2 {
					t.Fatalf("edits not coalesced, balances=%d", n)
				}
				if atomic.LoadInt32(&creditRefreshing) != 0 {
					t.Fatal("refresh worker retained")
				}
				b, err := os.ReadFile(filepath.Join(p.dir, "credit_snapshot.json"))
				if err != nil {
					t.Fatal(err)
				}
				var snap creditSnap
				if json.Unmarshal(b, &snap) != nil || snap.Cache.Points != 200 {
					t.Fatal("latest snapshot missing")
				}
			})
		}
	}
}

func TestRound3CreditEditDuringSuccessorAndFailureBound(t *testing.T) {
	p := dataSetup(t, "A")
	entered := make(chan int, 4)
	release := make(chan struct{})
	var balances atomic.Int32
	rt := r3Runtime(t, p, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/balance") {
			n := int(balances.Add(1))
			entered <- n
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return dataResponse(503, `{}`), nil
		}
		return dataResponse(503, `{}`), nil
	})
	p.kickCreditRefresh(rt.ctx)
	for i := 1; i <= 2; i++ {
		select {
		case n := <-entered:
			if n != i {
				t.Fatal("unexpected batch")
			}
		case <-time.After(time.Second):
			t.Fatal("batch missing")
		}
		r3Post(t, rt, i)
		release <- struct{}{}
	}
	select {
	case n := <-entered:
		if n != 3 {
			t.Fatal("latest batch missing")
		}
	case <-time.After(time.Second):
		t.Fatal("successor missing")
	}
	release <- struct{}{}
	r3Join(t, rt)
	if balances.Load() != 3 || atomic.LoadInt32(&creditRefreshing) != 0 {
		t.Fatal("failed refresh retried without new edit")
	}
	creditMu.Lock()
	invalid, known := creditNeedsRefresh, creditCache.Known
	creditMu.Unlock()
	if invalid || known {
		t.Fatal("failed latest attempt must finish with unknown fields, not busy-loop")
	}
}

func TestRound3CreditStopDropsPending(t *testing.T) {
	Stop()
	cfg := lifecycleConfig(t)
	entered := make(chan struct{})
	var calls atomic.Int32
	deps := startupDependencies{newRuntime: func(id uint64) *serviceRuntime {
		rt := newServiceRuntime(id)
		rt.transport.CloseIdleConnections()
		rt.transport = r3Transport(func(r *http.Request) (*http.Response, error) {
			if calls.Add(1) == 1 {
				close(entered)
			}
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		return rt
	}}
	if err := startService(cfg, 0, deps); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	rt := runtimeFromContext(serviceContext())
	p := rt.pool
	if err := p.setAccounts([]byte(`{"phones":["A"],"password":"synthetic"}`)); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.tokens["A"] = &tokenRec{Access: "synthetic", Exp: time.Now().Add(time.Hour).Unix()}
	p.mu.Unlock()
	p.kickCreditRefresh(rt.ctx)
	awaitLifecycle(t, entered, "Stop fixture entered")
	r3Post(t, rt, 1)
	r3Post(t, rt, 2)
	Stop()
	p.kickCreditRefresh(rt.ctx)
	p.refreshInvalidCredit(rt.ctx)
	if calls.Load() != 1 || atomic.LoadInt32(&creditRefreshing) != 0 || State() != stateStopped {
		t.Fatal("Stop admitted replacement request")
	}
	if _, err := os.Stat(filepath.Join(p.dir, "credit_snapshot.json")); !os.IsNotExist(err) {
		t.Fatal("canceled batch wrote snapshot")
	}
	// A new runtime cannot inherit a pending request or be woken by an old callback.
	if err := startService(lifecycleConfig(t), 0, deps); err != nil {
		t.Fatal(err)
	}
	pool.kickCreditRefresh(rt.ctx)
	p.kickCreditRefresh(serviceContext())
	Stop()
	if calls.Load() != 1 {
		t.Fatal("old generation revived refresh")
	}
}

func r3Overview(t *testing.T, rg string) (map[string]any, int) {
	t.Helper()
	w := httptest.NewRecorder()
	handleUsageOverview(w, httptest.NewRequest("GET", "/panel/api/v2/usage/overview?range="+rg, nil))
	var out struct {
		Persistence map[string]any
		TotalRows   int `json:"total_rows"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatal("overview response invalid")
	}
	return out.Persistence, out.TotalRows
}
func r3Health(t *testing.T, rg, source string, wantErr bool, rows int) {
	t.Helper()
	p, n := r3Overview(t, rg)
	msg, _ := p["error"].(string)
	if (msg != "") != wantErr || p["durable"] == wantErr || p["accepted_durable"] != true || n != rows {
		t.Fatalf("range=%s error=%t durable=%v accepted=%v rows=%d", rg, msg != "", p["durable"], p["accepted_durable"], n)
	}
	if wantErr && !strings.Contains(msg, source) {
		t.Fatal("error lost source path")
	}
}
func TestRound3UsageOpenELOOP(t *testing.T) {
	dataSetup(t, "A")
	path := usageDayFile(bjNow().AddDate(0, 0, -1).Format("2006-01-02"))
	if err := os.Symlink(path, path); err != nil {
		t.Fatal(err)
	}
	for _, rg := range []string{"3d", "today", "all", "3d"} {
		r3Health(t, rg, path, true, 0)
		if !errors.Is(usageFlush(), syscall.ELOOP) {
			t.Fatal("empty flush lost ELOOP")
		}
	}
	if link, err := os.Readlink(path); err != nil || link != path {
		t.Fatal("unreadable source altered")
	}
	// ENOENT is normal for a never-seen source, but cannot prove a previously
	// unreadable source has recovered.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	r3Health(t, "3d", path, true, 0)
	initUsageStore(pool.dir)
	if !errors.Is(usageFlush(), syscall.ELOOP) {
		t.Fatal("same-directory reopen cleared unrecovered source")
	}
	if err := os.WriteFile(path, []byte{}, 0600); err != nil {
		t.Fatal(err)
	}
	r3Health(t, "3d", "", false, 0)
}

type r3ReadFault struct{ io.Reader }

func (r3ReadFault) Read([]byte) (int, error) { return 0, syscall.EIO }
func (r3ReadFault) Close() error             { return nil }
func TestRound3UsageSourceFaultMatrix(t *testing.T) {
	for _, sidecar := range []bool{false, true} {
		for _, mode := range []string{"EACCES", "EIO", "scan"} {
			t.Run(fmt.Sprintf("sidecar=%t/%s", sidecar, mode), func(t *testing.T) {
				dataSetup(t, "A")
				day := bjNow().AddDate(0, 0, -1)
				path := usageDayFile(day.Format("2006-01-02"))
				if sidecar {
					path += usageRecoverySuffix
				}
				raw, _ := json.Marshal(usageRec{Ts: day.Unix(), Model: "synthetic", St: "ok", Known: true, P: 7})
				raw = append(raw, '\n')
				if err := os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
				normal := usageOpen
				t.Cleanup(func() { usageOpen = normal })
				usageOpen = func(p string) (io.ReadCloser, error) {
					if p == path {
						if mode == "scan" {
							return r3ReadFault{}, nil
						}
						fault := syscall.EIO
						if mode == "EACCES" {
							fault = syscall.EACCES
						}
						return nil, &os.PathError{Op: "open", Path: p, Err: fault}
					}
					return normal(p)
				}
				for _, rg := range []string{"3d", "today", "all", "3d"} {
					r3Health(t, rg, path, true, 0)
					usageLoadDay(bjNow().Format("2006-01-02"))
					if usageFlush() == nil {
						t.Fatal("other day or maintenance flush cleared source fault")
					}
				}
				if len(usageQuarantined) != 0 {
					t.Fatal("transient scan/open error became permanent corruption")
				}
				after, _ := os.ReadFile(path)
				if string(after) != string(raw) {
					t.Fatal("source bytes changed")
				}
				usageOpen = normal
				for _, rg := range []string{"3d", "today", "all"} {
					r3Health(t, rg, "", false, 1)
				}
				after, _ = os.ReadFile(path)
				if string(after) != string(raw) {
					t.Fatal("recovery rewrote source")
				}
			})
		}
	}
}
func TestRound3UsageIndependentErrorsAndInitScan(t *testing.T) {
	p := dataSetup(t, "A")
	day := bjNow().AddDate(0, 0, -1).Format("2006-01-02")
	path := usageDayFile(day)
	bad := usageDayFile(bjNow().AddDate(0, 0, -2).Format("2006-01-02"))
	if err := os.WriteFile(path, []byte{}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("null\n"), 0600); err != nil {
		t.Fatal(err)
	}
	open, readDir := usageOpen, usageReadDir
	t.Cleanup(func() { usageOpen = open; usageReadDir = readDir })
	usageOpen = func(p string) (io.ReadCloser, error) {
		if p == path {
			return nil, &os.PathError{Op: "open", Path: p, Err: syscall.EACCES}
		}
		return open(p)
	}
	// Initialization must retain file failures too, even before a day query.
	initUsageStore(p.dir)
	if !errors.Is(usageFlush(), syscall.EACCES) {
		t.Fatal("initial file scan error lost")
	}
	usageReadDir = func(p string) ([]os.DirEntry, error) {
		return nil, &os.PathError{Op: "readdir", Path: p, Err: syscall.EIO}
	}
	r3Overview(t, "3d")
	usageOpen = open
	usageLoadDay(day)
	if _, ok := usageSourceErrors[path]; ok {
		t.Fatal("successful source did not recover")
	}
	if !errors.Is(usageFlush(), syscall.EIO) || len(usageQuarantined) != 1 {
		t.Fatal("source recovery cleared directory/corruption")
	}
	usageReadDir = readDir
	r3Overview(t, "all")
	if usageDirErr != nil || usageFlush() == nil || len(usageQuarantined) != 1 {
		t.Fatal("directory recovery cleared corrupt evidence")
	}
	b, _ := os.ReadFile(bad)
	if string(b) != "null\n" {
		t.Fatal("corrupt source changed")
	}
}

// This feeds actual handleUsageDaily JSON to the production JS functions; no
// hand-written rendering model and no checked-in date-dependent fixture.
func TestRound3DailyProductionJS(t *testing.T) {
	dataSetup(t, "A")
	today := bjNow().Format("2006-01-02")
	fixtures := map[string]json.RawMessage{}
	for _, mode := range []string{"unknown", "zero", "positive", "partial-fields", "old-date"} {
		date := today
		if mode == "old-date" {
			date = bjNow().AddDate(0, 0, -1).Format("2006-01-02")
		}
		f := creditField{Known: mode != "unknown", Date: date, Value: 0}
		if mode == "positive" || mode == "partial-fields" {
			f.Value = 17
		}
		creditMu.Lock()
		creditAt = time.Now()
		creditNeedsRefresh = false
		creditCache = dayCredit{Date: date, Known: mode != "unknown" && mode != "partial-fields", Fields: creditFields{Expense: f}}
		creditMu.Unlock()
		w := httptest.NewRecorder()
		handleUsageDaily(w, httptest.NewRequest("GET", "/panel/api/v2/usage/daily?days=3", nil))
		fixtures[mode] = append([]byte(nil), w.Body.Bytes()...)
	}
	raw, err := json.Marshal(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "daily.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", "webpanel/round3.test.js", path)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("production JS: %v\n%s", err, out)
	}
	t.Log(strings.TrimSpace(string(out)))
}
