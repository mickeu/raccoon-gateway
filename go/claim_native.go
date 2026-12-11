package main

// claim_native.go — 把需要过验证码的领取交给宿主 App 的 WKWebView。
//
// 为什么不在 Go 里做：领取要的 captcha_param 由阿里云验证码 2.0 的网页 SDK
// 签发，必须在真实浏览器上下文里跑。宿主 App 里已经有 WebKit，让它在
// xiaohuanxiong.com 的页面里跑官方页面自己的领取按钮，验证码就走无感通过。
//
// 两个进程之间用文件交接，避免给 Go 内核加 cgo 回调：
//   claim_queue.json     Go 写入任务，宿主读
//   claim_results.json   宿主写回结果，Go 读后删除
import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type claimTask struct {
	ID    string `json:"id"`
	Phone string `json:"phone"`
	Token string `json:"token"`
	At    string `json:"at"`
}

type claimResult struct {
	ID     string  `json:"id"`
	State  string  `json:"state"` // granted / manual / failed
	Points float64 `json:"points"`
	Msg    string  `json:"msg"`
	At     string  `json:"at"`
}

func claimQueuePath() string   { return filepath.Join(dataDir, "claim_queue.json") }
func claimResultsPath() string { return filepath.Join(dataDir, "claim_results.json") }

// 宿主是否接了这个活：App 启动时会写 claim_worker 标记，linux 侧编译时不存在。
func nativeClaimAvailable() bool {
	if _, err := os.Stat(filepath.Join(dataDir, "claim_worker")); err == nil {
		return true
	}
	return false
}

func readClaimTasks() []claimTask {
	b, err := os.ReadFile(claimQueuePath())
	if err != nil {
		return nil
	}
	var out []claimTask
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

func enqueueClaimTask(t claimTask) error {
	tasks := readClaimTasks()
	for i := range tasks {
		if tasks[i].ID == t.ID {
			tasks[i] = t
			b, _ := json.MarshalIndent(tasks, "", "  ")
			return atomicWrite(claimQueuePath(), b)
		}
	}
	tasks = append(tasks, t)
	b, err := json.MarshalIndent(tasks, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(claimQueuePath(), b)
}

// 宿主处理完会删队列文件；这里只负责读结果并清掉。
func takeClaimResults() []claimResult {
	b, err := os.ReadFile(claimResultsPath())
	if err != nil {
		return nil
	}
	var out []claimResult
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	_ = os.Remove(claimResultsPath())
	return out
}

// nativeClaim 把领取交给宿主 WebView 并等结果。超时按失败处理：
// 宁可当天回到「人工领取」，也不要把签到循环卡死。
func nativeClaim(ctx context.Context, id, phone, token string) (claimOutcome, bool) {
	if !nativeClaimAvailable() {
		return claimOutcome{}, false
	}
	if err := enqueueClaimTask(claimTask{ID: id, Phone: phone, Token: token, At: bjNow().Format("15:04:05")}); err != nil {
		return claimOutcome{State: claimFailed, Msg: "enqueue: " + clip(err.Error(), 80)}, true
	}
	logf("领取 %s 交给 WebView 过验证码", maskPhone(phone))
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return claimOutcome{State: claimFailed, Msg: "cancelled"}, true
		case <-time.After(2 * time.Second):
		}
		for _, r := range takeClaimResults() {
			if r.ID != id {
				continue
			}
			state := r.State
			switch state {
			case claimGranted, claimManual, claimFailed:
			default:
				state = claimFailed
			}
			return claimOutcome{State: state, Points: r.Points, Msg: clip(r.Msg, 120)}, true
		}
	}
	return claimOutcome{State: claimFailed, Msg: fmt.Sprintf("WebView 超时（%s）", clip(phone, 6))}, true
}

// 宿主领取器的版本号（写在 claim_worker 里）；变了就把当天旧结论作废。
func claimWorkerMarker() string {
	b, err := os.ReadFile(filepath.Join(dataDir, "claim_worker"))
	if err != nil {
		return ""
	}
	return string(b)
}
