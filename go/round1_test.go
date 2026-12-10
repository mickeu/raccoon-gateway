package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// These are the round-one defect probes, extended to assert repaired contracts.
// Every file/credential/transport is synthetic and isolated.
func TestRound1LogFDRepeatedAttach(t *testing.T) {
	oldWriter := log.Writer()
	logMu.Lock()
	saved := logFile
	logFile = nil
	logMu.Unlock()
	defer func() {
		logMu.Lock()
		log.SetOutput(oldWriter)
		if logFile != nil {
			logFile.Close()
		}
		logFile = saved
		logMu.Unlock()
	}()
	dir := t.TempDir()
	open := func(name string) int {
		fd, e := syscall.Open(filepath.Join(dir, name), syscall.O_CREAT|syscall.O_WRONLY|syscall.O_APPEND, 0600)
		if e != nil {
			t.Fatal(e)
		}
		return fd
	}
	fd := open("host")
	defer func() { syscall.Close(fd) }()
	AttachLog(fd)
	if int(logFile.Fd()) == fd {
		t.Fatal("Go took ownership of borrowed FD")
	}
	var wg sync.WaitGroup
	done := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
				log.Print("concurrent synthetic log")
				runtime.Gosched()
			}
		}
	}()
	defer func() { close(done); wg.Wait() }()
	for i := 0; i < 20; i++ {
		oldOwned := int(logFile.Fd())
		AttachLog(fd)
		runtime.GC()
		runtime.Gosched()
		if _, e := syscall.Write(fd, []byte("repeat attach host alive\n")); e != nil {
			t.Fatalf("repeat attach closed borrowed descriptor: %v", e)
		}
		if _, e := syscall.Write(oldOwned, []byte("must be closed")); e != syscall.EBADF {
			t.Fatal("replaced owned duplicate not closed")
		}
		// Rotation: Go attaches the new host descriptor before the host closes old.
		next := open(fmt.Sprintf("rotation-%d", i))
		AttachLog(next)
		oldHost := fd
		if e := syscall.Close(oldHost); e != nil {
			t.Fatal(e)
		}
		fd = next
		reuse := open(fmt.Sprintf("reused-%d", i))
		if reuse != oldHost {
			n, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(reuse), syscall.F_DUPFD, uintptr(oldHost))
			if errno != 0 || int(n) != oldHost {
				t.Fatalf("could not exercise exact host FD reuse: %v", errno)
			}
			syscall.Close(reuse)
			reuse = int(n)
		}
		runtime.GC()
		runtime.Gosched()
		runtime.GC()
		if _, e := syscall.Write(reuse, []byte("reused FD stays owned by host\n")); e != nil {
			t.Fatalf("reused FD closed: %v", e)
		}
		syscall.Close(reuse)
		if _, e := syscall.Write(fd, []byte("host still alive\n")); e != nil {
			t.Fatalf("host FD closed: %v", e)
		}
		log.Print("new writer works")
	}
	// A failed attachment must preserve the functioning writer and its ownership.
	before := logFile
	AttachLog(-1)
	AttachLog(1 << 30)
	if logFile != before {
		t.Fatal("failed attachment replaced writer")
	}
	b, e := os.ReadFile(filepath.Join(dir, "rotation-19"))
	if e != nil || !strings.Contains(string(b), "new writer works") {
		t.Fatal("new log destination not written")
	}
}

func TestRound1DayRecoveryDoesNotClearNewerDirty(t *testing.T) {
	for _, closeFinal := range []bool{false, true} {
		t.Run(fmt.Sprint(closeFinal), func(t *testing.T) {
			dataSetup(t, "A")
			dayAddReq()
			rename := atomicRename
			t.Cleanup(func() { atomicRename = rename })
			atomicRename = func(string, string) error { return errors.New("synthetic storage failure") }
			dayAddTokens(10)
			if dayFlush() == nil {
				t.Fatal("fault not injected")
			}
			atomicRename = rename
			dayAddTokens(20)
			var err error
			if closeFinal {
				err = dayClose()
			} else {
				err = dayFlush()
			}
			if err != nil {
				t.Fatal(err)
			}
			var got dayFile
			b, e := os.ReadFile(dayPath)
			if e != nil {
				t.Fatal(e)
			}
			if e = json.Unmarshal(b, &got); e != nil {
				t.Fatal(e)
			}
			req, want := daySnapshot()
			if got.Tokens != 30 || got.Tokens != want || got.Req != req {
				t.Fatalf("durable=%+v memory=%d/%d", got, req, want)
			}
		})
	}
}

func TestRound1DayRecoveryDirectoryAndRollover(t *testing.T) {
	dataSetup(t, "A")
	oldPath := dayPath
	rename := atomicRename
	t.Cleanup(func() { atomicRename = rename })
	atomicRename = func(string, string) error { return errors.New("synthetic disk") }
	dayAddTokens(11)
	if dayClose() == nil {
		t.Fatal("fault not injected")
	}
	next := t.TempDir()
	initDayStats(next)
	dayAddTokens(22)
	atomicRename = rename
	if e := dayFlush(); e != nil {
		t.Fatal(e)
	}
	read := func(path string) dayFile {
		var f dayFile
		b, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(b, &f); e != nil {
			t.Fatal(e)
		}
		return f
	}
	if read(oldPath).Tokens != 11 || read(dayPath).Tokens != 22 {
		t.Fatal("directory data mixed")
	}
	dayMu.Lock()
	dayStamp = bjNow().AddDate(0, 0, -1).Format("2006-01-02")
	dayVersion++
	dayDirty = true
	dayMu.Unlock()
	atomicRename = func(string, string) error { return errors.New("synthetic rollover failure") }
	// Save yesterday without dayFlush rolling to today first.
	dayMu.Lock()
	_ = daySaveLocked(true)
	dayMu.Unlock()
	atomicRename = rename
	dayAddTokens(7)
	if e := dayClose(); e != nil {
		t.Fatal(e)
	}
	if f := read(dayPath); f.Date != bjNow().Format("2006-01-02") || f.Tokens != 7 {
		t.Fatalf("old date polluted new: %+v", f)
	}
}

func TestRound1RetrySelectsOtherHealthyAccount(t *testing.T) {
	p := dataSetup(t, "A", "B")
	tried := map[string]bool{}
	_, ph, e := p.pickOne(context.Background(), tried)
	if e != nil || ph != "A" {
		t.Fatal("setup selection")
	}
	p.markFail(ph, "synthetic 503")
	_, ph, e = p.pickOne(context.Background(), tried)
	if e != nil || ph != "B" {
		t.Fatalf("healthy B skipped: %q %v", ph, e)
	}
	if _, _, e = p.pickOne(context.Background(), tried); e == nil {
		t.Fatal("tried identity repeated")
	}
}

func TestRound1RealChatRetry(t *testing.T) {
	for _, tc := range []struct {
		name   string
		phones []string
		codes  []int
		cancel bool
	}{
		{"two", []string{"A", "B"}, []int{503, 200}, false},
		{"multi-auth", []string{"A", "B", "C", "D"}, []int{401, 403, 429, 200}, false},
		{"exhausted", []string{"A", "B", "C"}, []int{503, 503, 503}, false},
		{"cancel", []string{"A", "B"}, []int{503, 200}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := dataSetup(t, tc.phones...)
			for _, ph := range tc.phones {
				p.tokens[ph].Access = "synthetic-" + ph
			}
			oldCfg := getCfg()
			t.Cleanup(func() { cfgMu.Lock(); cfg = oldCfg; cfgMu.Unlock() })
			cfgMu.Lock()
			cfg.MaxAttempts = 8
			cfgMu.Unlock()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var got []string
			dataMock(t, func(r *http.Request) (*http.Response, error) {
				ph := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer synthetic-")
				got = append(got, ph)
				index := -1
				for i, v := range tc.phones {
					if v == ph {
						index = i
					}
				}
				if index < 0 {
					t.Fatal("unexpected identity")
				}
				if tc.cancel {
					cancel()
				}
				// Reset cooldown to prove request-local exclusion still prevents reuse.
				p.mu.Lock()
				for _, s := range p.state {
					s.CoolUntil = 0
				}
				p.mu.Unlock()
				return dataResponse(tc.codes[index], `{"usage":{"prompt_tokens":1,"completion_tokens":1}}`), nil
			})
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/chat", strings.NewReader(`{}`)).WithContext(ctx)
			handleChat(w, r)
			want := tc.phones
			if tc.cancel {
				want = tc.phones[:1]
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("calls=%v want=%v", got, want)
			}
			if !tc.cancel {
				code := 200
				if tc.name == "exhausted" {
					code = 502
				}
				if w.Code != code {
					t.Fatalf("status %d want %d", w.Code, code)
				}
			}
		})
	}
}

func TestRound1AuthFailureAndCoolingStillReachHealthy(t *testing.T) {
	p := dataSetup(t, "A", "B", "C")
	p.tokens["A"].Access = ""
	p.tokens["B"].Access = "synthetic-B"
	p.tokens["C"].Access = "synthetic-C"
	p.markFail("B", "synthetic cooling")
	var calls []string
	dataMock(t, func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.Path)
		if strings.Contains(r.URL.Path, "login") {
			return dataResponse(401, `{}`), nil
		}
		if r.Header.Get("Authorization") != "Bearer synthetic-C" {
			t.Fatal("wrong healthy identity")
		}
		return dataResponse(200, `{}`), nil
	})
	w := httptest.NewRecorder()
	handleChat(w, httptest.NewRequest("POST", "/chat", strings.NewReader(`{}`)))
	if w.Code != 200 || len(calls) != 2 {
		t.Fatalf("healthy account not reached status=%d calls=%v", w.Code, calls)
	}
}

func TestRound1NullCredentialsMustNotOverwrite(t *testing.T) {
	p := dataSetup(t, "A", "B")
	before, _ := os.ReadFile(p.accountsPath())
	version := p.revision()
	password, nation := p.password, p.nation
	for _, key := range []string{"password", "nation", "nation_code"} {
		for _, value := range []string{"null", "42", "{}", "[]", "true"} {
			t.Run(key+"/"+value, func(t *testing.T) {
				raw := fmt.Sprintf(`{"phones":["C"],"nation":"86",%q:%s}`, key, value)
				w := httptest.NewRecorder()
				handlePanelAccounts(w, httptest.NewRequest("POST", "/panel/api/accounts", strings.NewReader(raw)))
				after, _ := os.ReadFile(p.accountsPath())
				if w.Code != 400 || string(after) != string(before) || p.revision() != version || p.password != password || p.nation != nation || !reflect.DeepEqual(p.phonesSnapshot(), []string{"A", "B"}) {
					t.Fatal("invalid explicit type changed file/revision/pool")
				}
			})
		}
	}
	// Missing fields keep the defined replace semantics: empty password, default 86.
	w := httptest.NewRecorder()
	handlePanelAccounts(w, httptest.NewRequest("POST", "/panel/api/accounts", strings.NewReader(`{"phones":["A"]}`)))
	if w.Code != 200 || p.password != "" || p.nation != "86" {
		t.Fatal("headerless configuration compatibility changed")
	}
	if e := p.setAccounts([]byte(`{"phones":["A"],"password":"","nation_code":"44"}`)); e != nil || p.nation != "44" {
		t.Fatal("string fallback rejected")
	}
}

func TestRound1BadLegacyTailDoesNotBlockNewDay(t *testing.T) {
	dataSetup(t, "A")
	dir := filepath.Dir(usageDir)
	yesterday := bjNow().AddDate(0, 0, -1)
	day := yesterday.Format("2006-01-02")
	path := usageDayFile(day)
	evidence := []byte(`{"ts":`)
	if e := os.WriteFile(path, evidence, 0600); e != nil {
		t.Fatal(e)
	}
	for _, r := range []usageRec{{Ts: yesterday.Unix(), Model: "old-pending"}, {Ts: time.Now().Unix(), Model: "new-day"}} {
		if e := usageWrite(r); e != nil {
			t.Fatal(e)
		}
	}
	if usageFlush() == nil {
		t.Fatal("damaged source must remain visible")
	}
	if _, e := os.Stat(usageDayFile(bjNow().Format("2006-01-02"))); e != nil {
		t.Fatal("healthy date blocked", e)
	}
	b, _ := os.ReadFile(path)
	if string(b) != string(evidence) {
		t.Fatal("damaged source overwritten")
	}
	if usagePersistenceStatus()["pending"].(int) != 0 {
		t.Fatal("recovery sidecar not committed")
	}
	if rows := usageLoadDay(day); len(rows) != 1 || rows[0].Model != "old-pending" {
		t.Fatal("recovery row missing/duplicated")
	}
	_ = usageClose()
	initUsageStore(dir)
	if rows := usageRange(0); len(rows) != 2 {
		t.Fatalf("restart rows=%d", len(rows))
	}
	if usagePersistenceStatus()["quarantined"].(int) != 1 {
		t.Fatal("restart hid damage")
	}
	// Switching directories cannot relabel either committed or pending old rows.
	next := t.TempDir()
	initDayStats(next)
	initUsageStore(next)
	if len(usageRange(0)) != 0 {
		t.Fatal("old directory leaked into new")
	}
	if e := usageWrite(usageRec{Ts: time.Now().Unix(), Model: "new-dir"}); e != nil {
		t.Fatal(e)
	}
	if e := usageFlush(); e != nil {
		t.Fatal("new directory blocked", e)
	}
	initDayStats(dir)
	initUsageStore(dir)
	if len(usageRange(0)) != 2 {
		t.Fatal("old directory recovery changed")
	}
	b, _ = os.ReadFile(path)
	if string(b) != string(evidence) {
		t.Fatal("original evidence changed on restart")
	}
}

func TestRound1UsageFailedRecoveryBoundedAndIndependent(t *testing.T) {
	dataSetup(t, "A")
	oldDir := filepath.Dir(usageDir)
	old := bjNow().AddDate(0, 0, -70)
	path := usageDayFile(old.Format("2006-01-02"))
	evidence := []byte(`{"ts":`)
	if e := os.WriteFile(path, evidence, 0600); e != nil {
		t.Fatal(e)
	}
	rename := atomicRename
	t.Cleanup(func() { atomicRename = rename })
	atomicRename = func(from, to string) error {
		if to == path+usageRecoverySuffix {
			return errors.New("synthetic recovery disk failure")
		}
		return rename(from, to)
	}
	accepted := 0
	for i := 0; i < 20; i++ {
		if e := usageWrite(usageRec{Ts: old.Unix(), Model: strings.Repeat("x", 300000)}); e == nil {
			accepted++
		}
	}
	if accepted == 0 || accepted == 20 {
		t.Fatal("file capacity not bounded")
	}
	status := usagePersistenceStatus()
	if status["pending_bytes"].(int) > usageFileQueueBytes || status["pending"].(int) != accepted {
		t.Fatal("pending not retained within per-file budget")
	}
	if e := usageWrite(usageRec{Ts: time.Now().Unix(), Model: "healthy"}); e != nil {
		t.Fatal("bad destination exhausted healthy capacity", e)
	}
	_ = usageFlush()
	if _, e := os.Stat(usageDayFile(bjNow().Format("2006-01-02"))); e != nil {
		t.Fatal("other date did not commit", e)
	}
	usagePrune(60)
	b, _ := os.ReadFile(path)
	if string(b) != string(evidence) {
		t.Fatal("prune removed evidence")
	}
	next := t.TempDir()
	initDayStats(next)
	initUsageStore(next)
	if e := usageWrite(usageRec{Ts: time.Now().Unix(), Model: "different-dir"}); e != nil {
		t.Fatal(e)
	}
	_ = usageFlush()
	if rows := usageRange(0); len(rows) != 1 || rows[0].Model != "different-dir" {
		t.Fatal("old pending relabeled")
	}
	atomicRename = rename
	_ = usageFlush()
	if usagePersistenceStatus()["pending"].(int) != 0 {
		t.Fatal("pending not recovered")
	}
	initDayStats(oldDir)
	initUsageStore(oldDir)
	if rows := usageRange(0); len(rows) != accepted+1 {
		t.Fatalf("recovered rows=%d want=%d", len(rows), accepted+1)
	}
	// Reopen after successful recovery; accepted rows must not be replayed twice.
	initUsageStore(oldDir)
	if rows := usageRange(0); len(rows) != accepted+1 {
		t.Fatal("recovery duplicated after restart")
	}
	b, _ = os.ReadFile(path)
	if string(b) != string(evidence) {
		t.Fatal("recovery rewrote source")
	}
}

func TestRound1UsageCountLimitLeavesHealthyCapacity(t *testing.T) {
	dataSetup(t, "A")
	badDay := bjNow().AddDate(0, 0, -2)
	badPath := usageDayFile(badDay.Format("2006-01-02"))
	rename := atomicRename
	t.Cleanup(func() { atomicRename = rename })
	atomicRename = func(from, to string) error {
		if to == badPath {
			return errors.New("synthetic target failure")
		}
		return rename(from, to)
	}
	for i := 0; i < usageFileQueueLimit; i++ {
		if e := usageWrite(usageRec{Ts: badDay.Unix(), Model: "bad"}); e != nil {
			t.Fatal(e)
		}
	}
	if e := usageWrite(usageRec{Ts: badDay.Unix(), Model: "overflow"}); e == nil {
		t.Fatal("per-file count unbounded")
	}
	if e := usageWrite(usageRec{Ts: time.Now().Unix(), Model: "healthy"}); e != nil {
		t.Fatal(e)
	}
	_ = usageFlush()
	if _, e := os.Stat(usageDayFile(bjNow().Format("2006-01-02"))); e != nil {
		t.Fatal("healthy target blocked", e)
	}
	atomicRename = rename
	if e := usageFlush(); e != nil {
		t.Fatal(e)
	}
	if len(usageLoadDay(badDay.Format("2006-01-02"))) != usageFileQueueLimit {
		t.Fatal("accepted records lost")
	}
}

func TestRound1StaleAccountActionMustNotTargetReplacement(t *testing.T) {
	for _, action := range []string{"checkin", "probe", "bills"} {
		for _, change := range []string{`{"phones":["B","A"]}`, `{"phones":["B"]}`, `{"phones":["C","A","B"]}`} {
			t.Run(action+change, func(t *testing.T) {
				p := dataSetup(t, "A", "B")
				p.tokens["A"].Access = "synthetic-A"
				p.tokens["B"].Access = "synthetic-B"
				list := httptest.NewRecorder()
				handleAccountsList(list, httptest.NewRequest("GET", "/list", nil))
				var shown struct {
					Accounts []struct {
						ID string `json:"id"`
					}
				}
				if e := json.Unmarshal(list.Body.Bytes(), &shown); e != nil || len(shown.Accounts) != 2 {
					t.Fatal("list setup")
				}
				id := shown.Accounts[0].ID
				if e := p.setAccounts([]byte(change)); e != nil {
					t.Fatal(e)
				}
				var targets []string
				dataMock(t, func(r *http.Request) (*http.Response, error) {
					targets = append(targets, r.Header.Get("Authorization"))
					return dataResponse(200, `{"data":{"list":[]}}`), nil
				})
				request := func(key, query string) *httptest.ResponseRecorder {
					w := httptest.NewRecorder()
					method := "POST"
					if action == "bills" {
						method = "GET"
					}
					handleAccountRouter(w, httptest.NewRequest(method, "/panel/api/account/"+key+"/"+action+query, nil))
					return w
				}
				if w := request("0", ""); w.Code != 409 {
					t.Fatalf("bare legacy index accepted %d", w.Code)
				}
				if w := request("0", "?id="+id); w.Code != 409 {
					t.Fatalf("stale index accepted %d", w.Code)
				}
				if len(targets) != 0 {
					t.Fatal("stale legacy index made upstream call")
				}
				w := request(id, "")
				removed := change == `{"phones":["B"]}`
				if removed {
					if w.Code != 404 || len(targets) != 0 {
						t.Fatal("removed ID targeted replacement")
					}
				} else if w.Code != 200 {
					t.Fatalf("stable action status=%d", w.Code)
				}
				// 签到现在会打两次上游（setting_info + 领取 prepare），
				// 要求的是每次都落在捕获的账号上，不是次数。
				for _, tg := range targets {
					if tg != "Bearer synthetic-A" {
						t.Fatalf("stable action targets=%v", targets)
					}
				}
			})
		}
	}
}

func TestRound1LegacyBoundIndexAndConcurrentReorder(t *testing.T) {
	for _, action := range []string{"checkin", "probe", "bills"} {
		t.Run(action, func(t *testing.T) {
			p := dataSetup(t, "A", "B")
			p.tokens["A"].Access = "synthetic-A"
			p.tokens["B"].Access = "synthetic-B"
			entered, release := make(chan struct{}), make(chan struct{})
			var enteredOnce sync.Once
			dataMock(t, func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("Authorization") != "Bearer synthetic-A" {
					t.Error("replacement account targeted")
				}
				enteredOnce.Do(func() { close(entered) })
				<-release
				return dataResponse(200, `{"data":{"list":[]}}`), nil
			})
			done := make(chan struct{})
			w := httptest.NewRecorder()
			method := "POST"
			if action == "bills" {
				method = "GET"
			}
			go func() {
				defer close(done)
				handleAccountRouter(w, httptest.NewRequest(method, "/panel/api/account/0/"+action+"?id="+accountID("A"), nil))
			}()
			select {
			case <-entered:
			case <-time.After(2 * time.Second):
				t.Fatal("valid bound index did not call upstream")
			}
			if e := p.setAccounts([]byte(`{"phones":["B"]}`)); e != nil {
				t.Fatal(e)
			}
			close(release)
			<-done
			if w.Code != 200 {
				t.Fatal("valid request failed")
			}
		})
	}
}

func TestRound1BalanceMalformedObjectReturnsError(t *testing.T) {
	dataSetup(t, "A")
	dataMock(t, func(*http.Request) (*http.Response, error) {
		return dataResponse(200, `{"error":{"message":"synthetic"},"data":{"points":1}}`), nil
	})
	if _, e := fetchBalance(context.Background(), "synthetic"); e == nil {
		t.Fatal("expected business error")
	}
}

func TestRound1UsageFreshProcessRecovery(t *testing.T) {
	// The helper has fresh globals and only reads the parent's synthetic directory.
	if len(os.Args) >= 3 && os.Args[len(os.Args)-2] == "round1-reopen" {
		dir := os.Args[len(os.Args)-1]
		initDayStats(dir)
		initUsageStore(dir)
		rows := usageRange(0)
		if len(rows) != 1 || rows[0].Model != "persisted-sidecar" {
			t.Fatal("fresh process lost/duplicated recovery row")
		}
		if usagePersistenceStatus()["quarantined"].(int) != 1 {
			t.Fatal("fresh process hid damaged source")
		}
		return
	}
	dataSetup(t, "A")
	dir := filepath.Dir(usageDir)
	path := usageDayFile(bjNow().Format("2006-01-02"))
	evidence := []byte(`{"ts":`)
	if e := os.WriteFile(path, evidence, 0600); e != nil {
		t.Fatal(e)
	}
	if e := usageWrite(usageRec{Ts: time.Now().Unix(), Model: "persisted-sidecar"}); e != nil {
		t.Fatal(e)
	}
	_ = usageClose()
	for i := 0; i < 2; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRound1UsageFreshProcessRecovery$", "--", "round1-reopen", dir)
		out, e := cmd.CombinedOutput()
		cancel()
		if e != nil {
			t.Fatalf("fresh process: %v: %s", e, out)
		}
	}
	if b, _ := os.ReadFile(path); string(b) != string(evidence) {
		t.Fatal("restart changed original evidence")
	}
}

func TestRound1UsageDamagedSidecarRetainsPending(t *testing.T) {
	dataSetup(t, "A")
	yesterday := bjNow().AddDate(0, 0, -1)
	day := yesterday.Format("2006-01-02")
	path := usageDayFile(day)
	original := []byte(`{"ts":`)
	side := []byte(`{"model":`)
	if e := os.WriteFile(path, original, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path+usageRecoverySuffix, side, 0600); e != nil {
		t.Fatal(e)
	}
	if e := usageWrite(usageRec{Ts: yesterday.Unix(), Model: "retained"}); e != nil {
		t.Fatal(e)
	}
	if e := usageWrite(usageRec{Ts: time.Now().Unix(), Model: "healthy"}); e != nil {
		t.Fatal(e)
	}
	if usageFlush() == nil || usagePersistenceStatus()["pending"].(int) != 1 {
		t.Fatal("damaged recovery lost pending/error")
	}
	if b, _ := os.ReadFile(path); string(b) != string(original) {
		t.Fatal("source rewritten")
	}
	if b, _ := os.ReadFile(path + usageRecoverySuffix); string(b) != string(side) {
		t.Fatal("sidecar rewritten")
	}
	if rows := usageLoadDay(bjNow().Format("2006-01-02")); len(rows) != 1 || rows[0].Model != "healthy" {
		t.Fatal("healthy date blocked")
	}
	if rows := usageLoadDay(day); len(rows) != 1 || rows[0].Model != "retained" {
		t.Fatal("pending invisible")
	}
	// Explicit test-only repair allows cleanup; production never repairs evidence.
	if e := os.WriteFile(path+usageRecoverySuffix, nil, 0600); e != nil {
		t.Fatal(e)
	}
	_ = usageFlush()
	if usagePersistenceStatus()["pending"].(int) != 0 {
		t.Fatal("pending did not recover")
	}
}

func TestRound1DayOldRecoveryOnReopenWithoutNewTraffic(t *testing.T) {
	dataSetup(t, "A")
	dir := filepath.Dir(dayPath)
	dayMu.Lock()
	dayStamp = bjNow().AddDate(0, 0, -1).Format("2006-01-02")
	dayTok = 99
	dayDirty = true
	dayVersion++
	dayMu.Unlock()
	rename := atomicRename
	t.Cleanup(func() { atomicRename = rename })
	atomicRename = func(string, string) error { return errors.New("synthetic previous-day failure") }
	if dayClose() == nil {
		t.Fatal("fault not injected")
	}
	initDayStats(dir)
	atomicRename = rename
	if e := dayClose(); e != nil {
		t.Fatal(e)
	}
	var f dayFile
	b, e := os.ReadFile(dayPath)
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(b, &f); e != nil {
		t.Fatal(e)
	}
	if f.Date != bjNow().Format("2006-01-02") || f.Tokens != 0 {
		t.Fatalf("stale recovery on empty new day: %+v", f)
	}
}
