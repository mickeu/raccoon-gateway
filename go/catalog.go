package main

// 上游模型目录：/v1/models 与 App 的「模型」弹窗都从这里取，
// 保证倍率、可见性跟网页端一致，而不是写死一份 fallback。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type catalogModel struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Mult    float64 `json:"mult"`    // billing_effective_multiplier，实际扣倍率
	Base    float64 `json:"base"`    // billing_multiplier，原价倍率
	Status  string  `json:"status"`  // billing_status：normal / discount / ...
	Visible bool    `json:"visible"` // 网页端是否展示
	Level   int     `json:"level"`   // ability_level
}

var (
	catMu    sync.Mutex
	catCache []catalogModel
	catAt    time.Time
	catErr   string
)

const catTTL = 6 * time.Hour

func catPath() string { return filepath.Join(dataDir, "catalog.json") }

type catFile struct {
	Models []catalogModel `json:"models"`
	At     int64          `json:"at"`
}

// loadCatalogCache 启动时先读落盘缓存，避免首屏空白。
func loadCatalogCache() {
	catMu.Lock()
	catCache, catAt, catErr = nil, time.Time{}, ""
	catMu.Unlock()
	b, err := os.ReadFile(catPath())
	if err != nil {
		return
	}
	var f catFile
	if json.Unmarshal(b, &f) != nil || len(f.Models) == 0 {
		return
	}
	catMu.Lock()
	catCache = f.Models
	if f.At > 0 {
		catAt = time.Unix(f.At, 0)
	}
	catMu.Unlock()
}

func saveCatalogCache(dir string, ms []catalogModel) {
	b, err := json.Marshal(catFile{Models: ms, At: time.Now().Unix()})
	if err != nil {
		return
	}
	path := filepath.Join(dir, "catalog.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		logf("目录缓存写入失败：%v", err)
	} else if err := os.Rename(tmp, path); err != nil {
		logf("目录缓存替换失败：%v", err)
	}
}

// parseCatalog 把上游 categories[].models[] 拍平成一张表。
// 同名模型在多个分类里出现时保留第一条（上游就是这么给的）。
func parseCatalog(raw []byte) []catalogModel {
	var wrap struct {
		Data struct {
			Categories []struct {
				Name   string `json:"name"`
				Models []struct {
					Name        string          `json:"name"`
					ModelName   string          `json:"model_name"`
					DisplayName string          `json:"displayName"`
					Description string          `json:"description"`
					Visible     *bool           `json:"visible"`
					Mult        json.RawMessage `json:"billing_multiplier"`
					Eff         json.RawMessage `json:"billing_effective_multiplier"`
					Status      string          `json:"billing_status"`
					Level       int             `json:"ability_level"`
				} `json:"models"`
			} `json:"categories"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return nil
	}
	seen := map[string]bool{}
	out := make([]catalogModel, 0, 16)
	for _, cat := range wrap.Data.Categories {
		for _, m := range cat.Models {
			id := strings.TrimSpace(m.Name)
			if id == "" {
				id = strings.TrimSpace(m.ModelName)
			}
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			name := m.DisplayName
			if name == "" {
				name = m.Description
			}
			if name == "" {
				name = id
			}
			if len([]rune(name)) > 64 {
				name = string([]rune(name)[:64])
			}
			eff := numOr(m.Eff, 1)
			base := numOr(m.Mult, eff)
			vis := true
			if m.Visible != nil {
				vis = *m.Visible
			}
			_ = vis // 可见性只记录不筛选：面板与上游网页展示同一批模型
			out = append(out, catalogModel{
				ID: id, Name: name, Mult: eff, Base: base,
				Status: m.Status, Visible: vis, Level: m.Level,
			})
		}
	}
	// 可见的排前面，再按魔改倍数升序，方便 UI 直接展示。
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Visible != out[j].Visible {
			return out[i].Visible
		}
		return out[i].Mult < out[j].Mult
	})
	return out
}

func numOr(raw json.RawMessage, def float64) float64 {
	if len(raw) == 0 {
		return def
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil && f >= 0 { // 0 是合法的限免倍率
		return f
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if v, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil && v >= 0 {
			return v
		}
	}
	return def
}

// refreshCatalog 拉一次上游目录；失败保留旧缓存，并把错误暴露到 /panel/api/models。
func refreshCatalog(ctx context.Context, rt *serviceRuntime, ownerPool *Pool, dir string) ([]catalogModel, error) {
	if ctx.Err() != nil {
		return catalogSnapshot(), ctx.Err()
	}
	token, _, err := ownerPool.pickOne(ctx, nil)
	if err != nil {
		rt.catalogError(ctx, err)
		return catalogSnapshot(), err
	}
	body, err := creditGet(ctx, llmBase+"/model_catalog", token)
	if err != nil {
		rt.catalogError(ctx, err)
		return catalogSnapshot(), err
	}
	if ctx.Err() != nil {
		return catalogSnapshot(), ctx.Err()
	}
	ms := parseCatalog(body)
	if len(ms) == 0 {
		err = fmt.Errorf("目录为空")
		rt.catalogError(ctx, err)
		return catalogSnapshot(), err
	}
	// Memory publication is ordered against seal under short locks only.
	// A disk write accepted before seal may finish after cancellation; it uses
	// the captured directory and Stop joins it before opening the next runtime.
	rt.mu.Lock()
	if rt.sealed || ctx.Err() != nil {
		rt.mu.Unlock()
		return catalogSnapshot(), context.Canceled
	}
	catMu.Lock()
	catCache, catAt, catErr = ms, time.Now(), ""
	catMu.Unlock()
	rt.mu.Unlock()
	saveCatalogCache(dir, ms)
	return ms, nil
}

func (rt *serviceRuntime) catalogError(ctx context.Context, err error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.sealed || ctx.Err() != nil {
		return
	}
	catMu.Lock()
	catErr = err.Error()
	catMu.Unlock()
}

func catalogSnapshot() []catalogModel {
	catMu.Lock()
	defer catMu.Unlock()
	if len(catCache) == 0 {
		return nil
	}
	out := make([]catalogModel, len(catCache))
	copy(out, catCache)
	return out
}

// catalogModels uses only the caller's generation for admission. Once admitted,
// refresh uses the root context and can outlive the triggering HTTP request.
func catalogModels(ctx context.Context, force bool) []catalogModel {
	if ctx == nil || ctx.Err() != nil || runtimeFromContext(ctx) == nil {
		return catalogSnapshotOrFallback()
	}
	catMu.Lock()
	fresh := len(catCache) > 0 && time.Since(catAt) < catTTL
	catMu.Unlock()
	if !force && fresh {
		return catalogSnapshotOrFallback()
	}
	done, ok := kickCatalogRefresh(ctx)
	if force && ok {
		timer := time.NewTimer(800 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-done:
		case <-ctx.Done():
		case <-timer.C:
		}
	}
	return catalogSnapshotOrFallback()
}

// Concurrent force callers share the same generation-owned completion signal.
// A rejected admission always releases its slot. Never borrow serviceContext.
func kickCatalogRefresh(ctx context.Context) (<-chan struct{}, bool) {
	rt := runtimeFromContext(ctx)
	if rt == nil || ctx.Err() != nil || rt.ctx.Err() != nil {
		return nil, false
	}
	rt.catalogMu.Lock()
	defer rt.catalogMu.Unlock()
	if rt.catalogDone != nil {
		return rt.catalogDone, true
	}
	done := make(chan struct{})
	rt.catalogDone = done
	ownerPool, dir := rt.pool, rt.dir
	ok := startTask(ctx, func(root context.Context) {
		defer func() {
			rt.catalogMu.Lock()
			rt.catalogDone = nil
			close(done)
			rt.catalogMu.Unlock()
		}()
		_, _ = refreshCatalog(root, rt, ownerPool, dir)
	})
	if !ok {
		rt.catalogDone = nil
		close(done)
	}
	return done, ok
}

func catalogSnapshotOrFallback() []catalogModel {
	if ms := catalogSnapshot(); len(ms) > 0 {
		return ms
	}
	// 上游拿不到时才退回写死的那几条，保证 /v1/models 不空。
	out := make([]catalogModel, 0, len(fallbackModels))
	for _, m := range fallbackModels {
		out = append(out, catalogModel{ID: m.ID, Name: m.Name, Mult: 1, Base: 1, Visible: true})
	}
	return out
}

func catalogError() string {
	catMu.Lock()
	defer catMu.Unlock()
	return catErr
}
