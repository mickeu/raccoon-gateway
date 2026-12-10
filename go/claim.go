package main

// claim.go — 每日积分领取。
//
// 2026-12-09 起上游把每日赠送从「登录自动发放」改成「手动领取」：
//
//	POST /api/web/points/v2/daily-claim/prepare  {}                       → {claim_token, points}
//	POST /api/web/points/v2/daily-claim          {claim_token, captcha_param} → {granted_points, expire_at}
//
// 第二步要过阿里云验证码 2.0（SceneId 1pkmy0x3，SDK 在网页里跑）。网关先自己对
// 一个账号试一次不带验证码的提交：上游若放行就顺手把其余账号全领了；一旦回
// 「验证失败」，标这天需要人工领，之后不再对每个号发注定失败的请求——18 个号
// 每天各撞一次风控，比每天手点一遍代价大得多。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const pointsV2 = hostRoot + "/api/web/points/v2"

// 领取结局。manual = 需要人工过验证码，网关不代劳。
const (
	claimGranted = "granted"
	claimAlready = "already"
	claimManual  = "manual"
	claimFailed  = "failed"
)

type claimOutcome struct {
	State  string
	Points float64
	Msg    string
}

// 上游业务错误带 code，用来区分「验证码没过」和真故障。
type upstreamBizErr struct {
	Code float64
	Msg  string
}

func (e *upstreamBizErr) Error() string {
	if e.Msg != "" {
		return e.Msg
	}
	return fmt.Sprintf("upstream code %.0f", e.Code)
}

func claimRequest(ctx context.Context, path, token string, payload any) (map[string]any, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, pointsV2+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Origin", hostRoot)
	req.Header.Set("Referer", hostRoot+"/")
	req.Header.Set("User-Agent", loginAgent)
	resp, err := upstreamClient(ctx, 20*time.Second).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if readErr != nil {
		return nil, readErr
	}
	if len(raw) > 1<<20 {
		return nil, fmt.Errorf("claim response too large")
	}
	if resp.StatusCode != 200 {
		// 失败原因写在 body 里（1000201 验证失败 / 100000 缺少验证码），
		// 必须解析出来，否则分不清「要人工验证」和「上游故障」。
		var bad map[string]any
		if json.Unmarshal(raw, &bad) == nil {
			if code := envelopeCode(bad); code != 0 {
				return nil, &upstreamBizErr{Code: code, Msg: envelopeMsg(bad)}
			}
		}
		return nil, fmt.Errorf("claim http %d %s", resp.StatusCode, clip(string(raw), 160))
	}
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	code := envelopeCode(env)
	msg := envelopeMsg(env)
	if code != 0 && code != 200 {
		return nil, &upstreamBizErr{Code: code, Msg: msg}
	}
	data, _ := env["data"].(map[string]any)
	if data == nil {
		// data 为 null 是上游的正常形态（今天没额度/已领），不是解析失败。
		return map[string]any{}, nil
	}
	return data, nil
}

func envelopeCode(env map[string]any) float64 {
	if v, ok := claimNum(env["code"]); ok {
		return v
	}
	if v, ok := env["success"].(bool); ok && !v {
		return -1
	}
	return 0
}

func envelopeMsg(env map[string]any) string {
	for _, k := range []string{"msg", "message", "error"} {
		if s, ok := env[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func claimNum(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		var f float64
		if _, err := fmt.Sscanf(strings.TrimSpace(n), "%g", &f); err == nil {
			return f, true
		}
	}
	return 0, false
}

// captcha 闸门的判定。1000201 = 验证失败；100000 + request_body_error =
// 请求体缺了必填的 captcha_param（实测空串直接被拒）。两者都要人工过验证码。
// 1000202/1000208（验证服务不可用、系统繁忙）是临时故障，不能锁死整天。
func isCaptchaGate(err error) bool {
	if biz, ok := err.(*upstreamBizErr); ok && (biz.Code == 1000201 || biz.Code == 100000) {
		return true
	}
	msg := err.Error()
	for _, s := range []string{"重新验证", "验证失败", "captcha"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// 上游偶发故障（1000202 等）落到通用失败，下一轮会重试。

// claimDaily 领一个账号当天的每日积分。captcha 固定传空串：
// 上游若要求验证就会落到 manual，不再重试。
func claimDaily(ctx context.Context, token string) claimOutcome {
	prep, err := claimRequest(ctx, "/daily-claim/prepare", token, struct{}{})
	if err != nil {
		if isCaptchaGate(err) {
			return claimOutcome{State: claimManual, Msg: clip(err.Error(), 120)}
		}
		return claimOutcome{State: claimFailed, Msg: clip("prepare: "+err.Error(), 120)}
	}
	claimToken, _ := prep["claim_token"].(string)
	if claimToken == "" {
		// 今天已经领过（或本就没有可领额度）。
		return claimOutcome{State: claimAlready}
	}
	pending, _ := claimNum(prep["points"])
	res, err := claimRequest(ctx, "/daily-claim", token, map[string]any{
		"claim_token":   claimToken,
		"captcha_param": "",
	})
	if err != nil {
		if isCaptchaGate(err) {
			return claimOutcome{State: claimManual, Points: pending, Msg: clip(err.Error(), 120)}
		}
		return claimOutcome{State: claimFailed, Points: pending, Msg: clip("claim: "+err.Error(), 120)}
	}
	granted, ok := claimNum(res["granted_points"])
	if !ok {
		return claimOutcome{State: claimFailed, Points: pending, Msg: "claim: 缺少 granted_points"}
	}
	if granted <= 0 {
		// 成功但没给分，按「今天没额度」处理，别在面板上写成已领。
		return claimOutcome{State: claimAlready}
	}
	return claimOutcome{State: claimGranted, Points: granted}
}
