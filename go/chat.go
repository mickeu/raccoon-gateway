package main

// chat.go — /v1/chat/completions 透传：模型映射、账号重试、流式转发。

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	llmBase     = hostRoot + "/api/web/llm/v2"
	chatTimeout = 180 * time.Second
	upstreamUA  = "okhttp/4.12.0"
	maxBodySize = 32 << 20
)

type modelInfo struct{ ID, Name string }

var fallbackModels = []modelInfo{
	{"raccoon-8c4485", "Raccoon-Work"},
	{"raccoon-chat-ml-5-5", "Raccoon Chat (默认)"},
	{"raccoon-19b265", "Raccoon-Work-260817-A"},
	{"raccoon-405a1c", "Raccoon-Work-260817-B"},
	{"sn-sensenova-6-8-flash-lite", "SenseNova 6.8 Flash Lite"},
	{"sn-glm-5-3-flash", "GLM-5.3 Flash"},
}

// normalize 把模型名压成小写字母数字（对齐上游 map_model 的判定方式）。
func normalize(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func mapModel(m string) string {
	k := normalize(m)
	if k == "" {
		return "raccoon-chat-ml-5-5"
	}
	if strings.Contains(k, "glm") {
		return "sn-glm-5-3-flash"
	}
	if strings.Contains(k, "raccoon") || strings.Contains(k, "office") {
		for _, it := range fallbackModels {
			if strings.EqualFold(it.ID, m) {
				return it.ID
			}
		}
		if k == "officeraccoondefault" {
			return "raccoon-chat-ml-5-5"
		}
	}
	return m
}

// rewriteModel 只替换 model 字段，其余请求体原样保留。
func rewriteModel(body []byte, model string) ([]byte, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, fmt.Errorf("JSON body must be an object")
	}
	mb, _ := json.Marshal(model)
	obj["model"] = mb
	return json.Marshal(obj)
}

func handleChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": map[string]string{"message": "method not allowed"}})
		return
	}
	ctx := r.Context()
	p := pool
	if rt := runtimeFromContext(ctx); rt != nil {
		p = rt.pool
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBodySize+1))
	if len(raw) > maxBodySize {
		writeJSON(w, 413, map[string]any{"error": "request body too large"})
		return
	}
	if err != nil || len(raw) == 0 {
		writeJSON(w, 400, map[string]any{"error": map[string]string{"message": "invalid json body"}})
		return
	}
	var probe struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
		N      int    `json:"n"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		writeJSON(w, 400, map[string]any{"error": map[string]string{"message": "invalid json body"}})
		return
	}
	if p == nil || p.count() == 0 {
		writeJSON(w, 500, map[string]any{"error": map[string]string{"message": "no accounts configured"}})
		return
	}
	model := mapModel(probe.Model)
	body, err := rewriteModel(raw, model)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": map[string]string{"message": "invalid json body"}})
		return
	}

	dayAddReq()
	started := time.Now()
	recorded := false
	selected := ""
	// Every admitted chat produces exactly one final record, even cancellation
	// before selection, authentication, connection or retry admission.
	defer func() {
		if recorded {
			return
		}
		code, note := 502, "request failed before response"
		if ctx.Err() != nil {
			code, note = 499, "客户端断开"
		}
		st.add(reqRec{At: time.Now().Unix(), Model: model, Code: code, Stream: probe.Stream, Note: note})
		usageWrite(usageRec{Ts: time.Now().Unix(), Acct: -1, AcctID: selected, Model: model, Lat: time.Since(started).Milliseconds(), St: "error"})
	}()
	attempts := getCfg().MaxAttempts
	if attempts < 1 {
		attempts = 1
	}
	lastErr := "未知错误"
	tried := make(map[string]bool)
	for attempt := 0; attempt < attempts; attempt++ {
		if ctx.Err() != nil {
			return
		}
		tok, phone, err := p.pickOne(ctx, tried)
		if err != nil {
			lastErr = err.Error()
			break
		}
		selected = accountID(phone)
		if ctx.Err() != nil {
			return
		}
		t0 := time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, llmBase+"/chat/completions", bytes.NewReader(body))
		if err != nil {
			lastErr = err.Error()
			break
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		if probe.Stream {
			req.Header.Set("Accept", "text/event-stream")
		} else {
			req.Header.Set("Accept", "application/json")
		}
		req.Header.Set("User-Agent", upstreamUA)

		cli := upstreamClient(ctx, chatTimeout)
		resp, err := cli.Do(req)
		ttfb := time.Since(t0).Milliseconds()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			lastErr = fmt.Sprintf("%s -> %s", maskPhone(phone), trimStr(err.Error(), 100))
			p.markFail(phone, err.Error())
			logf("chat 失败 %s", lastErr)
			continue
		}
		if ctx.Err() != nil {
			resp.Body.Close()
			return
		}
		if resp.StatusCode != 200 {
			detail, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if ctx.Err() != nil {
				return
			}
			lastErr = fmt.Sprintf("%s -> HTTP %d %s", maskPhone(phone), resp.StatusCode, trimStr(string(detail), 100))
			p.markFail(phone, lastErr)
			if resp.StatusCode == 401 || resp.StatusCode == 403 {
				p.invalidate(phone)
			}
			st.add(reqRec{At: time.Now().Unix(), Model: model, Account: maskPhone(phone),
				Code: resp.StatusCode, MS: time.Since(t0).Milliseconds(), TTFB: ttfb,
				Stream: probe.Stream, Note: trimStr(string(detail), 80)})
			logf("chat 失败 %s", lastErr)
			// 账号问题/限流/上游 5xx 换号重试，其他错误直接回给客户端。
			if resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 429 || resp.StatusCode >= 500 {
				continue
			}
			recorded = true
			usageWrite(usageRec{Ts: time.Now().Unix(), Acct: -1, AcctID: accountID(phone), Model: model, St: "error"})
			writeJSON(w, resp.StatusCode, map[string]any{"error": map[string]string{"message": trimStr(string(detail), 400)}})
			return
		}

		p.markOK(phone)
		t0 = time.Now()
		var code int
		var note string
		u := &usageAcc{expected: probe.N}
		if probe.Stream {
			code, note = relayStream(w, r, resp, u)
		} else {
			code, note = relayBuffered(w, r, resp, u)
		}
		st.add(reqRec{At: time.Now().Unix(), Model: model, Account: maskPhone(phone),
			Code: code, MS: time.Since(t0).Milliseconds(), TTFB: ttfb,
			Stream: probe.Stream, Note: note})
		stStr := "ok"
		if code != 200 {
			stStr = "error"
		}
		rec := usageRec{Ts: time.Now().Unix(), Acct: -1, AcctID: accountID(phone), Known: u.seen && u.final, Final: u.seen && u.final, Partial: u.seen && !u.final, Model: model, Lat: time.Since(t0).Milliseconds(), TTFB: ttfb, St: stStr}
		if u.seen && u.final {
			rec.P, rec.C, rec.Ca = u.p, u.c, u.ca
			dayAddTokens(u.p + u.c)
		} else if u.seen {
			rec.PartialP, rec.PartialC, rec.PartialCa = u.p, u.c, u.ca
		}
		recorded = true
		usageWrite(rec)
		logf("chat ok %s %s ttfb=%dms", maskPhone(phone), model, ttfb)
		return
	}

	if ctx.Err() != nil {
		return
	}
	recorded = true
	st.add(reqRec{At: time.Now().Unix(), Model: model, Code: 502, Stream: probe.Stream, Note: lastErr})
	usageWrite(usageRec{Ts: time.Now().Unix(), Acct: -1, Model: model, St: "error"})
	logf("chat 全部失败：%s", lastErr)
	writeJSON(w, 502, map[string]any{"error": map[string]string{
		"message": "上游不可用：" + lastErr, "type": "upstream_error",
	}})
}

// usageAcc 收集一次请求的用量，由 relay* 填，chat 落盘。
type usageAcc struct {
	p, c, ca int64
	seen     bool
	final    bool
	expected int
}

// feed 从一段响应文本里抽 usage；SSE 会在最后一条里带最终值，取最后一个即可。
func (u *usageAcc) feed(text string) {
	if u == nil || !strings.Contains(text, `"usage"`) {
		return
	}
	if p, c, ca, ok := parseUsageFromJSON(text); ok {
		u.p, u.c, u.ca, u.seen = p, c, ca, true
	}
}

// relayStream forwards wire bytes unchanged and parses only dispatched SSE
// events. Reads use the upstream client/context budget; write deadlines exist
// only during actual downstream writes and flushes, not upstream idle periods.
func relayStream(w http.ResponseWriter, r *http.Request, resp *http.Response, u *usageAcc) (int, string) {
	ctx := r.Context()
	defer resp.Body.Close()
	ctl := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	if ctx.Err() != nil {
		return 499, "客户端断开"
	}
	_ = ctl.SetWriteDeadline(time.Now().Add(30 * time.Second))
	w.WriteHeader(200)
	if err := ctl.Flush(); err != nil && err != http.ErrNotSupported {
		return 499, "客户端断开"
	}
	_ = ctl.SetWriteDeadline(time.Time{})
	br := bufio.NewReaderSize(resp.Body, 64<<10)
	var data []string
	size := 0
	choices := map[int]bool{}
	done := false
	usageCurrent := false
	expected := u.expected
	if expected < 1 {
		expected = 1
	}
	complete := func() bool {
		if done {
			return true
		}
		for idx := 0; idx < expected; idx++ {
			if !choices[idx] {
				return false
			}
		}
		return true
	}
	dispatch := func() error {
		if len(data) == 0 {
			return nil
		}
		text := strings.Join(data, "\n")
		data = nil
		size = 0
		if text == "[DONE]" {
			done = true
			return nil
		}
		var event struct {
			Choices []struct {
				Index  *int    `json:"index"`
				Finish *string `json:"finish_reason"`
			} `json:"choices"`
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal([]byte(text), &event); err != nil {
			return fmt.Errorf("invalid SSE JSON event")
		}
		if len(event.Error) > 0 && string(event.Error) != "null" {
			return fmt.Errorf("upstream SSE error")
		}
		eventIndices := map[int]bool{}
		for _, ch := range event.Choices {
			idx := 0
			if ch.Index != nil {
				idx = *ch.Index
			} else if expected != 1 || len(event.Choices) != 1 {
				return fmt.Errorf("missing choice index")
			}
			if idx < 0 || idx >= expected || eventIndices[idx] {
				return fmt.Errorf("invalid or duplicate choice index")
			}
			eventIndices[idx] = true
			finished := ch.Finish != nil && *ch.Finish != ""
			if previous, exists := choices[idx]; exists && previous && !finished {
				return fmt.Errorf("choice resumed after finish")
			}
			choices[idx] = finished
		}
		// A prior running cumulative usage is not final if generation continued.
		if len(event.Choices) > 0 {
			usageCurrent = false
		}
		var rawEvent map[string]json.RawMessage
		_ = json.Unmarshal([]byte(text), &rawEvent)
		if raw, exists := rawEvent["usage"]; exists && string(raw) != "null" {
			if _, _, _, ok := parseUsageFromJSON(text); ok {
				u.feed(text)
				usageCurrent = true
			} else {
				usageCurrent = false
			}
		}
		return nil
	}
	for {
		if ctx.Err() != nil {
			return 499, "客户端断开"
		}
		line, err := readSSELine(br, 1<<20)
		if len(line) > 0 {
			if ctx.Err() != nil {
				return 499, "客户端断开"
			}
			_ = ctl.SetWriteDeadline(time.Now().Add(30 * time.Second))
			n, werr := w.Write(line)
			if werr != nil || n != len(line) {
				return 499, "客户端断开"
			}
			if err := ctl.Flush(); err != nil && err != http.ErrNotSupported {
				return 499, "客户端断开"
			}
			_ = ctl.SetWriteDeadline(time.Time{})
			// EOF without a blank line does not dispatch an incomplete event.
			text := strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r")
			if text == "" {
				if e := dispatch(); e != nil {
					return 502, e.Error()
				}
				if done {
					u.final = u.seen && usageCurrent
					return 200, "done"
				}
			} else if !strings.HasPrefix(text, ":") {
				name, value, hasColon := strings.Cut(text, ":")
				if !hasColon {
					value = ""
				}
				if strings.HasPrefix(value, " ") {
					value = value[1:]
				}
				if name == "data" {
					size += len(value) + 1
					if size > 1<<20 {
						return 502, "SSE event too large"
					}
					data = append(data, value)
				}
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return 499, "客户端断开"
			}
			if err == io.EOF && len(data) == 0 && complete() {
				u.final = u.seen && usageCurrent
				return 200, "finished"
			}
			if err == io.EOF {
				return 502, "上游流截断"
			}
			return 502, trimStr("流中断: "+err.Error(), 80)
		}
	}
}

// relayBuffered 一次性回传，保留上游 content-type。
func relayBuffered(w http.ResponseWriter, r *http.Request, resp *http.Response, u *usageAcc) (int, string) {
	defer resp.Body.Close()
	ctx := r.Context()
	if ctx.Err() != nil {
		return 499, "客户端断开"
	}
	ctl := http.NewResponseController(w)
	_ = ctl.SetWriteDeadline(time.Time{})
	// Error replies also start a new write budget after the body read.
	writeFailure := func() {
		_ = ctl.SetWriteDeadline(time.Now().Add(30 * time.Second))
		writeJSON(w, 502, map[string]any{"error": map[string]string{"message": "upstream read failed"}})
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (16<<20)+1))
	if err != nil {
		if ctx.Err() != nil {
			return 499, "客户端断开"
		}
		writeFailure()
		return 502, "读取失败"
	}
	if len(raw) > 16<<20 || !json.Valid(raw) {
		writeFailure()
		return 502, "读取失败"
	}
	if ctx.Err() != nil {
		return 499, "客户端断开"
	}
	u.feed(string(raw))
	u.final = u.seen
	_ = ctl.SetWriteDeadline(time.Now().Add(30 * time.Second))
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/json; charset=utf-8"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(200)
	if n, err := w.Write(raw); err != nil || n != len(raw) {
		return 499, "客户端断开"
	}
	if err := ctl.Flush(); err != nil && err != http.ErrNotSupported {
		return 499, "客户端断开"
	}
	return 200, trimStr(extractModelNote(raw), 60)
}

func extractModelNote(raw []byte) string {
	var v struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(raw, &v) == nil && v.Model != "" {
		return v.Model
	}
	return "ok"
}

// Bounded line reader avoids unbounded allocation on a no-newline upstream.
func readSSELine(br *bufio.Reader, max int) ([]byte, error) {
	var line []byte
	for {
		part, err := br.ReadSlice('\n')
		if len(line)+len(part) > max {
			return nil, fmt.Errorf("SSE line too large")
		}
		line = append(line, part...)
		if err != bufio.ErrBufferFull {
			return line, err
		}
	}
}
