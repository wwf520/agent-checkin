package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func setupWbCreditsMock(t *testing.T, total float64) func() {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != wbResourcePath || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer wb-credit-token" || r.Header.Get("X-User-Id") != "wb-uid" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(raw), `"ProductCode":"p_tcaca"`) {
			t.Errorf("unexpected body: %s", raw)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"msg":  "OK",
			"data": map[string]any{
				"Response": map[string]any{
					"Data": map[string]any{
						"Accounts": []any{
							map[string]any{"Status": 0, "CapacityUnit": "credits", "CapacityRemain": total},
							map[string]any{"Status": 0, "CapacityUnit": "point", "CapacityRemain": 15000},
							map[string]any{"Status": 1, "CapacityUnit": "credits", "CapacityRemain": 999},
							map[string]any{"Status": 0, "CapacityRemain": 100},
						},
					},
				},
			},
		})
	}))
	old := wbEndpoint
	wbEndpoint = srv.URL
	return func() {
		wbEndpoint = old
		srv.Close()
	}
}

func TestWorkbuddyFetchCreditsFiltersUnits(t *testing.T) {
	cleanup := setupWbCreditsMock(t, 1600.5)
	defer cleanup()
	acc := map[string]any{"name": "WB", "accessToken": "wb-credit-token", "uid": "wb-uid"}

	credits, err := wbFetchCredits(acc, nil)
	if err != nil {
		t.Fatalf("wbFetchCredits: %v", err)
	}
	if credits == nil || *credits != 1700.5 {
		t.Fatalf("expected 1700.5 (1600.5+100, point/expired skipped), got %v", credits)
	}
}

func TestWebCreditsRefreshBothServices(t *testing.T) {
	cfg := map[string]any{
		"accounts": []any{
			map[string]any{"name": "QoderA", "enabled": true, "token": "dt-test-token"},
		},
		"notify":   map[string]any{"enabled": false},
		"schedule": map[string]any{"time": "10:08"},
		"workbuddy": map[string]any{
			"schedule": map[string]any{"time": "09:05"},
			"accounts": []any{
				map[string]any{"name": "WBA", "enabled": true, "accessToken": "wb-credit-token", "uid": "wb-uid"},
			},
		},
	}
	env := newWebTestEnv(t, cfg)
	if code, _ := env.login("test-password-123"); code != 200 {
		t.Fatalf("login: %d", code)
	}

	_, cleanupQoder := setupMock(t)
	defer cleanupQoder()
	cleanupWb := setupWbCreditsMock(t, 1600.5)
	defer cleanupWb()

	code, data, _ := env.do(http.MethodPost, "/api/credits/refresh", map[string]any{}, true)
	if code != http.StatusOK {
		t.Fatalf("qoder credits refresh: %d %v", code, data)
	}
	code, ov, _ := env.do(http.MethodGet, "/api/overview", nil, false)
	if code != http.StatusOK {
		t.Fatalf("qoder overview: %d", code)
	}
	accounts, _ := ov["accounts"].([]any)
	if len(accounts) != 1 {
		t.Fatalf("unexpected qoder accounts: %v", ov["accounts"])
	}
	first, _ := accounts[0].(map[string]any)
	if first["creditsNow"] != 3016.5 {
		t.Fatalf("expected qoder creditsNow 3016.5, got %v", first["creditsNow"])
	}

	code, data, _ = env.do(http.MethodPost, "/api/workbuddy/credits/refresh", map[string]any{}, true)
	if code != http.StatusOK {
		t.Fatalf("workbuddy credits refresh: %d %v", code, data)
	}
	code, wbOv, _ := env.do(http.MethodGet, "/api/workbuddy/overview", nil, false)
	if code != http.StatusOK {
		t.Fatalf("workbuddy overview: %d", code)
	}
	wbAccounts, _ := wbOv["accounts"].([]any)
	if len(wbAccounts) != 1 {
		t.Fatalf("unexpected workbuddy accounts: %v", wbOv["accounts"])
	}
	wbFirst, _ := wbAccounts[0].(map[string]any)
	if wbFirst["creditsNow"] != 1700.5 {
		t.Fatalf("expected workbuddy creditsNow 1700.5, got %v", wbFirst["creditsNow"])
	}
}
