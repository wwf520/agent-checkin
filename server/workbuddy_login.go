package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	wbAuthStatePath    = "/v2/plugin/auth/state"
	wbAuthTokenPath    = "/v2/plugin/auth/token"
	wbAuthFlowTimeout  = 1800 * time.Second
	wbAuthPendingCode  = 11217
	wbAuthUserAgent    = "CLI/1.0.8 CodeBuddy/1.0.8"
	wbAuthPlatformName = "VSCode"
)

type wbLoginFlow struct {
	ID        string
	Name      string
	State     string
	ExpiresAt time.Time
}

func wbPluginHost() string {
	u, err := url.Parse(wbEndpoint)
	if err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return "copilot.tencent.com"
}

func wbAuthHeaders() http.Header {
	h := http.Header{}
	h.Set("Accept", "application/json, text/plain, */*")
	h.Set("Content-Type", "application/json")
	h.Set("X-Requested-With", "XMLHttpRequest")
	h.Set("X-Domain", wbPluginHost())
	h.Set("User-Agent", wbAuthUserAgent)
	h.Set("X-Product", "SaaS")
	h.Set("X-Request-ID", strings.ReplaceAll(randomUUID(), "-", ""))
	h.Set("X-No-Authorization", "true")
	h.Set("X-No-User-Id", "true")
	h.Set("X-No-Enterprise-Id", "true")
	h.Set("X-No-Department-Info", "true")
	return h
}

func wbAuthPollHeaders() http.Header {
	h := wbAuthHeaders()
	h.Del("Content-Type")
	requestID := h.Get("X-Request-ID")
	spanID := randomNonce()[:16]
	h.Set("b3", requestID+"-"+spanID+"-1-")
	h.Set("X-B3-TraceId", requestID)
	h.Set("X-B3-ParentSpanId", "")
	h.Set("X-B3-SpanId", spanID)
	h.Set("X-B3-Sampled", "1")
	return h
}

func wbPluginAuthCall(method, target string, headers http.Header, body []byte) (int, map[string]any, error) {
	resp, err := doRequest(method, target, headers, body, 20*time.Second)
	if err != nil {
		return 0, nil, err
	}
	data, parseErr := readJSONBody(resp)
	if parseErr != nil {
		return resp.StatusCode, nil, parseErr
	}
	return resp.StatusCode, jsonMap(data), nil
}

func wbStartAuth(nonce string) (state string, authURL string, err error) {
	body, _ := json.Marshal(map[string]any{"nonce": nonce})
	target := fmt.Sprintf("%s%s?platform=%s&nonce=%s", wbEndpoint, wbAuthStatePath, url.QueryEscape(wbAuthPlatformName), url.QueryEscape(nonce))
	status, payload, callErr := wbPluginAuthCall(http.MethodPost, target, wbAuthHeaders(), body)
	if callErr != nil {
		return "", "", callErr
	}
	if status != http.StatusOK || payload == nil {
		return "", "", fmt.Errorf("登录服务返回异常 HTTP %d", status)
	}
	if code, ok := floatField(payload, "code"); ok && code != 0 {
		return "", "", fmt.Errorf("登录服务返回错误: %s", wbErrorText(payload))
	}
	data := asMap(payload["data"])
	state = strField(data, "state")
	authURL = strField(data, "authUrl", "auth_url")
	if state == "" || authURL == "" {
		return "", "", errors.New("登录服务未返回有效的 state 或登录链接")
	}
	return state, authURL, nil
}

func wbPollAuthToken(state string) (map[string]any, bool, error) {
	target := wbEndpoint + wbAuthTokenPath + "?state=" + url.QueryEscape(state)
	status, payload, err := wbPluginAuthCall(http.MethodGet, target, wbAuthPollHeaders(), nil)
	if err != nil {
		return nil, false, err
	}
	if status != http.StatusOK || payload == nil {
		return nil, false, fmt.Errorf("登录服务返回异常 HTTP %d", status)
	}
	code, hasCode := floatField(payload, "code")
	if hasCode && code == wbAuthPendingCode {
		return nil, true, nil
	}
	if hasCode && code != 0 {
		return nil, false, fmt.Errorf("登录服务返回错误: %s", wbErrorText(payload))
	}
	if wbAccessTokenFromPayload(payload) == "" {
		return nil, true, nil
	}
	return payload, false, nil
}

func wbAccessTokenFromPayload(payload map[string]any) string {
	data := asMap(payload["data"])
	if data == nil {
		data = payload
	}
	return strField(data, "accessToken", "access_token", "token")
}

func decodeJWTClaims(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return nil
	}
	segment := strings.TrimRight(parts[1], "=")
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return nil
	}
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil
	}
	return claims
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// storeWorkbuddyLoginAccount 把登录得到的凭证写入 config.json 的 workbuddy.accounts。
func storeWorkbuddyLoginAccount(cfg *Config, name string, payload map[string]any) (map[string]any, error) {
	data := asMap(payload["data"])
	if data == nil {
		data = payload
	}
	accessToken := wbAccessTokenFromPayload(payload)
	if accessToken == "" {
		return nil, errors.New("登录响应缺少 accessToken")
	}
	refreshToken := strField(data, "refreshToken", "refresh_token")
	domain := strField(data, "domain")
	claims := decodeJWTClaims(accessToken)

	uid := firstNonEmpty(
		strField(data, "uid", "userId", "user_id", "accountId"),
		strField(claims, "uid", "user_id", "userId", "sub", "preferred_username", "email"),
	)
	if accountMap := asMap(data["account"]); accountMap != nil {
		uid = firstNonEmpty(strField(accountMap, "uid", "id"), uid)
	}

	display := strings.TrimSpace(name)
	if display == "" {
		display = firstNonEmpty(
			strField(claims, "name", "nickname", "preferred_username", "email"),
			strField(data, "name", "nickname", "username", "userName"),
		)
	}
	if display == "" {
		display = uid
	}

	wb := ensureWorkbuddyMap(cfg)
	accounts := asMaps(wb["accounts"])
	if display == "" {
		n := len(accounts) + 1
		for {
			display = fmt.Sprintf("WB账号%d", n)
			taken := false
			for _, a := range accounts {
				if accountName(a) == display {
					taken = true
					break
				}
			}
			if !taken {
				break
			}
			n++
		}
	}

	var target map[string]any
	if name != "" {
		for _, a := range accounts {
			if accountName(a) == name {
				target = a
				break
			}
		}
	}
	if target == nil && uid != "" {
		for _, a := range accounts {
			if strField(a, "uid") == uid {
				target = a
				break
			}
		}
	}

	record := map[string]any{
		"name":        display,
		"enabled":     true,
		"accessToken": accessToken,
		"source":      "login",
	}
	if refreshToken != "" {
		record["refreshToken"] = refreshToken
	}
	if uid != "" {
		record["uid"] = uid
	}
	if domain != "" {
		record["domain"] = domain
	}

	if target != nil {
		if name == "" && strField(target, "name") != "" {
			record["name"] = strField(target, "name")
		}
		record["enabled"] = boolField(target, "enabled", true)
		for k, v := range record {
			target[k] = v
		}
		return target, nil
	}
	arr, _ := wb["accounts"].([]any)
	wb["accounts"] = append(arr, record)
	return record, nil
}

func (s *webServer) handleWorkbuddyDeviceStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	_ = decodeJSON(r, &req)
	nonce := randomNonce()
	state, authURL, err := wbStartAuth(nonce)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "无法获取 WorkBuddy 登录链接: "+err.Error())
		return
	}
	id := randomNonce()
	flow := &wbLoginFlow{
		ID:        id,
		Name:      strings.TrimSpace(req.Name),
		State:     state,
		ExpiresAt: time.Now().Add(wbAuthFlowTimeout),
	}
	s.wbFlowsMu.Lock()
	if s.wbFlows == nil {
		s.wbFlows = map[string]*wbLoginFlow{}
	}
	for key, f := range s.wbFlows {
		if time.Now().After(f.ExpiresAt) {
			delete(s.wbFlows, key)
		}
	}
	s.wbFlows[id] = flow
	s.wbFlowsMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"id":        id,
		"url":       authURL,
		"expiresIn": int(wbAuthFlowTimeout.Seconds()),
		"expiresAt": flow.ExpiresAt.Format(time.RFC3339),
	})
}

func (s *webServer) handleWorkbuddyDeviceStatus(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		writeErr(w, http.StatusBadRequest, "缺少 id")
		return
	}
	s.wbFlowsMu.Lock()
	flowPtr := s.wbFlows[id]
	var flow wbLoginFlow
	if flowPtr != nil {
		flow = *flowPtr
		if time.Now().After(flow.ExpiresAt) {
			delete(s.wbFlows, id)
			s.wbFlowsMu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"status": "expired"})
			return
		}
	}
	s.wbFlowsMu.Unlock()
	if flowPtr == nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "expired"})
		return
	}
	payload, pending, err := wbPollAuthToken(flow.State)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "error", "message": err.Error()})
		return
	}
	if pending {
		writeJSON(w, http.StatusOK, map[string]any{"status": "pending"})
		return
	}
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "error", "message": err.Error()})
		return
	}
	account, err := storeWorkbuddyLoginAccount(cfg, flow.Name, payload)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "error", "message": err.Error()})
		return
	}
	if err := s.saveConfigRaw(cfg); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "error", "message": "配置写入失败: " + err.Error()})
		return
	}
	s.wbFlowsMu.Lock()
	delete(s.wbFlows, id)
	s.wbFlowsMu.Unlock()
	logInfo("WorkBuddy 设备登录完成: %s", accountName(account))
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "done",
		"name":    accountName(account),
		"message": "登录成功，账号已保存",
	})
}
