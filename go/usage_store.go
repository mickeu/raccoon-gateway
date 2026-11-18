package main

// usage_store.go — 按次用量记录，本地网页面板的唯一数据源。
//
// 之前只有 stats_day.go 的「当天累计」两个数字，凑不出「24 小时 / 3 天 / 7 天 /
// 30 天 / 全部历史」这些区间，也出不了模型分布与分桶时序。这里改成按次落盘：
// data/usage/YYYY-MM-DD.jsonl，一行一条请求，查询时读取已提交文件及失败尾队列。
// 用 JSONL 而不是 SQLite：设备上只有标准库，CGO sqlite 交叉编译麻烦，且量级
// 每天几千条，纯文本完全够。

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type usageRec struct {
	PartialP  int64   `json:"partial_prompt,omitempty"`
	PartialC  int64   `json:"partial_completion,omitempty"`
	PartialCa int64   `json:"partial_cached,omitempty"`
	Ts        int64   `json:"ts"`
	Acct      int     `json:"acct,omitempty"`    // 旧格式账号下标；仅兼容展示，不能映射新账号
	AcctID    string  `json:"acct_id,omitempty"` // 新格式稳定账号 ID
	Model     string  `json:"model"`
	P         int64   `json:"p"` // prompt tokens
	C         int64   `json:"c"` // completion tokens
	Ca        int64   `json:"ca"`
	Cost      float64 `json:"cost"`
	Lat       int64   `json:"lat"`
	TTFB      int64   `json:"ttfb"`
	Known     bool    `json:"usage_known"`
	Final     bool    `json:"usage_final"`
	Partial   bool    `json:"usage_partial"`
	St        string  `json:"st"`            // ok / error
	Cnt       int64   `json:"cnt,omitempty"` // 汇总条目的请求数；单条明细留空=1
}

// calls 返回这条记录代表的请求数（明细为 1，汇总条目为 Cnt）。
func (r usageRec) calls() int64 {
	if r.Cnt > 1 {
		return r.Cnt
	}
	return 1
}

// Pending entries survive Close and reinitialization in this process. Their absolute
// destination never changes with the runtime directory. No crash durability is
// promised while the disk rejects writes. The queue has count AND byte limits.
type pendingUsage struct {
	path string
	rec  usageRec
	line []byte
}

const usageQueueLimit = 4096
const usageQueueBytes = 8 << 20

// A single failed destination must leave capacity for unrelated dates/directories.
const usageFileQueueLimit = 512
const usageFileQueueBytes = 2 << 20

// A damaged source is never rewritten. New rows commit to its recovery sidecar;
// both are read after restart, while the original evidence remains visible.
const usageRecoverySuffix = ".recovery"

var usageQuarantined = map[string]error{}

// Transient I/O failures belong to their actual source (including sidecars).
// Unrelated flushes cannot clear them; only a complete successful read can.
var usageSourceErrors = map[string]error{}
var usageOpen = func(path string) (io.ReadCloser, error) { return os.Open(path) }

func usageSourceResultLocked(path string, err error) {
	if err == nil {
		delete(usageSourceErrors, path)
	} else if !os.IsNotExist(err) {
		usageSourceErrors[path] = fmt.Errorf("usage source unreadable: %s: %w", path, err)
		usageFailureLocked(usageSourceErrors[path])
	}
}

func usageReadFileLocked(path string) ([]byte, error) {
	f, err := usageOpen(path)
	if err != nil {
		usageSourceResultLocked(path, err)
		return nil, err
	}
	b, err := io.ReadAll(f)
	err = errors.Join(err, f.Close())
	usageSourceResultLocked(path, err)
	return b, err
}

// Directory availability is independent of accepted-row durability and damaged
// files. Only a successful enumeration clears this transient read error.
var usageDirErr error
var usageReadDir = os.ReadDir

func usageReadDirLocked() []os.DirEntry {
	ents, err := usageReadDir(usageDir)
	usageDirErr = err
	if err != nil {
		usageFailureLocked(err)
	}
	return ents
}

var (
	usageMu                      sync.Mutex
	usageDir                     string
	usageErr                     error
	usageClosed                  bool
	usagePending                 []pendingUsage
	usagePendingBytes            int
	usageFailures, usageRejected uint64
)

func initUsageStore(dir string) {
	usageMu.Lock()
	_ = flushUsageLocked()
	usageClosed = false
	nextDir := filepath.Join(dir, "usage")
	if usageDir != nextDir {
		usageSourceErrors = map[string]error{}
	}
	usageDir = nextDir
	usageQuarantined = map[string]error{}
	if err := os.MkdirAll(usageDir, 0700); err != nil {
		usageErr = err
	}
	ents := usageReadDirLocked()
	for _, ent := range ents {
		if strings.HasSuffix(strings.TrimSuffix(ent.Name(), usageRecoverySuffix), ".jsonl") {
			path := filepath.Join(usageDir, ent.Name())
			if b, err := usageReadFileLocked(path); err == nil && !validUsageFile(b) {
				usageQuarantined[path] = fmt.Errorf("damaged usage source retained: %s", path)
			}
		}
	}
	usageMu.Unlock()
	seedTodayFromDayStats()
	usagePrune(60)
}

// seedTodayFromDayStats 从 stats_day.json 的当天累计补一条汇总记录。
//
// 按次存储是后加的：今天早先的流量只留在「当天累计」里，不补的话面板
// 「今天」会显示 0（明明跑了几百次）。只在当天文件不存在时补一次，避免重复。
func seedTodayFromDayStats() {
	reqs, toks := daySnapshot()
	if reqs == 0 && toks == 0 {
		return
	}
	day := bjNow().Format("2006-01-02")
	usageMu.Lock()
	for _, q := range usagePending {
		if q.path == usageDayFile(day) {
			usageMu.Unlock()
			return
		}
	}
	usageMu.Unlock()
	if _, err := os.Stat(usageDayFile(day)); err == nil {
		return // 已有当天明细，说明存储一直在跑，不补
	}
	usageWrite(usageRec{
		Ts: time.Now().Unix(), Acct: -1, Model: "(历史汇总)",
		P: toks, Cnt: int64(reqs), St: "ok",
	})
	usageFlush()
	logf("用量补种：%s 存量 %d 次 / %d token", day, reqs, toks)
}

func usageDayFile(day string) string {
	return filepath.Join(usageDir, day+".jsonl")
}

func usageFailureLocked(err error) error {
	if err != nil {
		usageErr = err
		usageFailures++
		logf("usage persistence failed: %v", err)
	}
	return err
}

// Validation and queries share the same row contract. Decode through a pointer
// so JSON null cannot become a zero-value request; keep legacy optional fields.
func decodeUsageRecord(b []byte) (*usageRec, error) {
	var r *usageRec
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	if r == nil {
		return nil, errors.New("null usage record")
	}
	return r, nil
}

// Atomic replacement means failed/short writes never become visible prefixes.
// A retry starts from the last committed file, so it cannot duplicate a suffix.
func validUsageFile(b []byte) bool {
	if len(b) > 0 && b[len(b)-1] != '\n' {
		return false
	}
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		if _, err := decodeUsageRecord(sc.Bytes()); err != nil {
			return false
		}
	}
	return sc.Err() == nil
}

func flushUsageLocked() error {
	paths := map[string]bool{}
	for _, q := range usagePending {
		paths[q.path] = true
	}
	var errs []error
	if usageDirErr != nil {
		errs = append(errs, usageDirErr)
	}
	for path := range paths {
		old, err := usageReadFileLocked(path)
		if err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
			continue
		}
		target := path
		if !validUsageFile(old) {
			usageQuarantined[path] = fmt.Errorf("damaged usage source retained: %s; new rows in recovery sidecar", path)
			target += usageRecoverySuffix
			old, err = usageReadFileLocked(target)
			if err != nil && !os.IsNotExist(err) {
				errs = append(errs, err)
				continue
			}
			if !validUsageFile(old) {
				errs = append(errs, fmt.Errorf("damaged usage recovery retained: %s", target))
				continue
			}
		}
		var batch []byte
		for _, q := range usagePending {
			if q.path == path {
				batch = append(batch, q.line...)
			}
		}
		if err := atomicWrite(target, append(old, batch...)); err != nil {
			errs = append(errs, err)
			continue
		}
		keep := usagePending[:0]
		for _, q := range usagePending {
			if q.path == path {
				usagePendingBytes -= len(q.line)
			} else {
				keep = append(keep, q)
			}
		}
		for i := len(keep); i < len(usagePending); i++ {
			usagePending[i] = pendingUsage{}
		}
		usagePending = keep
	}
	// Quarantine is an explicit persistent warning, even when accepted new rows
	// are durable. Never claim the damaged original has been repaired.
	for _, err := range usageQuarantined {
		errs = append(errs, err)
	}
	for _, err := range usageSourceErrors {
		errs = append(errs, err)
	}
	usageErr = errors.Join(errs...)
	if usageErr != nil {
		return usageFailureLocked(usageErr)
	}
	return nil
}

// nil means accepted, not durable. Flush/Close is the durability acknowledgement.
func usageWrite(r usageRec) error {
	usageMu.Lock()
	defer usageMu.Unlock()
	if usageDir == "" || usageClosed {
		usageRejected++
		return usageFailureLocked(errors.New("usage store closed"))
	}
	b, err := json.Marshal(r)
	if err != nil {
		usageRejected++
		return usageFailureLocked(err)
	}
	b = append(b, '\n')
	if len(b) >= 1<<20 {
		usageRejected++
		return usageFailureLocked(errors.New("usage record too large"))
	}
	day := time.Unix(r.Ts, 0).In(bjLoc).Format("2006-01-02")
	path := usageDayFile(day)
	fileFull := func() bool {
		n, size := 0, len(b)
		for _, q := range usagePending {
			if q.path == path {
				n++
				size += len(q.line)
			}
		}
		return n >= usageFileQueueLimit || size > usageFileQueueBytes
	}
	if len(usagePending) >= usageQueueLimit || usagePendingBytes+len(b) > usageQueueBytes || fileFull() {
		_ = flushUsageLocked()
	}
	if fileFull() {
		usageRejected++
		return usageFailureLocked(errors.New("usage destination recovery queue full; record rejected"))
	}
	if len(usagePending) >= usageQueueLimit || usagePendingBytes+len(b) > usageQueueBytes {
		usageRejected++
		return usageFailureLocked(errors.New("usage recovery queue full; record rejected"))
	}
	usagePending = append(usagePending, pendingUsage{path, r, b})
	usagePendingBytes += len(b)
	if len(usagePending) >= 8 {
		_ = flushUsageLocked()
	}
	return nil
}
func usageFlush() error {
	usageMu.Lock()
	defer usageMu.Unlock()
	return flushUsageLocked()
}
func usageClose() error {
	usageMu.Lock()
	defer usageMu.Unlock()
	usageClosed = true
	return flushUsageLocked()
}
func usagePersistenceStatus() map[string]any {
	usageMu.Lock()
	defer usageMu.Unlock()
	msg := ""
	if usageErr != nil {
		msg = usageErr.Error()
	}
	return map[string]any{"pending": len(usagePending), "pending_bytes": usagePendingBytes,
		"error": msg, "failures": usageFailures, "rejected": usageRejected, "closed": usageClosed,
		"quarantined": len(usageQuarantined), "accepted_durable": len(usagePending) == 0,
		"durable": len(usagePending) == 0 && usageErr == nil}
}

// Read committed data and pending data under one lock: retries cannot double count.
func usageLoadDay(day string) []usageRec {
	usageMu.Lock()
	defer usageMu.Unlock()
	_ = flushUsageLocked()
	path := usageDayFile(day)
	var out []usageRec
	for _, source := range []string{path, path + usageRecoverySuffix} {
		f, err := usageOpen(source)
		if err == nil {
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
			line := 0
			var damage error
			for sc.Scan() {
				line++
				r, err := decodeUsageRecord(sc.Bytes())
				if err != nil {
					if damage == nil {
						damage = fmt.Errorf("damaged usage file retained: %s; invalid line %d: %w", source, line, err)
					}
					continue
				}
				out = append(out, *r)
			}
			// Scanner I/O failures are recoverable source errors, independent of
			// malformed rows already isolated above.
			readErr := errors.Join(sc.Err(), f.Close())
			usageSourceResultLocked(source, readErr)
			if damage != nil {
				// Key by the actual source, including recovery sidecars, so later
				// flushes cannot clear a read-discovered warning without repair.
				usageQuarantined[source] = damage
				usageFailureLocked(damage)
			}
		} else {
			usageSourceResultLocked(source, err)
		}
	}
	for _, q := range usagePending {
		if q.path == path {
			out = append(out, q.rec)
		}
	}
	// Publish recovery (or remaining independent errors) in this same query.
	_ = flushUsageLocked()
	return out
}

// usageDaysSince 返回 since（含）到今天的所有日期字符串，升序。
// since<=0 表示全部历史：扫目录里实际存在的文件。
func usageDaysSince(since int64) []string {
	if since <= 0 {
		usageMu.Lock()
		defer usageMu.Unlock()
		_ = flushUsageLocked()
		ents := usageReadDirLocked()
		_ = flushUsageLocked()
		days := map[string]bool{}
		for _, q := range usagePending {
			if filepath.Dir(q.path) == usageDir {
				days[strings.TrimSuffix(filepath.Base(q.path), ".jsonl")] = true
			}
		}
		var out []string
		for _, e := range ents {
			n := strings.TrimSuffix(e.Name(), usageRecoverySuffix)
			if strings.HasSuffix(n, ".jsonl") {
				days[strings.TrimSuffix(n, ".jsonl")] = true
			}
		}
		for d := range days {
			out = append(out, d)
		}
		sort.Strings(out)
		return out
	}
	var out []string
	t := time.Unix(since, 0).In(bjLoc)
	for {
		day := t.Format("2006-01-02")
		out = append(out, day)
		if day == bjNow().Format("2006-01-02") {
			break
		}
		t = t.AddDate(0, 0, 1)
		if len(out) > 400 { // 兜底
			break
		}
	}
	return out
}

// usageRange 取 since 之后的全部记录（升序）。
func usageRange(since int64) []usageRec {
	var out []usageRec
	for _, d := range usageDaysSince(since) {
		for _, r := range usageLoadDay(d) {
			if since > 0 && r.Ts < since {
				continue
			}
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ts < out[j].Ts })
	return out
}

// usageFirstTs / usageRows 给「全部历史」页脚用。
func usageFirstTs() int64 {
	for _, d := range usageDaysSince(0) {
		if rs := usageLoadDay(d); len(rs) > 0 {
			return rs[0].Ts
		}
	}
	return 0
}

func usageRows() int {
	n := 0
	for _, d := range usageDaysSince(0) {
		n += len(usageLoadDay(d))
	}
	return n
}

func usageDiskKB() int {
	usageMu.Lock()
	defer usageMu.Unlock()
	var total int64
	ents := usageReadDirLocked()
	_ = flushUsageLocked()
	for _, e := range ents {
		if fi, err := e.Info(); err == nil {
			total += fi.Size()
		}
	}
	return int(total / 1024)
}

// parseUsageFromJSON 从响应体里抽 usage 三项。上游 shape：
// {"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3,
//
//	"prompt_tokens_details":{"cached_tokens":0}}}
//
// 返回 ok=false 表示这段里没有 usage 字段。
func parseUsageFromJSON(text string) (p, c, ca int64, ok bool) {
	text = strings.TrimSpace(text)
	text = strings.TrimSpace(strings.TrimPrefix(text, "data:"))
	var obj struct {
		Usage *struct {
			P       *int64 `json:"prompt_tokens"`
			C       *int64 `json:"completion_tokens"`
			Details struct {
				Cached int64 `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if json.Unmarshal([]byte(text), &obj) != nil || obj.Usage == nil || obj.Usage.P == nil || obj.Usage.C == nil {
		return 0, 0, 0, false
	}
	p, c, ca = *obj.Usage.P, *obj.Usage.C, obj.Usage.Details.Cached
	return p, c, ca, p >= 0 && c >= 0 && ca >= 0

}

func findInt(s, key string) int64 {
	i := strings.Index(s, key)
	if i < 0 {
		return 0
	}
	j := i + len(key)
	for j < len(s) && (s[j] == ':' || s[j] == ' ' || s[j] == '"') {
		j++
	}
	k := j
	for k < len(s) && s[k] >= '0' && s[k] <= '9' {
		k++
	}
	if k == j {
		return 0
	}
	n, _ := strconv.ParseInt(s[j:k], 10, 64)
	return n
}

// isAggregate 判断是否为「历史汇总」这种合成条目（不代表真实模型/账号）。
func isAggregate(r usageRec) bool { return r.Cnt > 1 || r.Model == "(历史汇总)" }

// usagePrune 删除超过 maxDays 天的明细文件。启动时跑一次即可。
func usagePrune(maxDays int) {
	if maxDays <= 0 {
		maxDays = 60
	}
	cut := bjNow().AddDate(0, 0, -maxDays).Format("2006-01-02")
	for _, d := range usageDaysSince(0) {
		if d >= cut {
			continue
		}
		usageMu.Lock()
		path := usageDayFile(d)
		_, damaged := usageQuarantined[path]
		_, recoveryErr := os.Stat(path + usageRecoverySuffix)
		pending := false
		for _, q := range usagePending {
			if q.path == path {
				pending = true
				break
			}
		}
		// Retention must not erase forensic evidence or uncommitted destinations.
		_, unreadable := usageSourceErrors[path]
		_, sidecarUnreadable := usageSourceErrors[path+usageRecoverySuffix]
		if !damaged && !unreadable && !sidecarUnreadable && os.IsNotExist(recoveryErr) && !pending {
			if os.Remove(path) == nil {
				logf("用量清理：删除 %s", d)
			}
		}
		usageMu.Unlock()
	}
}
