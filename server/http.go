package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	clientType      = "10"
	appVersion      = "0.6.2"
	machineOS       = "x86_64_win32"
	authClientID    = "732aef47-9cf2-46a2-95fe-4cebb5d0d1fa"
	authBizVariant  = "qoder"
	httpTimeout     = 30 * time.Second
	retryTotal      = 3
	retryBaseDelay  = 2 * time.Second
	devicePollInt   = time.Second
	deviceLoginWait = 300
	devicePollFails = 5
)

var (
	gatewayBase       = "https://gateway.qoder.com.cn"
	openAPIBase       = "https://openapi.qoder.com.cn"
	authBase          = "https://qoder.cn"
	businessBusyCodes = map[int]bool{503: true, 429: true}
	httpClient        = &http.Client{Timeout: httpTimeout}
)

func buildHeaders(account map[string]any) (http.Header, error) {
	token := strField(account, "token")
	if token == "" {
		return nil, fmt.Errorf("[配置错误] 账号 %s 缺少 token", accountName(account))
	}
	version := strField(account, "clientVersion")
	if version == "" {
		version = appVersion
	}
	h := http.Header{}
	h.Set("Accept", "application/json")
	h.Set("Authorization", "Bearer "+token)
	h.Set("Cosy-ClientType", clientType)
	h.Set("User-Agent", "Qoder")
	h.Set("Cosy-Version", version)
	h.Set("Cosy-MachineOS", machineOS)
	optional := []struct {
		header string
		field  string
	}{
		{"Cosy-MachineHostname", "machineHostname"},
		{"Cosy-MachineId", "machineId"},
		{"Cosy-MachineToken", "machineToken"},
		{"Cosy-MachineCode", "machineCode"},
		{"Cosy-MachineType", "machineType"},
	}
	for _, item := range optional {
		if v := strField(account, item.field); v != "" {
			h.Set(item.header, v)
		}
	}
	if h.Get("Cosy-MachineHostname") == "" {
		if hostname, err := os.Hostname(); err == nil {
			hostname = strings.TrimSpace(hostname)
			printable := hostname != ""
			for _, r := range hostname {
				if r < 0x20 || r > 0x7E {
					printable = false
					break
				}
			}
			if printable {
				h.Set("Cosy-MachineHostname", hostname)
			}
		}
	}
	return h, nil
}

func doRequest(method, url string, headers http.Header, body []byte, timeout time.Duration) (*http.Response, error) {
	ctx := context.Background()
	if timeout > 0 && timeout != httpTimeout {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	var reader io.Reader
	if body != nil {
		reader = strings.NewReader(string(body))
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, err
	}
	for k, vals := range headers {
		for _, v := range vals {
			req.Header.Set(k, v)
		}
	}
	return httpClient.Do(req)
}

func readJSONBody(resp *http.Response) (any, error) {
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var data any
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	return data, nil
}

func jsonMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

// httpGetJSON GET + 网络错误指数退避重试;HTTP 4xx/5xx 原样返回状态码。
func httpGetJSON(url string, headers http.Header) (int, map[string]any, error) {
	var lastErr error
	for attempt := 0; attempt < retryTotal; attempt++ {
		resp, err := doRequest("GET", url, headers, nil, httpTimeout)
		if err == nil {
			status := resp.StatusCode
			data, parseErr := readJSONBody(resp)
			if parseErr == nil {
				return status, jsonMap(data), nil
			}
			err = parseErr
		}
		lastErr = err
		if attempt < retryTotal-1 {
			delay := retryBaseDelay*time.Duration(1<<uint(attempt)) + time.Duration(rand.Float64()*float64(time.Second))
			logWarn("GET %s 网络错误(%v),%.1fs 后重试", url, err, delay.Seconds())
			time.Sleep(delay)
		}
	}
	return 0, nil, fmt.Errorf("GET %s 连续 %d 次失败: %v", url, retryTotal, lastErr)
}

// httpPostJSON 领取用的 POST(空请求体,与客户端 iframe 行为一致),不做网络级重试。
func httpPostJSON(url string, headers http.Header) (int, map[string]any, error) {
	resp, err := doRequest("POST", url, headers, nil, httpTimeout)
	if err != nil {
		return 0, nil, err
	}
	data, parseErr := readJSONBody(resp)
	if parseErr != nil {
		return resp.StatusCode, nil, parseErr
	}
	return resp.StatusCode, jsonMap(data), nil
}
