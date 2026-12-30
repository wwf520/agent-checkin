package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func makeTestJWT(claims map[string]any) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	payloadBytes, _ := json.Marshal(claims)
	payload := base64.RawURLEncoding.EncodeToString(payloadBytes)
	return header + "." + payload + ".sig"
}

type wbAuthMock struct {
	mu        sync.Mutex
	done      bool
	token     string
	stateHits int
	pollHits  int
}

func (m *wbAuthMock) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		switch r.URL.Path {
		case wbAuthStatePath:
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			if r.URL.Query().Get("platform") != wbAuthPlatformName || r.URL.Query().Get("nonce") == "" {
				t.Errorf("state request missing query params: %s", r.URL.RawQuery)
			}
			if r.Header.Get("X-No-Authorization") != "true" || r.Header.Get("X-Product") != "SaaS" {
				t.Errorf("state request missing headers: %v", r.Header)
			}
			m.stateHits++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"msg":  "OK",
				"data": map[string]any{
					"state":   "st-1",
					"authUrl": "https://mock.test/login?platform=VSCode&state=st-1",
				},
			})
		case wbAuthTokenPath:
			if r.Method != http.MethodGet || r.URL.Query().Get("state") != "st-1" {
				t.Errorf("token request wrong: %s %s", r.Method, r.URL.RawQuery)
			}
			m.pollHits++
			if !m.done {
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 11217, "msg": "login ing..."})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"msg":  "OK",
				"data": map[string]any{
					"accessToken":  m.token,
					"refreshToken": "wb-rt-123",
					"expiresIn":    2592000,
					"tokenType":    "Bearer",
					"domain":       "workbuddy.ai",
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func setupWbAuthMock(t *testing.T) (*wbAuthMock, func()) {
	t.Helper()
	m := &wbAuthMock{token: makeTestJWT(map[string]any{"sub": "uid-42", "name": "测试用户"})}
	srv := httptest.NewServer(m.handler(t))
	old := wbEndpoint
	wbEndpoint = srv.URL
	return m, func() {
		wbEndpoint = old
		srv.Close()
	}
}

func TestWorkbuddyLoginFlow(t *testing.T) {
	m, cleanup := setupWbAuthMock(t)
	defer cleanup()

	state, authURL, err := wbStartAuth("nonce-1")
	if err != nil {
		t.Fatalf("wbStartAuth failed: %v", err)
	}
	if state != "st-1" || !strings.Contains(authURL, "state=st-1") {
		t.Fatalf("unexpected state/authUrl: %q %q", state, authURL)
	}

	_, pending, err := wbPollAuthToken(state)
	if err != nil || !pending {
		t.Fatalf("expected pending: err=%v pending=%v", err, pending)
	}

	m.mu.Lock()
	m.done = true
	m.mu.Unlock()
	payload, pending, err := wbPollAuthToken(state)
	if err != nil || pending {
		t.Fatalf("expected success: err=%v pending=%v", err, pending)
	}
	if got := wbAccessTokenFromPayload(payload); got != m.token {
		t.Fatalf("unexpected accessToken: %s", got)
	}
	if m.stateHits != 1 || m.pollHits != 2 {
		t.Fatalf("unexpected hits: state=%d poll=%d", m.stateHits, m.pollHits)
	}
}

func TestStoreWorkbuddyLoginAccountMergesByUID(t *testing.T) {
	cfg := &Config{raw: map[string]any{}}
	claims := map[string]any{"sub": "uid-42", "name": "测试用户"}
	first := map[string]any{"data": map[string]any{
		"accessToken":  makeTestJWT(claims),
		"refreshToken": "rt-1",
		"domain":       "workbuddy.ai",
	}}
	acc, err := storeWorkbuddyLoginAccount(cfg, "登录账号", first)
	if err != nil {
		t.Fatalf("store account: %v", err)
	}
	if strField(acc, "name") != "登录账号" || strField(acc, "uid") != "uid-42" ||
		strField(acc, "domain") != "workbuddy.ai" || strField(acc, "source") != "login" {
		t.Fatalf("unexpected account: %+v", acc)
	}

	newToken := makeTestJWT(map[string]any{"sub": "uid-42", "name": "测试用户"})
	second := map[string]any{"data": map[string]any{
		"accessToken":  newToken,
		"refreshToken": "rt-2",
	}}
	acc2, err := storeWorkbuddyLoginAccount(cfg, "", second)
	if err != nil {
		t.Fatalf("store again: %v", err)
	}
	if len(cfg.wbAccounts()) != 1 {
		t.Fatalf("expected merge into single account, got %d", len(cfg.wbAccounts()))
	}
	if strField(acc2, "name") != "登录账号" || strField(acc2, "accessToken") != newToken || strField(acc2, "refreshToken") != "rt-2" {
		t.Fatalf("merge mismatch: %+v", acc2)
	}

	// 无同名/同 uid 时，用 JWT 里的 name 作为账号名
	cfg2 := &Config{raw: map[string]any{}}
	freshPayload := map[string]any{"data": map[string]any{"accessToken": makeTestJWT(map[string]any{"sub": "uid-99", "name": "新用户"})}}
	fresh, err := storeWorkbuddyLoginAccount(cfg2, "", freshPayload)
	if err != nil {
		t.Fatalf("store fresh: %v", err)
	}
	if strField(fresh, "name") != "新用户" || strField(fresh, "uid") != "uid-99" {
		t.Fatalf("unexpected fresh account: %+v", fresh)
	}
}

func TestWebWorkbuddyDeviceLogin(t *testing.T) {
	env := newWebTestEnv(t, baseWebConfig())
	if code, _ := env.login("test-password-123"); code != 200 {
		t.Fatalf("login: %d", code)
	}
	m, cleanup := setupWbAuthMock(t)
	defer cleanup()

	code, startData, _ := env.do(http.MethodPost, "/api/workbuddy/device/start", map[string]any{"name": "网页WB"}, true)
	if code != http.StatusOK {
		t.Fatalf("device start: %d %v", code, startData)
	}
	id, _ := startData["id"].(string)
	url, _ := startData["url"].(string)
	if id == "" || !strings.HasPrefix(url, "https://mock.test/login") {
		t.Fatalf("unexpected device start: %v", startData)
	}
	code, st, _ := env.do(http.MethodGet, "/api/workbuddy/device/status?id="+id, nil, false)
	if code != http.StatusOK || st["status"] != "pending" {
		t.Fatalf("expected pending: %d %v", code, st)
	}
	m.mu.Lock()
	m.done = true
	m.mu.Unlock()
	code, st, _ = env.do(http.MethodGet, "/api/workbuddy/device/status?id="+id, nil, false)
	if code != http.StatusOK || st["status"] != "done" || st["name"] != "网页WB" {
		t.Fatalf("expected done: %d %v", code, st)
	}
	cfg, err := loadConfigForLogin(env.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	wbAccs := cfg.wbAccounts()
	if len(wbAccs) != 1 {
		t.Fatalf("expected 1 workbuddy account, got %d", len(wbAccs))
	}
	acc := wbAccs[0]
	if strField(acc, "name") != "网页WB" || strField(acc, "uid") != "uid-42" ||
		strField(acc, "refreshToken") != "wb-rt-123" || strField(acc, "domain") != "workbuddy.ai" ||
		strField(acc, "source") != "login" || strField(acc, "accessToken") != m.token {
		t.Fatalf("unexpected saved workbuddy account: %+v", acc)
	}
}
