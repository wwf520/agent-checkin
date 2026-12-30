package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type mockServer struct {
	mu           sync.Mutex
	claimStatus  string
	unauthorized bool
	claimCalls   int
}

func (m *mockServer) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer dt-test-token" && strings.HasPrefix(r.URL.Path, "/sash/") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/ai-conversations/credits-summary"):
			_ = json.NewEncoder(w).Encode(map[string]any{"totalCredits": 3016.5})
		case r.URL.Path == "/sash/api/v1/me/campaigns" && r.Method == http.MethodGet:
			if m.unauthorized {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"campaigns": []any{
					map[string]any{
						"campaignId":  "c1",
						"actionType":  "CLAIM_BENEFIT",
						"claimStatus": m.claimStatus,
						"benefit":     map[string]any{"amount": 100},
						"placements": []any{map[string]any{
							"type":    "POPUP",
							"content": map[string]any{"zh": map[string]any{"title": "每天领 100 Credits"}},
						}},
					},
				},
			})
		case r.URL.Path == "/sash/api/v1/me/campaigns/c1/claim" && r.Method == http.MethodPost:
			m.claimCalls++
			m.claimStatus = "CLAIMED"
			_ = json.NewEncoder(w).Encode(map[string]any{"benefit": map[string]any{"amount": 100}})
		case r.URL.Path == "/api/v1/deviceToken/poll":
			if r.URL.Query().Get("challenge_method") != "S256" {
				t.Errorf("poll missing challenge_method: %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":         "dt-new-token-1234567890",
				"refresh_token": "drt-new-refresh-1234567890",
				"expires_in":    3600,
			})
		case r.URL.Path == "/api/v1/userinfo":
			if r.Header.Get("Authorization") != "Bearer dt-new-token-1234567890" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "user-1", "name": "测试账号", "email": "a@b.c"})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"errorCode": "NotFound", "errorMessage": "Not found"})
		}
	}
}

func setupMock(t *testing.T) (*mockServer, func()) {
	t.Helper()
	m := &mockServer{claimStatus: "CLAIMABLE"}
	srv := httptest.NewServer(m.handler(t))
	oldGateway, oldOpenAPI := gatewayBase, openAPIBase
	gatewayBase, openAPIBase = srv.URL, srv.URL
	return m, func() {
		gatewayBase, openAPIBase = oldGateway, oldOpenAPI
		srv.Close()
	}
}

func TestCheckinClaimAndIdempotent(t *testing.T) {
	m, cleanup := setupMock(t)
	defer cleanup()
	account := map[string]any{"name": "测试账号", "token": "dt-test-token"}

	res := checkinAccount(account, false)
	if res.Status != "claimed" {
		t.Fatalf("expected claimed, got %s (%s)", res.Status, res.Message)
	}
	if m.claimCalls != 1 {
		t.Fatalf("expected 1 claim call, got %d", m.claimCalls)
	}
	if !strings.Contains(res.Message, "每天领 100 Credits +100 Credits") {
		t.Fatalf("unexpected message: %s", res.Message)
	}
	if res.CreditsBefore == nil || *res.CreditsBefore != 3016.5 || res.CreditsAfter == nil || *res.CreditsAfter != 3016.5 {
		t.Fatalf("unexpected credits: %+v %+v", res.CreditsBefore, res.CreditsAfter)
	}
	if len(res.Rewards) != 1 || !res.Rewards[0].Claimed {
		t.Fatalf("unexpected rewards: %+v", res.Rewards)
	}

	// 服务端已变为 CLAIMED：再次运行应幂等跳过
	res2 := checkinAccount(account, false)
	if res2.Status != "already" {
		t.Fatalf("expected already, got %s (%s)", res2.Status, res2.Message)
	}
	if m.claimCalls != 1 {
		t.Fatalf("claim should not be called again, calls=%d", m.claimCalls)
	}
	if !strings.Contains(res2.Message, "CLAIMED") {
		t.Fatalf("unexpected already message: %s", res2.Message)
	}
	if res2.CreditsBefore == nil || *res2.CreditsBefore != 3016.5 {
		t.Fatalf("expected creditsBefore on already result")
	}
}

func TestCheckinDryRunAndUnauthorized(t *testing.T) {
	m, cleanup := setupMock(t)
	defer cleanup()
	account := map[string]any{"name": "测试账号", "token": "dt-test-token"}

	res := checkinAccount(account, true)
	if res.Status != "dry_run" || m.claimCalls != 0 {
		t.Fatalf("expected dry_run without claim, got %s calls=%d", res.Status, m.claimCalls)
	}
	if len(res.Rewards) != 1 || !res.Rewards[0].DryRun {
		t.Fatalf("unexpected dry run rewards: %+v", res.Rewards)
	}

	m.unauthorized = true
	res = checkinAccount(account, false)
	if res.Status != "unauthorized" {
		t.Fatalf("expected unauthorized, got %s", res.Status)
	}

	bad := map[string]any{"name": "缺token"}
	res = checkinAccount(bad, false)
	if res.Status != "error" || !strings.Contains(res.Message, "缺少 token") {
		t.Fatalf("expected missing token error, got %s %s", res.Status, res.Message)
	}
}

func TestRunAllPersistsState(t *testing.T) {
	_, cleanup := setupMock(t)
	defer cleanup()
	tmp := t.TempDir()
	statePath := filepath.Join(tmp, "state.json")
	cfg := &Config{raw: map[string]any{
		"accounts": []any{
			map[string]any{"name": "账号A", "token": "dt-test-token"},
			map[string]any{"name": "账号B", "enabled": false, "token": "dt-test-token"},
			map[string]any{"name": "坏账号", "token": "dt-bad"},
		},
	}}
	summary := runAll(cfg, false, statePath)
	if summary.Claimed != 1 || summary.Already != 1 || summary.Failed != 1 {
		t.Fatalf("unexpected summary counters: %+v", summary)
	}
	title, content := formatSummary(summary)
	if !strings.Contains(title, "1 成功/1 跳过/1 失败") {
		t.Fatalf("unexpected title: %s", title)
	}
	if !strings.Contains(content, "[claimed] 账号A") || !strings.Contains(content, "[disabled] 账号B") {
		t.Fatalf("unexpected content: %s", content)
	}
	state := loadState(statePath)
	if state.LastRun == nil || len(state.Runs) != 1 {
		t.Fatalf("state not persisted: %+v", state)
	}
	if state.Accounts["账号A"].Status != "claimed" || state.Accounts["账号A"].CreditsAfter == nil {
		t.Fatalf("account state not persisted: %+v", state.Accounts["账号A"])
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("state file missing: %v", err)
	}
}

func TestLoginAndSave(t *testing.T) {
	_, cleanup := setupMock(t)
	defer cleanup()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")

	acct, err := loginAndSave(cfgPath, "新账号", true, 5)
	if err != nil {
		t.Fatalf("login failed: %v", err)
	}
	if strField(acct, "token") != "dt-new-token-1234567890" || strField(acct, "refreshToken") != "drt-new-refresh-1234567890" {
		t.Fatalf("unexpected token fields: %+v", acct)
	}
	if strField(acct, "name") != "新账号" || strField(acct, "userId") != "user-1" || strField(acct, "expiresAt") == "" {
		t.Fatalf("unexpected account fields: %+v", acct)
	}
	if !uuidPattern.MatchString(strField(acct, "machineId")) {
		t.Fatalf("machineId should be generated uuid, got %q", strField(acct, "machineId"))
	}

	// 不带 name 再登录：按 userId 合并，不应新增账号
	acct2, err := loginAndSave(cfgPath, "", true, 5)
	if err != nil {
		t.Fatalf("second login failed: %v", err)
	}
	if strField(acct2, "name") != "新账号" {
		t.Fatalf("existing name should be kept, got %s", strField(acct2, "name"))
	}
	cfg, err := loadConfigForLogin(cfgPath)
	if err != nil {
		t.Fatalf("reload config failed: %v", err)
	}
	if len(cfg.accounts()) != 1 {
		t.Fatalf("expected single merged account, got %d", len(cfg.accounts()))
	}
}

func TestBuildLoginURL(t *testing.T) {
	oldAuth := authBase
	authBase = "https://qoder.cn"
	defer func() { authBase = oldAuth }()

	link := buildLoginURL("abc", "chal", "11111111-1111-4111-8111-111111111111")
	u, err := url.Parse(link)
	if err != nil || u.Host != "qoder.cn" || u.Path != "/users/sign-in" {
		t.Fatalf("unexpected link: %s", link)
	}
	if u.Query().Get("biz_variant") != "qoder" {
		t.Fatalf("link missing biz_variant: %s", link)
	}
	cb, err := url.Parse(u.Query().Get("oauth_callback"))
	if err != nil || cb.Path != "/device/selectAccounts" {
		t.Fatalf("unexpected oauth_callback: %s", link)
	}
	q := cb.Query()
	if q.Get("client_id") != authClientID || q.Get("challenge_method") != "S256" ||
		q.Get("challenge") != "chal" || q.Get("nonce") != "abc" ||
		q.Get("machine_id") != "11111111-1111-4111-8111-111111111111" || q.Get("sourceType") != "Qoder" {
		t.Fatalf("oauth_callback missing params: %v", q)
	}
}
