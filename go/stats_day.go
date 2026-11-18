package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"
)

// 今日请求数与 token 累计；跨天自动归零，只留当天，避免越积越大。
// 内存计数会被进程重启清零（App 重装/被杀/网关重启都很常见），所以按天落盘一份，
// 启动时若文件里的日期就是今天则恢复，避免「今日 Token」看起来永远是 0。
var (
	dayMu    sync.Mutex
	dayStamp string
	dayReq   int
	dayTok   int64

	dayPath  string
	dayDirty bool
	daySaved time.Time
	// 关闭后不再累加、不再写盘：Stop 之后不得再落一份旧数据。
	dayClosed   bool
	dayErr      error
	dayVersion  uint64
	dayRecovery = map[string]dayPending{}
)

type dayPending struct {
	data    []byte
	version uint64
}

var totalTokRe = regexp.MustCompile(`"total_tokens"\s*:\s*([0-9]+)`)

type dayFile struct {
	Date   string `json:"date"`
	Req    int    `json:"req"`
	Tokens int64  `json:"tokens"`
}

// initDayStats 由 main 在数据目录确定后调用，dir 与 accounts.json 同级。
func initDayStats(dir string) {
	dayMu.Lock()
	defer dayMu.Unlock()
	_ = daySaveLocked(true)
	dayPath = filepath.Join(dir, "stats_day.json")
	today := time.Now().In(bjLoc).Format("2006-01-02")
	dayStamp, dayReq, dayTok, dayDirty, daySaved = today, 0, 0, false, time.Time{}
	dayClosed = false
	dayVersion++ // A new directory/day generation cannot acknowledge an older one.
	if pending, ok := dayRecovery[dayPath]; ok {
		var f dayFile
		if json.Unmarshal(pending.data, &f) == nil && f.Date == today {
			dayReq, dayTok, dayDirty = f.Req, f.Tokens, true
			return
		}
		// This file intentionally stores only today. Supersede a prior day's
		// failed snapshot, even when no new requests arrive after reinitialization.
		dayDirty = true
	}
	b, err := os.ReadFile(dayPath)
	if err != nil {
		return
	}
	var f dayFile
	if json.Unmarshal(b, &f) != nil || f.Date != today {
		return
	}
	dayReq, dayTok = f.Req, f.Tokens
}

// daySaveLocked 节流写盘：非强写时最多 3 秒落一次，避免每行 SSE 都写文件。
func daySaveLocked(force bool) error {
	if dayPath != "" && dayDirty && (force || time.Since(daySaved) >= 3*time.Second) {
		b, err := json.Marshal(dayFile{Date: dayStamp, Req: dayReq, Tokens: dayTok})
		if err != nil {
			dayErr = err
			return err
		}
		dayRecovery[dayPath] = dayPending{data: b, version: dayVersion}
	}
	var errs []error
	for path, pending := range dayRecovery {
		if err := atomicWrite(path, pending.data); err != nil {
			errs = append(errs, err)
			continue
		}
		delete(dayRecovery, path)
		if path == dayPath && pending.version == dayVersion {
			dayDirty = false
			daySaved = time.Now()
		}
	}
	dayErr = errors.Join(errs...)
	if dayErr != nil {
		logf("day stats persistence failed: %v", dayErr)
	}
	return dayErr
}

func dayRollLocked() {
	if dayClosed {
		return
	}
	today := time.Now().In(bjLoc).Format("2006-01-02")
	if dayStamp != today {
		dayStamp, dayReq, dayTok = today, 0, 0
		dayVersion++
		dayDirty = true
	}
}

func dayAddReq() {
	dayMu.Lock()
	if dayClosed {
		dayMu.Unlock()
		return
	}
	dayRollLocked()
	dayReq++
	dayVersion++
	dayDirty = true
	daySaveLocked(false)
	dayMu.Unlock()
}

// 从响应片段里取 total_tokens；SSE 会多次出现，取最后一个即最终值。
func dayAddUsage(chunk []byte) {
	if !bytes.Contains(chunk, []byte("total_tokens")) {
		return
	}
	m := totalTokRe.FindAllSubmatch(chunk, -1)
	if len(m) == 0 {
		return
	}
	n, err := strconv.ParseInt(string(m[len(m)-1][1]), 10, 64)
	if err != nil || n <= 0 {
		return
	}
	dayMu.Lock()
	if dayClosed {
		dayMu.Unlock()
		return
	}
	dayRollLocked()
	dayTok += n
	dayVersion++
	dayDirty = true
	daySaveLocked(false)
	dayMu.Unlock()
}

func dayFlush() error {
	dayMu.Lock()
	defer dayMu.Unlock()
	dayRollLocked()
	return daySaveLocked(true)
}

// dayClose 是最终关闭：强写一次并封盘，之后任何累加与写盘都被忽略。
// 必须在所有写入方 join 之后调用。
func dayClose() error {
	dayMu.Lock()
	defer dayMu.Unlock()
	dayClosed = true
	return daySaveLocked(true)
}

func daySnapshot() (int, int64) {
	dayMu.Lock()
	defer dayMu.Unlock()
	dayRollLocked()
	return dayReq, dayTok
}

func dayAddTokens(n int64) {
	if n < 0 {
		return
	}
	dayMu.Lock()
	defer dayMu.Unlock()
	if dayClosed {
		return
	}
	dayRollLocked()
	dayTok += n
	dayVersion++
	dayDirty = true
	daySaveLocked(false)
}
