package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type webTestEnv struct {
	t       *testing.T
	srv     *httptest.Server
	client  *http.Client
	server  *webServer
	dir     string
	cfgPath string
}

func newWebTestEnv(t *testing.T, cfg map[string]any) *webTestEnv {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dir, "state.json")
	credits := 3116.17
	st := State{
		Accounts: map[string]AccountState{
			"A": {Status: "claimed", Message: "每天领 100 Credits +100 Credits", CreditsAfter: &credits, Time: "2026-12-29T10:20:30"},
		},
		Runs: []RunSummary{{
			Time: "2026-12-29T10:20:30", Claimed: 1, Already: 1, Failed: 0,
			Results: []RunResult{{Name: "A", Status: "claimed", Message: "ok"}},
		}},
		LastRun: &RunSummary{Time: "2026-12-29T10:20:30", Claimed: 1, Already: 1, Failed: 0},
	}
	if err := saveState(statePath, st); err != nil {
		t.Fatal(err)
	}
	authPath := filepath.Join(dir, "web-auth.json")
	auth := &authConfig{Username: "admin"}
	if err := setAuthPassword(auth, "test-password-123", 1000); err != nil {
		t.Fatal(err)
	}
	if err := saveAuthConfig(authPath, auth); err != nil {
		t.Fatal(err)
	}
	assets, err := fs.Sub(webFiles, "web")
	if err != nil {
		t.Fatal(err)
	}
	logDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logDir, "checkin-202612.log"), []byte("line-one\nline-two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := &webServer{
		configPath: cfgPath,
		statePath:  statePath,
		authPath:   authPath,
		logDir:     logDir,
		assets:     assets,
		auth:       auth,
		throttle:   newLoginThrottle(),
		flows:      map[string]*deviceFlow{},
	}
	srv := httptest.NewServer(ws.routes())
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	t.Cleanup(srv.Close)
	return &webTestEnv{t: t, srv: srv, client: client, server: ws, dir: dir, cfgPath: cfgPath}
}

func (e *webTestEnv) do(method, path string, body any, mutate bool) (int, map[string]any, *http.Response) {
	e.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, reader)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if mutate {
		req.Header.Set("X-Requested-With", "qoder-web")
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var data map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&data)
	return resp.StatusCode, data, resp
}

func (e *webTestEnv) login(password string) (int, map[string]any) {
	code, data, _ := e.do(http.MethodPost, "/api/login", map[string]any{"password": password}, true)
	return code, data
}

func baseWebConfig() map[string]any {
	return map[string]any{
		"accounts": []any{
			map[string]any{"name": "A", "enabled": true, "token": "dt-secret-aaaaaaaaaaaa", "userId": "user-a", "machineId": "11111111-1111-4111-8111-111111111111"},
			map[string]any{"name": "B", "enabled": false, "token": "dt-secret-bbbbbbbbbbbb"},
		},
		"notify":   map[string]any{"enabled": false, "type": "serverchan", "sendKey": "SCT-secret"},
		"schedule": map[string]any{"time": "10:08"},
	}
}

func TestWebAuthSessionAndOverview(t *testing.T) {
	env := newWebTestEnv(t, baseWebConfig())

	// 未登录访问被拒绝
	code, _, _ := env.do(http.MethodGet, "/api/overview", nil, false)
	if code != http.StatusUnauthorized {
		t.Fatalf("overview without login: %d", code)
	}
	// 静态页面 + 安全头
	code, _, resp := env.do(http.MethodGet, "/", nil, false)
	if code != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("index/security headers missing: %d %v", code, resp.Header)
	}
	// session 初始未登录
	code, data, _ := env.do(http.MethodGet, "/api/session", nil, false)
	if code != 200 || data["authenticated"] != false {
		t.Fatalf("session before login: %d %v", code, data)
	}
	// 错密码
	code, _ = env.login("wrong-password")
	if code != http.StatusUnauthorized {
		t.Fatalf("wrong password should be 401, got %d", code)
	}
	// 缺 CSRF 头被拒绝
	code, _, _ = env.do(http.MethodPost, "/api/login", map[string]any{"password": "test-password-123"}, false)
	if code != http.StatusForbidden {
		t.Fatalf("missing CSRF header should be 403, got %d", code)
	}
	// 登录成功
	code, _ = env.login("test-password-123")
	if code != http.StatusOK {
		t.Fatalf("login failed: %d", code)
	}
	code, data, _ = env.do(http.MethodGet, "/api/session", nil, false)
	if code != 200 || data["authenticated"] != true {
		t.Fatalf("session after login: %d %v", code, data)
	}
	// overview 脱敏
	code, _, resp = env.do(http.MethodGet, "/api/overview", nil, false)
	if code != 200 {
		t.Fatalf("overview: %d", code)
	}
	body := new(bytes.Buffer)
	// re-request to capture body text for leak check
	req, _ := http.NewRequest(http.MethodGet, env.srv.URL+"/api/overview", nil)
	r2, err := env.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = body.ReadFrom(r2.Body)
	r2.Body.Close()
	raw := body.String()
	if strings.Contains(raw, "dt-secret-aaaaaaaaaaaa") || strings.Contains(raw, "SCT-secret") {
		t.Fatalf("overview leaked full secret: %s", raw)
	}
	var ov apiOverview
	if err := json.Unmarshal([]byte(raw), &ov); err != nil {
		t.Fatal(err)
	}
	if len(ov.Accounts) != 2 || !ov.Accounts[0].HasToken || ov.Accounts[0].TokenMasked == "" || !ov.Accounts[0].Enabled {
		t.Fatalf("unexpected accounts: %+v", ov.Accounts)
	}
	if !ov.Notify.Fields["sendKey"].Set || ov.Notify.Fields["webhook"].Set {
		t.Fatalf("unexpected notify fields: %+v", ov.Notify.Fields)
	}
	if ov.Schedule.Time != "10:08" || ov.Schedule.NextRun == "" {
		t.Fatalf("unexpected schedule: %+v", ov.Schedule)
	}
	if len(ov.Runs) != 1 || ov.LastRun == nil {
		t.Fatalf("runs missing: %+v", ov.Runs)
	}
	// 未登录带 cookie 失效? 后续测试
}

func TestWebAccountsAndSettings(t *testing.T) {
	env := newWebTestEnv(t, baseWebConfig())
	if code, _ := env.login("test-password-123"); code != 200 {
		t.Fatalf("login: %d", code)
	}
	// 新增
	code, data, _ := env.do(http.MethodPost, "/api/accounts", map[string]any{
		"name": "Manual", "token": "dt-manual-token", "enabled": true, "machineId": "22222222-2222-4222-8222-222222222222",
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("add account: %d %v", code, data)
	}
	// 空 token 被拒
	code, _, _ = env.do(http.MethodPost, "/api/accounts", map[string]any{"name": "Bad", "token": ""}, true)
	if code != http.StatusBadRequest {
		t.Fatalf("empty token should 400, got %d", code)
	}
	// 部分更新（仅 enabled），不能动 token
	code, _, _ = env.do(http.MethodPut, "/api/accounts/0", map[string]any{"enabled": false}, true)
	if code != http.StatusOK {
		t.Fatalf("toggle account: %d", code)
	}
	cfg, err := loadConfigForLogin(env.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	accs := cfg.accounts()
	if len(accs) != 3 {
		t.Fatalf("expected 3 accounts, got %d", len(accs))
	}
	if strField(accs[0], "token") != "dt-secret-aaaaaaaaaaaa" || boolField(accs[0], "enabled", true) {
		t.Fatalf("partial update broke account: %+v", accs[0])
	}
	// 编辑名称 + 清除 machineId + 换 token
	code, _, _ = env.do(http.MethodPut, "/api/accounts/2", map[string]any{
		"name": "Manual2", "token": "dt-manual-new", "machineId": "", "machineCode": "code-1", "enabled": true,
	}, true)
	if code != http.StatusOK {
		t.Fatalf("edit account: %d", code)
	}
	cfg, _ = loadConfigForLogin(env.cfgPath)
	acc := cfg.accounts()[2]
	if strField(acc, "name") != "Manual2" || strField(acc, "token") != "dt-manual-new" ||
		strField(acc, "machineId") != "" || strField(acc, "machineCode") != "code-1" {
		t.Fatalf("edit account mismatch: %+v", acc)
	}
	// 删除第三个
	code, _, _ = env.do(http.MethodDelete, "/api/accounts/2", nil, true)
	if code != http.StatusOK {
		t.Fatalf("delete account: %d", code)
	}
	cfg, _ = loadConfigForLogin(env.cfgPath)
	if len(cfg.accounts()) != 2 {
		t.Fatalf("expected 2 accounts after delete")
	}

	// 设置: 非法时间
	code, _, _ = env.do(http.MethodPut, "/api/settings", map[string]any{
		"scheduleTime": "25:99", "notify": map[string]any{"enabled": false, "type": "serverchan"},
	}, true)
	if code != http.StatusBadRequest {
		t.Fatalf("invalid time should 400, got %d", code)
	}
	// 设置: 开通知但缺 telegram 必填
	code, _, _ = env.do(http.MethodPut, "/api/settings", map[string]any{
		"scheduleTime": "10:15",
		"notify":       map[string]any{"enabled": true, "type": "telegram", "botToken": "", "chatId": ""},
	}, true)
	if code != http.StatusBadRequest {
		t.Fatalf("missing telegram fields should 400, got %d", code)
	}
	// 设置: 成功 wecom
	code, _, _ = env.do(http.MethodPut, "/api/settings", map[string]any{
		"scheduleTime": "10:15",
		"notify":       map[string]any{"enabled": true, "type": "wecom", "webhook": "https://example.invalid/hook"},
	}, true)
	if code != http.StatusOK {
		t.Fatalf("save settings: %d", code)
	}
	cfg, _ = loadConfigForLogin(env.cfgPath)
	if strField(asMap(cfg.raw["schedule"]), "time") != "10:15" {
		t.Fatalf("schedule not saved: %+v", cfg.raw["schedule"])
	}
	notify := asMap(cfg.raw["notify"])
	if !boolField(notify, "enabled", false) || strField(notify, "type") != "wecom" || strField(notify, "webhook") != "https://example.invalid/hook" {
		t.Fatalf("notify not saved: %+v", notify)
	}
	// 日志
	code, logData, _ := env.do(http.MethodGet, "/api/logs", nil, false)
	if code != http.StatusOK {
		t.Fatalf("logs: %d", code)
	}
	file, _ := logData["file"].(string)
	lines, _ := logData["lines"].([]any)
	if !strings.HasPrefix(file, "checkin-") || len(lines) != 2 || lines[0] != "line-one" {
		t.Fatalf("unexpected logs: %v %v", file, lines)
	}
}

func TestWebDeviceFlow(t *testing.T) {
	env := newWebTestEnv(t, baseWebConfig())
	if code, _ := env.login("test-password-123"); code != 200 {
		t.Fatalf("login: %d", code)
	}
	var pending atomic.Bool
	pending.Store(true)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/deviceToken/poll":
			if pending.Load() {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"errorCode":"NotFound"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":         "dt-web-login-token-123456",
				"refresh_token": "drt-web-refresh-123456",
				"expires_in":    3600,
			})
		case "/api/v1/userinfo":
			if r.Header.Get("Authorization") != "Bearer dt-web-login-token-123456" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "web-user-1", "name": "网页登录账号"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mock.Close()
	oldOpen, oldAuth := openAPIBase, authBase
	openAPIBase, authBase = mock.URL, "https://qoder.cn"
	t.Cleanup(func() { openAPIBase, authBase = oldOpen, oldAuth })

	code, startData, _ := env.do(http.MethodPost, "/api/device/start", map[string]any{"name": "网页账号"}, true)
	if code != http.StatusOK {
		t.Fatalf("device start: %d %v", code, startData)
	}
	id, _ := startData["id"].(string)
	url, _ := startData["url"].(string)
	if id == "" || !strings.HasPrefix(url, "https://qoder.cn/users/sign-in?") {
		t.Fatalf("unexpected device start: %v", startData)
	}
	code, st, _ := env.do(http.MethodGet, "/api/device/status?id="+id, nil, false)
	if code != http.StatusOK || st["status"] != "pending" {
		t.Fatalf("expected pending: %d %v", code, st)
	}
	pending.Store(false)
	code, st, _ = env.do(http.MethodGet, "/api/device/status?id="+id, nil, false)
	if code != http.StatusOK || st["status"] != "done" || st["name"] != "网页账号" {
		t.Fatalf("expected done: %d %v", code, st)
	}
	cfg, _ := loadConfigForLogin(env.cfgPath)
	if len(cfg.accounts()) != 3 {
		t.Fatalf("expected 3 accounts after device login, got %d", len(cfg.accounts()))
	}
	last := cfg.accounts()[2]
	if strField(last, "token") != "dt-web-login-token-123456" || strField(last, "userId") != "web-user-1" || strField(last, "name") != "网页账号" {
		t.Fatalf("unexpected device account: %+v", last)
	}
}

func TestWebCheckinAndPasswordChange(t *testing.T) {
	cfg := map[string]any{
		"accounts": []any{map[string]any{"name": "测试账号", "token": "dt-test-token"}},
		"notify":   map[string]any{"enabled": false},
		"schedule": map[string]any{"time": "10:08"},
	}
	env := newWebTestEnv(t, cfg)
	if code, _ := env.login("test-password-123"); code != 200 {
		t.Fatalf("login: %d", code)
	}
	// 用现有的 mock 服务测试真实签到流程
	_, cleanup := setupMock(t)
	defer cleanup()
	code, data, _ := env.do(http.MethodPost, "/api/checkin", map[string]any{}, true)
	if code != http.StatusAccepted {
		t.Fatalf("checkin start: %d %v", code, data)
	}
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		code, respData, _ := env.do(http.MethodGet, "/api/overview", nil, false)
		if code != 200 {
			t.Fatalf("overview while polling: %d", code)
		}
		checkin, _ := respData["checkin"].(map[string]any)
		running, _ := checkin["running"].(bool)
		if !running {
			last, _ := respData["lastRun"].(map[string]any)
			if last == nil || last["claimed"].(float64) != 1 {
				t.Fatalf("unexpected lastRun after checkin: %v", last)
			}
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	// 改密码: 错误当前密码 -> 400
	code, _, _ = env.do(http.MethodPost, "/api/password", map[string]any{"currentPassword": "bad", "newPassword": "new-password-456"}, true)
	if code != http.StatusBadRequest {
		t.Fatalf("wrong current password should 400, got %d", code)
	}
	code, _, _ = env.do(http.MethodPost, "/api/password", map[string]any{"currentPassword": "test-password-123", "newPassword": "new-password-456"}, true)
	if code != http.StatusOK {
		t.Fatalf("change password: %d", code)
	}
	// 旧会话应失效
	code, _, _ = env.do(http.MethodGet, "/api/overview", nil, false)
	if code != http.StatusUnauthorized {
		t.Fatalf("old session should be invalid, got %d", code)
	}
	// 旧密码失败，新密码成功
	if code, _ := env.login("test-password-123"); code != http.StatusUnauthorized {
		t.Fatalf("old password should fail, got %d", code)
	}
	if code, _ := env.login("new-password-456"); code != http.StatusOK {
		t.Fatalf("new password should pass, got %d", code)
	}
}
