package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type wbMockServer struct {
	mu           sync.Mutex
	checked      bool
	active       bool
	acceptToken  string
	claimCalls   int
	refreshCalls int
}

func (m *wbMockServer) handler(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	switch r.URL.Path {
	case wbStatusPath:
		if r.Header.Get("Authorization") != "Bearer "+m.acceptToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if uid := r.Header.Get("X-User-Id"); uid == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"msg":  "OK",
			"data": map[string]any{
				"active":            m.active,
				"today_checked_in":  m.checked,
				"streak_days":       3,
				"today_credit":      100,
				"daily_credit":      100,
				"total_credits":     600,
				"activity_name":     "Buddy加油站",
				"week_checkin_days": 2,
			},
		})
	case wbClaimPath:
		if r.Header.Get("Authorization") != "Bearer "+m.acceptToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		m.claimCalls++
		m.checked = true
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "OK", "data": map[string]any{}})
	case wbRefreshPath:
		if r.Header.Get("X-Refresh-Token") != "wb-refresh" || r.Header.Get("X-Auth-Refresh-Source") != "plugin" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		m.refreshCalls++
		m.acceptToken = "wb-new-token"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"accessToken":  "wb-new-token",
				"refreshToken": "wb-new-refresh",
				"expiresIn":    3600,
			},
		})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func setupWbMock(t *testing.T) (*wbMockServer, func()) {
	t.Helper()
	m := &wbMockServer{active: true, acceptToken: "wb-token"}
	srv := httptest.NewServer(http.HandlerFunc(m.handler))
	old := wbEndpoint
	wbEndpoint = srv.URL
	return m, func() {
		wbEndpoint = old
		srv.Close()
	}
}

func TestWorkbuddyCheckinClaimAndIdempotent(t *testing.T) {
	m, cleanup := setupWbMock(t)
	defer cleanup()
	acc := map[string]any{"name": "WB", "accessToken": "wb-token", "uid": "wb-uid"}

	res := wbCheckinAccount(acc, false, nil)
	if res.Status != "claimed" {
		t.Fatalf("expected claimed, got %s (%s)", res.Status, res.Message)
	}
	if m.claimCalls != 1 {
		t.Fatalf("expected 1 claim call, got %d", m.claimCalls)
	}
	if !strings.Contains(res.Message, "Buddy加油站") || !strings.Contains(res.Message, "+100 积分") || !strings.Contains(res.Message, "累计 600") {
		t.Fatalf("unexpected message: %s", res.Message)
	}
	if res.CreditsBefore == nil || *res.CreditsBefore != 600 || res.CreditsAfter == nil || *res.CreditsAfter != 600 {
		t.Fatalf("unexpected credits: %+v %+v", res.CreditsBefore, res.CreditsAfter)
	}
	if len(res.Rewards) != 1 || !res.Rewards[0].Claimed || res.Rewards[0].Campaign != "Buddy加油站" {
		t.Fatalf("unexpected rewards: %+v", res.Rewards)
	}

	res2 := wbCheckinAccount(acc, false, nil)
	if res2.Status != "already" {
		t.Fatalf("expected already, got %s (%s)", res2.Status, res2.Message)
	}
	if m.claimCalls != 1 {
		t.Fatalf("claim should not be called again, calls=%d", m.claimCalls)
	}
	if !strings.Contains(res2.Message, "今日已领取") {
		t.Fatalf("unexpected already message: %s", res2.Message)
	}
}

func TestWorkbuddyDryRunInactiveAndUnauthorized(t *testing.T) {
	m, cleanup := setupWbMock(t)
	defer cleanup()
	acc := map[string]any{"name": "WB", "accessToken": "wb-token", "uid": "wb-uid"}

	res := wbCheckinAccount(acc, true, nil)
	if res.Status != "dry_run" || m.claimCalls != 0 {
		t.Fatalf("expected dry_run without claim, got %s calls=%d", res.Status, m.claimCalls)
	}
	if len(res.Rewards) != 1 || !res.Rewards[0].DryRun {
		t.Fatalf("unexpected dry run rewards: %+v", res.Rewards)
	}

	m.active = false
	res = wbCheckinAccount(acc, false, nil)
	if res.Status != "no_campaign" {
		t.Fatalf("expected no_campaign, got %s (%s)", res.Status, res.Message)
	}

	m.active = true
	bad := map[string]any{"name": "bad", "accessToken": "wrong-token", "uid": "wb-uid"}
	res = wbCheckinAccount(bad, false, nil)
	if res.Status != "unauthorized" {
		t.Fatalf("expected unauthorized, got %s (%s)", res.Status, res.Message)
	}

	missing := map[string]any{"name": "missing"}
	res = wbCheckinAccount(missing, false, nil)
	if res.Status != "error" || !strings.Contains(res.Message, "缺少 accessToken") {
		t.Fatalf("expected missing token error, got %s %s", res.Status, res.Message)
	}
}

func TestWorkbuddyRefreshToken(t *testing.T) {
	m, cleanup := setupWbMock(t)
	defer cleanup()
	m.acceptToken = "wb-new-token"
	acc := map[string]any{
		"name":         "WB",
		"accessToken":  "wb-expired",
		"refreshToken": "wb-refresh",
		"uid":          "wb-uid",
	}
	persisted := false
	res := wbCheckinAccount(acc, false, func(a map[string]any) {
		persisted = true
		if strField(a, "accessToken") != "wb-new-token" {
			t.Errorf("persisted account has old token: %+v", a)
		}
	})
	if res.Status != "claimed" {
		t.Fatalf("expected claimed after refresh, got %s (%s)", res.Status, res.Message)
	}
	if m.refreshCalls != 1 || !persisted {
		t.Fatalf("refresh not applied: calls=%d persisted=%v", m.refreshCalls, persisted)
	}
	if strField(acc, "accessToken") != "wb-new-token" || strField(acc, "refreshToken") != "wb-new-refresh" {
		t.Fatalf("tokens not updated: %+v", acc)
	}
}

func TestWorkbuddyRunAllPersistsState(t *testing.T) {
	_, cleanup := setupWbMock(t)
	defer cleanup()
	statePath := filepath.Join(t.TempDir(), "workbuddy-state.json")
	cfg := &Config{raw: map[string]any{
		"workbuddy": map[string]any{
			"accounts": []any{
				map[string]any{"name": "WB1", "accessToken": "wb-token", "uid": "wb-uid"},
				map[string]any{"name": "WB2", "enabled": false, "accessToken": "wb-token", "uid": "wb-uid"},
				map[string]any{"name": "WB3", "accessToken": "bad", "uid": "wb-uid"},
			},
		},
	}}
	summary := wbRunAll(cfg, false, statePath, nil)
	if summary.Claimed != 1 || summary.Already != 1 || summary.Failed != 1 {
		t.Fatalf("unexpected summary counters: %+v", summary)
	}
	title, content := formatWorkbuddySummary(summary)
	if !strings.Contains(title, "WorkBuddy 签到:1 成功/1 跳过/1 失败") {
		t.Fatalf("unexpected title: %s", title)
	}
	if !strings.Contains(content, "[claimed] WB1") || !strings.Contains(content, "[disabled] WB2") {
		t.Fatalf("unexpected content: %s", content)
	}
	state := loadState(statePath)
	if state.LastRun == nil || len(state.Runs) != 1 {
		t.Fatalf("state not persisted: %+v", state)
	}
	if state.Accounts["WB1"].Status != "claimed" || state.Accounts["WB1"].CreditsAfter == nil {
		t.Fatalf("account state not persisted: %+v", state.Accounts["WB1"])
	}
}

func TestWebWorkbuddyAccountsSettingsAndCheckin(t *testing.T) {
	cfg := map[string]any{
		"accounts": []any{
			map[string]any{"name": "A", "enabled": true, "token": "dt-secret-aaaaaaaaaaaa"},
		},
		"notify": map[string]any{"enabled": false},
		"workbuddy": map[string]any{
			"schedule": map[string]any{"time": "09:05"},
			"accounts": []any{
				map[string]any{
					"name":         "WB1",
					"enabled":      true,
					"accessToken":  "wb-secret-token-123456",
					"refreshToken": "wb-refresh-secret",
					"uid":          "wb-uid",
					"domain":       "workbuddy.ai",
				},
			},
		},
	}
	env := newWebTestEnv(t, cfg)
	if code, _ := env.login("test-password-123"); code != 200 {
		t.Fatalf("login: %d", code)
	}

	code, data, _ := env.do(http.MethodGet, "/api/workbuddy/overview", nil, false)
	if code != http.StatusOK {
		t.Fatalf("workbuddy overview: %d %v", code, data)
	}
	raw, _ := json.Marshal(data)
	if strings.Contains(string(raw), "wb-secret-token-123456") || strings.Contains(string(raw), "wb-refresh-secret") {
		t.Fatalf("workbuddy overview leaked secret: %s", raw)
	}
	var ov wbApiOverview
	if err := json.Unmarshal(raw, &ov); err != nil {
		t.Fatal(err)
	}
	if len(ov.Accounts) != 1 || !ov.Accounts[0].HasToken || !ov.Accounts[0].HasRefreshToken ||
		ov.Accounts[0].UID != "wb-uid" || ov.Accounts[0].Domain != "workbuddy.ai" {
		t.Fatalf("unexpected workbuddy accounts: %+v", ov.Accounts)
	}
	if ov.Schedule.Time != "09:05" || ov.Schedule.NextRun == "" {
		t.Fatalf("unexpected workbuddy schedule: %+v", ov.Schedule)
	}

	// 新增：缺 accessToken 被拒
	code, _, _ = env.do(http.MethodPost, "/api/workbuddy/accounts", map[string]any{"name": "Bad", "accessToken": ""}, true)
	if code != http.StatusBadRequest {
		t.Fatalf("empty accessToken should 400, got %d", code)
	}
	// 新增成功
	code, data, _ = env.do(http.MethodPost, "/api/workbuddy/accounts", map[string]any{
		"name": "WB2", "accessToken": "wb-token-2", "uid": "u2",
	}, true)
	if code != http.StatusCreated {
		t.Fatalf("add workbuddy account: %d %v", code, data)
	}
	// 部分更新
	code, _, _ = env.do(http.MethodPut, "/api/workbuddy/accounts/1", map[string]any{"enabled": false}, true)
	if code != http.StatusOK {
		t.Fatalf("toggle workbuddy account: %d", code)
	}
	code, _, _ = env.do(http.MethodPut, "/api/workbuddy/accounts/1", map[string]any{
		"name": "WB2b", "accessToken": "wb-token-3", "uid": "u3", "domain": "d3", "enabled": true,
	}, true)
	if code != http.StatusOK {
		t.Fatalf("edit workbuddy account: %d", code)
	}
	cfgLoaded, err := loadConfigForLogin(env.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	accs := cfgLoaded.wbAccounts()
	if len(accs) != 2 {
		t.Fatalf("expected 2 workbuddy accounts, got %d", len(accs))
	}
	if strField(accs[1], "name") != "WB2b" || strField(accs[1], "accessToken") != "wb-token-3" ||
		strField(accs[1], "uid") != "u3" || strField(accs[1], "domain") != "d3" || !boolField(accs[1], "enabled", true) {
		t.Fatalf("workbuddy account edit mismatch: %+v", accs[1])
	}
	// 删除
	code, _, _ = env.do(http.MethodDelete, "/api/workbuddy/accounts/1", nil, true)
	if code != http.StatusOK {
		t.Fatalf("delete workbuddy account: %d", code)
	}
	cfgLoaded, _ = loadConfigForLogin(env.cfgPath)
	if len(cfgLoaded.wbAccounts()) != 1 {
		t.Fatalf("expected 1 workbuddy account after delete")
	}
	// 定时设置
	code, _, _ = env.do(http.MethodPut, "/api/workbuddy/settings", map[string]any{"scheduleTime": "25:99"}, true)
	if code != http.StatusBadRequest {
		t.Fatalf("invalid workbuddy time should 400, got %d", code)
	}
	code, _, _ = env.do(http.MethodPut, "/api/workbuddy/settings", map[string]any{"scheduleTime": "09:15"}, true)
	if code != http.StatusOK {
		t.Fatalf("save workbuddy settings: %d", code)
	}
	cfgLoaded, _ = loadConfigForLogin(env.cfgPath)
	if wbScheduleTimeFromConfig(cfgLoaded) != "09:15" {
		t.Fatalf("workbuddy schedule not saved: %s", wbScheduleTimeFromConfig(cfgLoaded))
	}

	// 网页触发领取（使用 mock 后端）
	m, cleanup := setupWbMock(t)
	defer cleanup()
	m.acceptToken = "wb-secret-token-123456"
	code, data, _ = env.do(http.MethodPost, "/api/workbuddy/checkin", map[string]any{}, true)
	if code != http.StatusAccepted {
		t.Fatalf("workbuddy checkin start: %d %v", code, data)
	}
	deadline := time.Now().Add(6 * time.Second)
	finished := false
	for time.Now().Before(deadline) {
		code, respData, _ := env.do(http.MethodGet, "/api/workbuddy/overview", nil, false)
		if code != http.StatusOK {
			t.Fatalf("workbuddy overview while polling: %d", code)
		}
		checkin, _ := respData["checkin"].(map[string]any)
		running, _ := checkin["running"].(bool)
		if !running {
			last, _ := respData["lastRun"].(map[string]any)
			if last == nil || last["claimed"].(float64) != 1 {
				t.Fatalf("unexpected workbuddy lastRun after checkin: %v", last)
			}
			finished = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !finished {
		t.Fatal("workbuddy checkin did not finish in time")
	}
}
