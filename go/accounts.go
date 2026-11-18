package main

// accounts.go — 账号池：AES 加密登录、token 缓存/刷新、轮询取号、冷却、余额查询。

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	hostRoot   = "https://xiaohuanxiong.com"
	authBase   = hostRoot + "/api/web/auth/v1"
	pointsBase = hostRoot + "/api/web/points/v1"
	officeBase = hostRoot + "/api/web/office/v3"

	// 上游用固定 passphrase 做 AES-128-CFB，输出 base64(iv||ciphertext)。
	aesSecret  = "senseraccoon2023"
	tokenTTL   = 6 * time.Hour
	loginAgent = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148"

	coolBase = time.Minute
	coolMax  = 10 * time.Minute
)

type tokenRec struct {
	Phone   string `json:"phone"`
	Access  string `json:"access"`
	Refresh string `json:"refresh"`
	At      int64  `json:"at"`
	Exp     int64  `json:"exp"`
}

type acctState struct {
	CoolUntil int64   `json:"cool_until"`
	Fails     int     `json:"fails"`
	LastErr   string  `json:"last_error"`
	LastUsed  int64   `json:"last_used"`
	OK        int64   `json:"ok"`
	Fail      int64   `json:"fail"`
	Points    float64 `json:"points"`
	PointsAt  int64   `json:"points_at"`
}

// Account 是面板要用的账号快照。
type Account struct {
	Phone    string
	Masked   string
	Cooling  bool
	CoolIn   int64
	Disabled bool
	Reason   string
	Points   float64
	LastErr  string
	LastUsed int64
	OK       int64
	Fail     int64
}

// authMutex preserves the edit/authentication barrier while letting canceled
// request waiters leave immediately, without waiting for an unrelated login.
type authMutex struct {
	once sync.Once
	gate chan struct{}
}

func (m *authMutex) init()   { m.once.Do(func() { m.gate = make(chan struct{}, 1) }) }
func (m *authMutex) Lock()   { m.init(); m.gate <- struct{}{} }
func (m *authMutex) Unlock() { <-m.gate }
func (m *authMutex) lockContext(ctx context.Context) error {
	m.init()
	select {
	case m.gate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			m.Unlock()
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type Pool struct {
	mu        sync.Mutex
	authMu    authMutex
	balanceMu sync.Mutex
	phones    []string
	password  string
	nation    string
	tokens    map[string]*tokenRec
	state     map[string]*acctState
	dir       string
	idx       int
	version   uint64
}

func newPool(dir string) *Pool {
	p := &Pool{tokens: map[string]*tokenRec{}, state: map[string]*acctState{}, dir: dir}
	p.load()
	return p
}

func (p *Pool) load() {
	p.mu.Lock()
	defer p.mu.Unlock()
	// accounts.json 兼容两种形状：{"phones":[…]} 与 {"accounts":[{"phone":…}]}。
	if b, err := os.ReadFile(filepath.Join(p.dir, "accounts.json")); err == nil {
		if a, err := parseAccounts(b); err == nil {
			p.phones, p.password, p.nation = a.Phones, a.Password, a.Nation
		} else {
			logf("accounts load: %v", err)
		}
	}
	if p.nation == "" {
		p.nation = "86"
	}
	if b, err := os.ReadFile(filepath.Join(p.dir, "tokens.json")); err == nil {
		var t map[string]*tokenRec
		if json.Unmarshal(b, &t) == nil && t != nil {
			p.tokens = t
		}
	}
	if b, err := os.ReadFile(filepath.Join(p.dir, "state.json")); err == nil {
		var s map[string]*acctState
		if json.Unmarshal(b, &s) == nil && s != nil {
			p.state = s
		}
	}
}

func (p *Pool) saveLocked(name string, v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return
	}
	path := filepath.Join(p.dir, name)
	if err := atomicWrite(path, b); err != nil {
		logf("account persistence %s failed", name)
	}
}

func (p *Pool) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.phones)
}

func (p *Pool) phonesSnapshot() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.phones...)
}

func (p *Pool) stateOf(phone string) *acctState {
	if s := p.state[phone]; s != nil {
		return s
	}
	s := &acctState{}
	p.state[phone] = s
	return s
}

// ---- 登录 / token ----

func encryptField(plain string) (string, error) {
	block, err := aes.NewCipher([]byte(aesSecret))
	if err != nil {
		return "", err
	}
	iv := make([]byte, aes.BlockSize)
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	ct := make([]byte, len(plain))
	cipher.NewCFBEncrypter(block, iv).XORKeyStream(ct, []byte(plain))
	return base64.StdEncoding.EncodeToString(append(iv, ct...)), nil
}

func (p *Pool) token(ctx context.Context, phone string) (string, error) {
	if err := p.authMu.lockContext(ctx); err != nil {
		return "", err
	}
	defer p.authMu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	p.mu.Lock()
	rec := p.tokens[phone]
	present := p.phonePresentLocked(phone)
	p.mu.Unlock()
	if !present {
		return "", errors.New("account removed")
	}
	if rec != nil && rec.Access != "" && rec.Exp > time.Now().Unix()+120 {
		return rec.Access, nil
	}
	if rec != nil && rec.Refresh != "" {
		if tok, err := p.refresh(ctx, phone, rec.Refresh); err == nil {
			return tok, nil
		} else if ctx.Err() != nil {
			return "", ctx.Err()
		}
	}
	return p.login(ctx, phone)
}

func (p *Pool) postAuth(ctx context.Context, path string, payload any) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, authBase+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", loginAgent)
	cli := upstreamClient(ctx, 25*time.Second)
	resp, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if readErr != nil {
		return nil, readErr
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s http %d: %s", path, resp.StatusCode, clip(string(raw), 160))
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%s parse: %s", path, clip(string(raw), 160))
	}
	return out, nil
}

func dataString(j map[string]any, key string) string {
	d, ok := j["data"].(map[string]any)
	if !ok {
		return ""
	}
	s, _ := d[key].(string)
	return s
}

func (p *Pool) login(ctx context.Context, phone string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	p.mu.Lock()
	password := p.password
	nation := p.nation
	p.mu.Unlock()
	if password == "" {
		return "", errors.New("accounts.json 未配置 password")
	}
	encPhone, err := encryptField(phone)
	if err != nil {
		return "", err
	}
	encPwd, err := encryptField(password)
	if err != nil {
		return "", err
	}
	j, err := p.postAuth(ctx, "/login_with_password", map[string]string{
		"nation_code": nation,
		"phone":       encPhone,
		"password":    encPwd,
	})
	if err != nil {
		return "", err
	}
	access := dataString(j, "access_token")
	if access == "" {
		msg := firstNonEmpty(str(j["message"]), str(j["msg"]))
		return "", fmt.Errorf("登录失败 %s: %s", maskPhone(phone), clip(msg, 120))
	}
	rec := &tokenRec{
		Phone:   phone,
		Access:  access,
		Refresh: dataString(j, "refresh_token"),
		At:      time.Now().Unix(),
		Exp:     time.Now().Add(tokenTTL).Unix(),
	}
	p.mu.Lock()
	p.tokens[phone] = rec
	p.saveLocked("tokens.json", p.tokens)
	s := p.stateOf(phone)
	s.LastErr = ""
	s.Fails = 0
	s.CoolUntil = 0
	p.saveLocked("state.json", p.state)
	p.mu.Unlock()
	logf("[account] %s 登录成功", maskPhone(phone))
	return access, nil
}

func (p *Pool) refresh(ctx context.Context, phone, refreshToken string) (string, error) {
	j, err := p.postAuth(ctx, "/refresh", map[string]string{"refresh_token": refreshToken})
	if err != nil {
		return "", err
	}
	access := dataString(j, "access_token")
	if access == "" {
		return "", errors.New("refresh 未返回 access_token")
	}
	nrt := firstNonEmpty(dataString(j, "refresh_token"), refreshToken)
	p.mu.Lock()
	p.tokens[phone] = &tokenRec{
		Phone: phone, Access: access, Refresh: nrt,
		At: time.Now().Unix(), Exp: time.Now().Add(tokenTTL).Unix(),
	}
	p.saveLocked("tokens.json", p.tokens)
	p.mu.Unlock()
	logf("[account] %s token 已刷新", maskPhone(phone))
	return access, nil
}

func (p *Pool) invalidate(phone string) {
	p.mu.Lock()
	delete(p.tokens, phone)
	p.saveLocked("tokens.json", p.tokens)
	p.mu.Unlock()
}

// ---- 取号 / 冷却 ----

func (p *Pool) markOK(phone string) {
	p.mu.Lock()
	if !p.phonePresentLocked(phone) {
		p.mu.Unlock()
		return
	}
	s := p.stateOf(phone)
	s.OK++
	s.Fails = 0
	s.CoolUntil = 0
	s.LastErr = ""
	s.LastUsed = time.Now().Unix()
	p.saveLocked("state.json", p.state)
	p.mu.Unlock()
}

func (p *Pool) markFail(phone, msg string) {
	p.mu.Lock()
	if !p.phonePresentLocked(phone) {
		p.mu.Unlock()
		return
	}
	s := p.stateOf(phone)
	s.Fail++
	s.Fails++
	s.LastErr = clip(msg, 160)
	backoff := coolBase * time.Duration(1<<uint(minInt(s.Fails-1, 4)))
	if backoff > coolMax {
		backoff = coolMax
	}
	s.CoolUntil = time.Now().Add(backoff).Unix()
	p.saveLocked("state.json", p.state)
	p.mu.Unlock()
}

// pickOne uses request-local stable IDs, independent of the advancing pool index.
// Authentication attempts are also excluded for the remainder of this request.
func (p *Pool) pickOne(ctx context.Context, tried map[string]bool) (token, phone string, err error) {
	p.mu.Lock()
	n := len(p.phones)
	if n == 0 {
		p.mu.Unlock()
		return "", "", errors.New("账号池为空（accounts.json 未配置）")
	}
	start := p.idx
	p.idx = (p.idx + 1) % n
	phones := append([]string(nil), p.phones...)
	p.mu.Unlock()

	now := time.Now().Unix()
	var lastErr string
	for i := 0; i < n; i++ {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		ph := phones[(start+i)%n]
		if tried[accountID(ph)] {
			continue
		}
		p.mu.Lock()
		s := p.stateOf(ph)
		cooling := s.CoolUntil > now
		p.mu.Unlock()
		if cooling {
			lastErr = fmt.Sprintf("%s 冷却中", maskPhone(ph))
			continue
		}
		if tried != nil {
			tried[accountID(ph)] = true
		}
		tok, e := p.token(ctx, ph)
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		if e != nil {
			p.markFail(ph, e.Error())
			lastErr = e.Error()
			continue
		}
		return tok, ph, nil
	}
	if lastErr == "" {
		lastErr = "无可用账号"
	}
	return "", "", errors.New(lastErr)
}

// ---- 余额 ----

func (p *Pool) refreshBalances(ctx context.Context) {
	if !p.balanceMu.TryLock() {
		return
	}
	defer p.balanceMu.Unlock()
	p.mu.Lock()
	phones := append([]string(nil), p.phones...)
	p.mu.Unlock()
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for _, ph := range phones {
		wg.Add(1)
		go func(phone string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			tok, err := p.token(ctx, phone)
			if err != nil {
				return
			}
			pts, err := fetchBalance(ctx, tok)
			if err != nil {
				return
			}
			p.mu.Lock()
			if !p.phonePresentLocked(phone) {
				p.mu.Unlock()
				return
			}
			s := p.stateOf(phone)
			s.Points = pts
			s.PointsAt = time.Now().Unix()
			p.saveLocked("state.json", p.state)
			p.mu.Unlock()
		}(ph)
	}
	wg.Wait()
}

func fetchBalance(ctx context.Context, token string) (float64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pointsBase+"/balance", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", loginAgent)
	cli := upstreamClient(ctx, 15*time.Second)
	resp, err := cli.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if readErr != nil {
		return 0, readErr
	}
	if len(raw) > 1<<20 {
		return 0, errors.New("balance response too large")
	}
	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("balance http %d", resp.StatusCode)
	}
	var envelope map[string]any
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return 0, err
	}
	if err := creditResponseStatus(envelope); err != nil {
		return 0, err
	}
	var out struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return 0, err
	}
	for _, k := range []string{"available_points", "points", "balance", "total"} {
		if v, ok := out.Data[k]; ok {
			return creditNumber(v)
		}
	}
	return 0, errors.New("balance 无积分字段")
}

func toFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case json.Number:
		f, _ := x.Float64()
		return f
	case string:
		var f float64
		fmt.Sscanf(x, "%f", &f)
		return f
	}
	return 0
}

// accounts 返回面板用的账号快照与本轮统计。
func (p *Pool) accounts() ([]Account, int, int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now().Unix()
	out := make([]Account, 0, len(p.phones))
	healthy, cooling, disabled := 0, 0, 0
	for _, ph := range p.phones {
		s := p.stateOf(ph)
		a := Account{
			Phone: ph, Masked: maskPhone(ph),
			Points: s.Points, LastErr: s.LastErr, LastUsed: s.LastUsed,
			OK: s.OK, Fail: s.Fail,
		}
		if s.CoolUntil > now {
			a.Cooling = true
			a.CoolIn = s.CoolUntil - now
			cooling++
		}
		// 连续失败 4 次以上视为停用（需要人工看日志）。
		if s.Fails >= 4 && !a.Cooling {
			a.Disabled = true
			a.Reason = s.LastErr
			disabled++
		}
		if !a.Cooling && !a.Disabled {
			healthy++
		}
		out = append(out, a)
	}
	return out, healthy, cooling, disabled
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func maskPhone(s string) string {
	if len(s) <= 7 {
		return s
	}
	return s[:3] + "****" + s[len(s)-4:]
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// accountsPath 账号文件路径（面板导入用）。
func (p *Pool) accountsPath() string { return filepath.Join(p.dir, "accounts.json") }

// accountID is independent of pool order. Legacy usage indices are never guessed.
func accountID(phone string) string {
	sum := sha256.Sum256([]byte("raccoon-account-v1:" + phone))
	return fmt.Sprintf("a_%x", sum[:16])
}

// Hooks are replaced only by offline tests; all production commits use OS files.
type atomicFile interface {
	Name() string
	Chmod(os.FileMode) error
	Write([]byte) (int, error)
	Sync() error
	Close() error
}

var atomicCreate = func(dir, pattern string) (atomicFile, error) { return os.CreateTemp(dir, pattern) }
var atomicRename = os.Rename

// atomicWrite publishes a complete file only after successful write, sync and close.
func atomicWrite(path string, b []byte) error {
	return atomicWriteChecked(path, b, nil)
}
func atomicWriteChecked(path string, b []byte, check func() error) error {
	f, err := atomicCreate(filepath.Dir(path), ".raccoon-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = f.Chmod(0o600); err == nil {
		var n int
		n, err = f.Write(b)
		if err == nil && n != len(b) {
			err = io.ErrShortWrite
		}
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if check != nil {
		if err := check(); err != nil {
			return err
		}
	}
	return atomicRename(tmp, path)
}

type accountsCandidate struct {
	Phones           []string
	Password, Nation string
	Raw              []byte
}

func parseAccounts(raw []byte) (accountsCandidate, error) {
	var out accountsCandidate
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return out, errors.New("accounts must be a JSON object")
	}
	if b, exists := obj["phones"]; exists {
		if string(bytes.TrimSpace(b)) == "null" || json.Unmarshal(b, &out.Phones) != nil {
			return out, errors.New("phones must be an array of strings")
		}
	} else if b, exists := obj["accounts"]; exists {
		var legacy []struct {
			Phone string `json:"phone"`
		}
		if string(bytes.TrimSpace(b)) == "null" || json.Unmarshal(b, &legacy) != nil {
			return out, errors.New("accounts must be an array")
		}
		out.Phones = make([]string, 0, len(legacy))
		for _, a := range legacy {
			out.Phones = append(out.Phones, a.Phone)
		}
	} else {
		return out, errors.New("phones or accounts is required")
	}
	seen := map[string]bool{}
	for _, ph := range out.Phones {
		if ph == "" || strings.TrimSpace(ph) != ph || seen[ph] {
			return out, errors.New("empty, padded or duplicate account")
		}
		seen[ph] = true
	}
	var nationCode string
	for key, dst := range map[string]*string{"password": &out.Password, "nation": &out.Nation, "nation_code": &nationCode} {
		if b, ok := obj[key]; ok {
			b = bytes.TrimSpace(b)
			if len(b) == 0 || b[0] != '"' || json.Unmarshal(b, dst) != nil {
				return out, fmt.Errorf("%s must be a string", key)
			}
		}
	}
	if out.Nation == "" {
		out.Nation = nationCode
	}
	if out.Nation == "" {
		out.Nation = "86"
	}
	// Presence of phones is authoritative, including an explicit empty array.
	delete(obj, "accounts")
	obj["phones"], _ = json.Marshal(out.Phones)
	out.Raw, _ = json.MarshalIndent(obj, "", "  ")
	return out, nil
}

// setAccounts validates before a single locked disk/memory transaction.
func (p *Pool) setAccounts(raw []byte) error { return p.setAccountsVersion(raw, "") }
func (p *Pool) setAccountsVersion(raw []byte, expected string) error {
	c, err := parseAccounts(raw)
	if err != nil {
		return err
	}
	p.authMu.Lock()
	defer p.authMu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	old, err := os.ReadFile(p.accountsPath())
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if expected != "" && expected != accountRevision(old) {
		return errors.New("account revision conflict")
	}
	if err := os.MkdirAll(p.dir, 0o700); err != nil {
		return err
	}
	if err := atomicWrite(p.accountsPath(), c.Raw); err != nil {
		return err
	}
	p.phones, p.password, p.nation, p.idx = c.Phones, c.Password, c.Nation, 0
	p.version++
	creditMu.Lock()
	creditCache.Known = false
	creditCache.Fields = creditFields{}
	creditCache.Stale = true
	creditCache.Errors = []string{"account configuration changed; refresh required"}
	creditAt = time.Time{}
	creditNeedsRefresh = true
	creditPer = nil
	creditMu.Unlock()
	for ph := range p.tokens {
		if p.phonePresentLocked(ph) == false {
			delete(p.tokens, ph)
		}
	}
	for ph := range p.state {
		if p.phonePresentLocked(ph) == false {
			delete(p.state, ph)
		}
	}
	return nil
}
func (p *Pool) phonePresentLocked(ph string) bool {
	for _, x := range p.phones {
		if x == ph {
			return true
		}
	}
	return false
}
func accountRevision(b []byte) string { s := sha256.Sum256(b); return fmt.Sprintf("\"%x\"", s[:]) }

// handlePanelAccounts 读取/写入账号池文件。
func handlePanelAccounts(w http.ResponseWriter, r *http.Request) {
	if pool == nil {
		writeJSON(w, 503, map[string]any{"ok": false, "error": "网关未启动"})
		return
	}
	if r.Method == http.MethodGet {
		pool.mu.Lock()
		b, err := os.ReadFile(pool.accountsPath())
		n := len(pool.phones)
		pool.mu.Unlock()
		if err != nil {
			writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		w.Header().Set("ETag", accountRevision(b))
		writeJSON(w, 200, map[string]any{"ok": true, "raw": string(b), "accounts": n, "revision": accountRevision(b)})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		if err == nil {
			err = errors.New("account payload too large")
		}
		writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	c, err := parseAccounts(raw)
	if err != nil || len(raw) > 1<<20 {
		if err == nil {
			err = errors.New("account payload too large")
		}
		writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := pool.setAccountsVersion(raw, r.Header.Get("If-Match")); err != nil {
		code := 500
		if err.Error() == "account revision conflict" {
			code = 409
		}
		writeJSON(w, code, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	pool.refreshInvalidCredit(r.Context())
	writeJSON(w, 200, map[string]any{"ok": true, "accounts": len(c.Phones), "revision": accountRevision(c.Raw)})
}

// phoneIndex 返回手机号掩码对应的账号下标；找不到返回 -1。
func (p *Pool) phoneIndex(phone string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, ph := range p.phones {
		if ph == phone {
			return i
		}
	}
	return -1
}

func (p *Pool) revision() uint64 { p.mu.Lock(); defer p.mu.Unlock(); return p.version }
