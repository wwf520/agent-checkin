package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func normalizeMachineID(id string) string {
	id = strings.TrimSpace(id)
	if uuidPattern.MatchString(id) {
		return id
	}
	return ""
}

func randomString(charset string, n int) string {
	out := make([]byte, n)
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		for i := range buf {
			buf[i] = byte(i)
		}
	}
	for i := range out {
		out[i] = charset[int(buf[i])%len(charset)]
	}
	return string(out)
}

func pkcePair() (string, string) {
	verifier := randomString("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~", 64)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge
}

func randomNonce() string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func randomUUID() string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", buf[0:4], buf[4:6], buf[6:8], buf[8:10], buf[10:16])
}

func buildLoginURL(nonce, challenge, machineID string) string {
	direct := authBase + "/device/selectAccounts?" + url.Values{
		"challenge":        {challenge},
		"challenge_method": {"S256"},
		"nonce":            {nonce},
		"machine_id":       {machineID},
		"client_id":        {authClientID},
		"sourceType":       {"Qoder"},
	}.Encode()
	return authBase + "/users/sign-in?" + url.Values{
		"biz_variant":    {authBizVariant},
		"oauth_callback": {direct},
	}.Encode()
}

func maskToken(token string) string {
	keep := 8
	runes := []rune(token)
	if len(runes) < keep {
		keep = len(runes)
	}
	return fmt.Sprintf("%s...[%d字符]", string(runes[:keep]), len(runes))
}

func openBrowser(target string) {
	switch runtime.GOOS {
	case "windows":
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Start()
	case "darwin":
		_ = exec.Command("open", target).Start()
	default:
		if xdg, err := exec.LookPath("xdg-open"); err == nil {
			_ = exec.Command(xdg, target).Start()
		}
	}
}

func resolveExpiry(data map[string]any) string {
	if v, ok := data["expires_at"].(string); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	if ts, ok := floatField(data, "expires_at"); ok && ts > 0 {
		seconds := ts
		if ts > 1e11 {
			seconds = ts / 1000
		}
		return time.Unix(int64(seconds), 0).Format("2006-01-02T15:04:05")
	}
	if inc, ok := floatField(data, "expires_in"); ok && inc > 0 {
		return time.Now().Add(time.Duration(inc) * time.Second).Format("2006-01-02T15:04:05")
	}
	return ""
}

type userInfo struct {
	ID    string
	Name  string
	Email string
	Phone string
}

func pickString(data map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := data[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func fetchUserinfo(token string) userInfo {
	headers := http.Header{}
	headers.Set("Accept", "application/json")
	headers.Set("Authorization", "Bearer "+token)
	resp, err := doRequest("GET", openAPIBase+"/api/v1/userinfo", headers, nil, 15*time.Second)
	if err != nil {
		logWarn("读取账号信息失败: %v", err)
		return userInfo{}
	}
	defer resp.Body.Close()
	var data any
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		logWarn("读取账号信息失败: %v", err)
		return userInfo{}
	}
	m := jsonMap(data)
	if m == nil {
		return userInfo{}
	}
	return userInfo{
		ID:    pickString(m, "id", "user_id", "uid"),
		Name:  pickString(m, "name", "username", "user_name"),
		Email: pickString(m, "email"),
		Phone: pickString(m, "security_mobile"),
	}
}

func pollDeviceToken(nonce, verifier string, timeoutSeconds int) (map[string]any, error) {
	pollURL := openAPIBase + "/api/v1/deviceToken/poll?" + url.Values{
		"nonce":            {nonce},
		"verifier":         {verifier},
		"challenge_method": {"S256"},
	}.Encode()
	wait := timeoutSeconds
	if wait < 1 {
		wait = 1
	}
	deadline := time.Now().Add(time.Duration(wait) * time.Second)
	failures := 0
	for time.Now().Before(deadline) {
		headers := http.Header{}
		headers.Set("Accept", "application/json")
		resp, err := doRequest("GET", pollURL, headers, nil, 15*time.Second)
		if err == nil {
			var data any
			decodeErr := json.NewDecoder(resp.Body).Decode(&data)
			status := resp.StatusCode
			if resp.Body != nil {
				resp.Body.Close()
			}
			if status == http.StatusNotFound {
				failures = 0
			} else if status < 200 || status >= 300 {
				msg := ""
				if decodeErr == nil {
					if m := jsonMap(data); m != nil {
						msg = strField(m, "errorCode", "message")
					}
				}
				if msg == "" {
					msg = http.StatusText(status)
				}
				return nil, fmt.Errorf("登录服务返回异常 HTTP %d: %s", status, msg)
			} else {
				failures = 0
				if decodeErr == nil {
					if m := jsonMap(data); m != nil {
						token := strField(m, "token", "device_token")
						refresh := strField(m, "refresh_token")
						if token != "" && refresh != "" {
							return m, nil
						}
					}
				}
			}
		} else {
			failures++
			if failures >= devicePollFails {
				return nil, fmt.Errorf("无法连接登录服务: %v", err)
			}
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		sleep := devicePollInt
		if remaining < sleep {
			sleep = remaining
		}
		time.Sleep(sleep)
	}
	return nil, errors.New("等待登录确认超时,请重新发起")
}

func loginAndSave(configPath, name string, noBrowser bool, timeoutSeconds int) (map[string]any, error) {
	cfg, err := loadConfigForLogin(configPath)
	if err != nil {
		return nil, err
	}
	accounts := cfg.accounts()

	var target map[string]any
	for _, a := range accounts {
		if name != "" && strField(a, "name") == name {
			target = a
			break
		}
	}
	machineID := ""
	if target != nil {
		machineID = normalizeMachineID(strField(target, "machineId"))
	}
	if machineID == "" {
		for _, a := range accounts {
			if id := normalizeMachineID(strField(a, "machineId")); id != "" {
				machineID = id
				break
			}
		}
	}
	if machineID == "" {
		machineID = randomUUID()
	}

	verifier, challenge := pkcePair()
	nonce := randomNonce()
	loginURL := buildLoginURL(nonce, challenge, machineID)
	fmt.Println("请在浏览器中打开以下链接完成 Qoder 登录(短信/扫码/账号登录均可):")
	fmt.Println(loginURL)
	fmt.Printf("正在等待登录确认(最长 %d 秒)…\n", timeoutSeconds)
	if !noBrowser {
		openBrowser(loginURL)
	}

	payload, err := pollDeviceToken(nonce, verifier, timeoutSeconds)
	if err != nil {
		return nil, err
	}
	token := strField(payload, "token", "device_token")
	user := fetchUserinfo(token)
	merged, err := storeDeviceAccount(cfg, configPath, name, payload, user, machineID)
	if err != nil {
		return nil, err
	}
	fmt.Printf("登录成功: %s | token %s | 已写入 %s\n", strField(merged, "name"), maskToken(token), configPath)
	return merged, nil
}

// storeDeviceAccount 把 device flow 拿到的凭证合并进配置(同名或同 userId 更新,否则追加)。
func storeDeviceAccount(cfg *Config, configPath, name string, payload map[string]any, user userInfo, machineID string) (map[string]any, error) {
	accounts := cfg.accounts()
	token := strField(payload, "token", "device_token")
	refresh := strField(payload, "refresh_token")

	var target map[string]any
	for _, a := range accounts {
		if name != "" && strField(a, "name") == name {
			target = a
			break
		}
	}
	display := name
	if display == "" {
		display = user.Name
	}
	if display == "" {
		display = user.ID
	}
	if display == "" {
		display = fmt.Sprintf("账号%d", len(accounts)+1)
	}

	existing := target
	if existing == nil && user.ID != "" {
		for _, a := range accounts {
			if strField(a, "userId") == user.ID {
				existing = a
				break
			}
		}
	}
	if existing == nil && name == "" {
		for _, a := range accounts {
			if strField(a, "name") == display {
				existing = a
				break
			}
		}
	}

	recordName := display
	if existing != nil && name == "" {
		recordName = strField(existing, "name")
		if recordName == "" {
			recordName = display
		}
	}
	record := map[string]any{
		"name":          recordName,
		"enabled":       true,
		"token":         token,
		"tokenType":     "accessToken",
		"refreshToken":  refresh,
		"clientVersion": appVersion,
		"source":        "login",
	}
	if existing != nil {
		record["enabled"] = boolField(existing, "enabled", true)
	}
	if user.ID != "" {
		record["userId"] = user.ID
	}
	if user.Email != "" {
		record["email"] = user.Email
	}
	if exp := resolveExpiry(payload); exp != "" {
		record["expiresAt"] = exp
	}

	var merged map[string]any
	if existing != nil {
		for k, v := range record {
			existing[k] = v
		}
		if normalizeMachineID(strField(existing, "machineId")) == "" {
			existing["machineId"] = machineID
		}
		merged = existing
	} else {
		record["machineId"] = machineID
		cfg.raw["accounts"] = append(cfg.raw["accounts"].([]any), record)
		merged = record
	}
	if err := saveJSONAtomic(configPath, cfg.raw); err != nil {
		return nil, fmt.Errorf("配置写入失败: %w", err)
	}
	_ = os.Chmod(configPath, 0o600)
	return merged, nil
}

// pollDeviceTokenOnce 对 device flow 轮询一次: pending / done / error。
func pollDeviceTokenOnce(nonce, verifier string) (map[string]any, bool, error) {
	pollURL := openAPIBase + "/api/v1/deviceToken/poll?" + url.Values{
		"nonce":            {nonce},
		"verifier":         {verifier},
		"challenge_method": {"S256"},
	}.Encode()
	headers := http.Header{}
	headers.Set("Accept", "application/json")
	resp, err := doRequest("GET", pollURL, headers, nil, 15*time.Second)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var data any
		_ = json.NewDecoder(resp.Body).Decode(&data)
		msg := ""
		if m := jsonMap(data); m != nil {
			msg = strField(m, "errorCode", "message")
		}
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return nil, false, fmt.Errorf("登录服务返回异常 HTTP %d: %s", resp.StatusCode, msg)
	}
	var data any
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, false, nil
	}
	m := jsonMap(data)
	if m == nil {
		return nil, false, nil
	}
	token := strField(m, "token", "device_token")
	refresh := strField(m, "refresh_token")
	if token != "" && refresh != "" {
		return m, true, nil
	}
	return nil, false, nil
}
