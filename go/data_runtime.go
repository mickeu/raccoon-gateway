package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Called only while the lifecycle barrier excludes every old writer/handler.
func initRuntimeData(dir string) {
	dataDir = dir
	pool = newPool(dir)
	ckMu.Lock()
	ckLast = checkinRecord{}
	ckMu.Unlock()
	loadCheckin()
	creditMu.Lock()
	creditCache, creditAt, creditPer = dayCredit{}, time.Time{}, nil
	creditNeedsRefresh = false
	creditLast = map[string]creditAccount{}
	creditSnapOnce = sync.Once{}
	creditMu.Unlock()
	atomic.StoreInt32(&creditRefreshing, 0)
	initDayStats(dir)
	initUsageStore(dir)
	loadCatalogCache()
}

func dataMaintenance(ctx context.Context) {
	for waitContext(ctx, 3*time.Second) {
		usageFlush()
		dayFlush()
	}
}

// main must invoke this only after admission is sealed and all writers joined.
// 顺序：先刷盘让查询可见，再关文件释放 FD 并封死后续写入。
func closeRuntimeData() error {
	// One final attempt, then seal. Failure keeps retryable data in this process.
	return errors.Join(usageClose(), dayClose())
}

func requirePost(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodPost {
		return true
	}
	w.Header().Set("Allow", "POST")
	writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
	return false
}

// Reject explicit business failures, malformed JSON and unknown response shapes.
// A successful setting_info response must carry a non-null data object.
func validateCheckinResponse(raw []byte) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return err
	}
	if obj == nil {
		return &strErr{"empty setting_info response"}
	}
	if b, ok := obj["success"]; ok && string(b) != "true" {
		return &strErr{"setting_info rejected"}
	}
	if b, ok := obj["code"]; ok && string(b) != "0" && string(b) != "200" && string(b) != "\"0\"" {
		return &strErr{"setting_info business error"}
	}
	if b, ok := obj["error"]; ok && string(b) != "null" && string(b) != "\"\"" {
		return &strErr{"setting_info business error"}
	}
	var data map[string]json.RawMessage
	if json.Unmarshal(obj["data"], &data) != nil || data == nil {
		return &strErr{"setting_info missing data"}
	}
	return nil
}
