package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// R1-04-Q1: use the real store and HTTP handler, only with temporary files.
// No server, pool, accounts, upstream transport or production port is needed.
func q1UsageSetup(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	initDayStats(dir)
	initUsageStore(dir)
	t.Cleanup(func() { _ = usageClose() })
	return dir
}

func q1Put(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func q1Bytes(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func q1Unchanged(t *testing.T, files map[string][]byte) {
	t.Helper()
	for path, want := range files {
		if !bytes.Equal(q1Bytes(t, path), want) {
			t.Fatalf("evidence bytes changed: %s", filepath.Base(path))
		}
	}
}

func q1KnownLine(t *testing.T, ts int64) []byte {
	t.Helper()
	b, err := json.Marshal(usageRec{Ts: ts, Model: "known", St: "ok", Known: true, Final: true, P: 7})
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

type q1Expected struct {
	Requests, Failed, Unknown, Rows, Prompt int64
	Pending                                 int
	Warning                                 bool
}

func q1Overview(t *testing.T, want q1Expected) {
	t.Helper()
	w := httptest.NewRecorder()
	handleUsageOverview(w, httptest.NewRequest("GET", "/panel/api/usage/overview?range=all", nil))
	if w.Code != 200 {
		t.Fatalf("overview status=%d", w.Code)
	}
	var got struct {
		Totals struct {
			Requests int64 `json:"requests"`
			Failed   int64 `json:"failed"`
			Unknown  int64 `json:"usage_unknown"`
			Prompt   int64 `json:"prompt"`
		} `json:"totals"`
		Rows        int64 `json:"total_rows"`
		Persistence struct {
			Error           string `json:"error"`
			Pending         int    `json:"pending"`
			Quarantined     int    `json:"quarantined"`
			Durable         bool   `json:"durable"`
			AcceptedDurable bool   `json:"accepted_durable"`
		} `json:"persistence"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Totals.Requests != want.Requests || got.Totals.Failed != want.Failed || got.Totals.Unknown != want.Unknown || got.Totals.Prompt != want.Prompt || got.Rows != want.Rows {
		t.Fatalf("overview inflated/lost usage: totals=%+v rows=%d want=%+v", got.Totals, got.Rows, want)
	}
	p := got.Persistence
	if p.Pending != want.Pending || p.AcceptedDurable != (want.Pending == 0) {
		t.Fatalf("pending/durability mismatch: %+v", p)
	}
	if want.Warning && (p.Error == "" || p.Quarantined == 0 || p.Durable) {
		t.Fatalf("damage warning lost: %+v", p)
	}
	if !want.Warning && (p.Error != "" || p.Quarantined != 0 || !p.Durable) {
		t.Fatalf("valid legacy file marked damaged: %+v", p)
	}
}

func q1ReopenProcesses(t *testing.T, dir string, want q1Expected) {
	t.Helper()
	b, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestUsageQ1FreshProcess$", "--", "q1-reopen", dir, string(b))
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			t.Fatalf("fresh process %d: %v: %s", i+1, err, out)
		}
	}
}

func TestUsageQ1FreshProcess(t *testing.T) {
	n := len(os.Args)
	if n < 4 || os.Args[n-3] != "q1-reopen" {
		t.Skip("helper runs only in a fresh child process")
	}
	dir := os.Args[n-2]
	var want q1Expected
	if err := json.Unmarshal([]byte(os.Args[n-1]), &want); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "usage"))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, entry := range entries {
		path := filepath.Join(dir, "usage", entry.Name())
		files[path] = q1Bytes(t, path)
	}
	initDayStats(dir)
	initUsageStore(dir)
	q1Overview(t, want)
	q1Overview(t, want)
	_ = usageClose()
	q1Unchanged(t, files)
}

func TestUsageQ1OriginalNullRecovery(t *testing.T) {
	dir := q1UsageSetup(t)
	now := time.Now()
	path := usageDayFile(now.In(bjLoc).Format("2006-01-02"))
	original := []byte("null\n")
	q1Put(t, path, original)
	if validUsageFile(original) {
		t.Fatal("null must be invalid for persistence")
	}
	if err := usageWrite(usageRec{Ts: now.Unix(), Model: "accepted", St: "ok", Known: true, Final: true, P: 7}); err != nil {
		t.Fatal(err)
	}
	if usageFlush() == nil {
		t.Fatal("quarantined source warning missing")
	}
	files := map[string][]byte{path: original, path + usageRecoverySuffix: q1Bytes(t, path+usageRecoverySuffix)}
	want := q1Expected{Requests: 1, Rows: 1, Prompt: 7, Warning: true}
	q1Overview(t, want)
	q1Overview(t, want)
	q1Unchanged(t, files)
	_ = usageClose()
	initUsageStore(dir)
	q1Overview(t, want)
	q1ReopenProcesses(t, dir, want)
	q1Unchanged(t, files)
}

func TestUsageQ1InvalidRowsOriginalAndSidecar(t *testing.T) {
	badLines := []struct{ name, text string }{
		{"null", "null"}, {"null-whitespace", " \t null \r"},
		{"syntax", "{\"ts\":"}, {"field-type", `{"ts":1,"p":"wrong"}`},
		{"array", `[]`}, {"string", `"wrong"`}, {"number", `42`},
		{"bool", `true`}, {"blank", ""}, {"whitespace", " \t"},
		{"multiple-json", `{"st":"ok"} {"st":"ok"}`},
	}
	for _, suffix := range []string{"", usageRecoverySuffix} {
		for _, bad := range badLines {
			t.Run(fmt.Sprintf("source%s/%s", suffix, bad.name), func(t *testing.T) {
				dir := q1UsageSetup(t)
				now := time.Now()
				path := usageDayFile(now.In(bjLoc).Format("2006-01-02")) + suffix
				// A valid prefix and a valid legacy row AFTER the bad line must survive.
				legacy := fmt.Sprintf("{\"ts\":%d,\"acct\":0,\"model\":\"legacy\",\"p\":3,\"st\":\"ok\",\"future_field\":true}\n", now.Unix())
				evidence := append(q1KnownLine(t, now.Unix()), []byte(bad.text+"\n"+legacy)...)
				q1Put(t, path, evidence)
				if validUsageFile(evidence) {
					t.Fatal("invalid row accepted by file validation")
				}
				files := map[string][]byte{path: evidence}
				want := q1Expected{Requests: 2, Unknown: 1, Rows: 2, Prompt: 10, Warning: true}
				q1Overview(t, want)
				q1Overview(t, want)
				_ = usageClose()
				initUsageStore(dir)
				q1Overview(t, want)
				q1Unchanged(t, files)
			})
		}
	}
}

func TestUsageQ1DamagedFilesFreshProcesses(t *testing.T) {
	for _, suffix := range []string{"", usageRecoverySuffix} {
		for _, tail := range []string{"null\n", "{\"ts\":"} {
			t.Run(fmt.Sprintf("source%s/tail%q", suffix, tail), func(t *testing.T) {
				dir := q1UsageSetup(t)
				now := time.Now()
				path := usageDayFile(now.In(bjLoc).Format("2006-01-02")) + suffix
				evidence := append(q1KnownLine(t, now.Unix()), []byte(tail)...)
				q1Put(t, path, evidence)
				files := map[string][]byte{path: evidence}
				want := q1Expected{Requests: 1, Rows: 1, Prompt: 7, Warning: true}
				q1Overview(t, want)
				_ = usageClose()
				q1ReopenProcesses(t, dir, want)
				q1Unchanged(t, files)
			})
		}
	}
}

func TestUsageQ1LegacyJSONLCompatibility(t *testing.T) {
	dir := q1UsageSetup(t)
	now := time.Now()
	path := usageDayFile(now.In(bjLoc).Format("2006-01-02"))
	// Fields added after the original JSONL format remain optional. Unknown
	// fields and CRLF also retain encoding/json and Scanner compatibility.
	legacy := fmt.Sprintf("{\"ts\":%d,\"acct\":0,\"model\":\"legacy\",\"p\":3,\"st\":\"ok\",\"future_field\":true}\r\n", now.Unix())
	aggregate := fmt.Sprintf("{\"ts\":%d,\"model\":\"(历史汇总)\",\"p\":11,\"cnt\":3,\"st\":\"ok\"}\n", now.Unix())
	failed := fmt.Sprintf("{\"ts\":%d,\"model\":\"real-failure\",\"st\":\"error\",\"usage_known\":true}\n", now.Unix())
	evidence := []byte(legacy + aggregate + failed)
	if !validUsageFile(evidence) {
		t.Fatal("legacy JSONL rejected")
	}
	q1Put(t, path, evidence)
	want := q1Expected{Requests: 5, Failed: 1, Unknown: 4, Rows: 3, Prompt: 14}
	q1Overview(t, want)
	_ = usageClose()
	q1ReopenProcesses(t, dir, want)
	q1Unchanged(t, map[string][]byte{path: evidence})
}
