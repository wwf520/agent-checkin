package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	wbStatusPath   = "/v2/billing/meter/checkin-activity-status"
	wbClaimPath    = "/v2/billing/meter/daily-checkin"
	wbRefreshPath  = "/v2/plugin/auth/token/refresh"
	wbResourcePath = "/v2/billing/meter/get-user-resource"
	wbDefaultTime  = "09:05"
)

var wbPersistMu sync.Mutex

var (
	wbEndpoint       = "https://copilot.tencent.com"
	errWbNoAccounts  = errors.New("还没有 WorkBuddy 账号，请先添加")
	wbNoActivityName = "每日签到"
)

func (c *Config) wbAccounts() []map[string]any {
	if c == nil || c.raw == nil {
		return nil
	}
	wb := asMap(c.raw["workbuddy"])
	if wb == nil {
		return nil
	}
	return asMaps(wb["accounts"])
}

func wbScheduleTimeFromConfig(cfg *Config) string {
	if cfg != nil {
		if wb := asMap(cfg.raw["workbuddy"]); wb != nil {
			if sched := asMap(wb["schedule"]); sched != nil {
				if raw := strField(sched, "time"); raw != "" {
					if normalized, ok := normalizeTimeHHMM(raw); ok {
						return normalized
					}
				}
			}
		}
	}
	return wbDefaultTime
}

func wbHeaders(acc map[string]any) (http.Header, error) {
	token := strField(acc, "accessToken")
	if token == "" {
		return nil, fmt.Errorf("[配置错误] WorkBuddy 账号 %s 缺少 accessToken", accountName(acc))
	}
	h := http.Header{}
	h.Set("Accept", "application/json")
	h.Set("Content-Type", "application/json")
	h.Set("Authorization", "Bearer "+token)
	if uid := strField(acc, "uid"); uid != "" {
		h.Set("X-User-Id", uid)
	}
	if domain := strField(acc, "domain"); domain != "" {
		h.Set("X-Domain", domain)
	}
	return h, nil
}

func wbPostJSON(path string, headers http.Header) (int, map[string]any, error) {
	resp, err := doRequest("POST", wbEndpoint+path, headers, []byte("{}"), 20*time.Second)
	if err != nil {
		return 0, nil, err
	}
	data, parseErr := readJSONBody(resp)
	if parseErr != nil {
		return resp.StatusCode, nil, parseErr
	}
	return resp.StatusCode, jsonMap(data), nil
}

func wbOK(status int, payload map[string]any) bool {
	if status != http.StatusOK {
		return false
	}
	if payload == nil {
		return true
	}
	if code, ok := floatField(payload, "code"); ok && code != 0 {
		return false
	}
	return true
}

func wbAuthFailed(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden
}

func wbErrorText(payload map[string]any) string {
	if payload == nil {
		return "None"
	}
	if s := strField(payload, "msg", "message", "errorMessage", "errorCode"); s != "" {
		runes := []rune(s)
		if len(runes) > 200 {
			s = string(runes[:200])
		}
		return s
	}
	s := fmt.Sprint(payload)
	runes := []rune(s)
	if len(runes) > 200 {
		s = string(runes[:200])
	}
	return s
}

func wbAlreadyClaimed(payload map[string]any) bool {
	if payload == nil {
		return false
	}
	text := strings.ToUpper(strField(payload, "msg", "message", "errorCode", "code"))
	return strings.Contains(text, "ALREADY") || strings.Contains(text, "已领") || strings.Contains(text, "已签")
}

func wbCredit(data map[string]any, keys ...string) (float64, bool) {
	for _, key := range keys {
		if v, ok := floatField(data, key); ok {
			return v, true
		}
	}
	return 0, false
}

func floatPtr(v float64, ok bool) *float64 {
	if !ok {
		return nil
	}
	return &v
}

func wbRefreshTokens(acc map[string]any) bool {
	refresh := strField(acc, "refreshToken")
	if refresh == "" {
		return false
	}
	h := http.Header{}
	h.Set("Accept", "application/json")
	h.Set("Content-Type", "application/json")
	h.Set("X-Refresh-Token", refresh)
	h.Set("X-Auth-Refresh-Source", "plugin")
	if uid := strField(acc, "uid"); uid != "" {
		h.Set("X-User-Id", uid)
	}
	if domain := strField(acc, "domain"); domain != "" {
		h.Set("X-Domain", domain)
	}
	resp, err := doRequest("POST", wbEndpoint+wbRefreshPath, h, []byte("{}"), 20*time.Second)
	if err != nil {
		logWarn("WorkBuddy token 续期网络错误: %v", err)
		return false
	}
	data, parseErr := readJSONBody(resp)
	payload := jsonMap(data)
	if parseErr != nil || !wbOK(resp.StatusCode, payload) {
		logWarn("WorkBuddy token 续期失败 HTTP %d", resp.StatusCode)
		return false
	}
	next := asMap(payload["data"])
	token := strField(next, "accessToken")
	if token == "" {
		return false
	}
	acc["accessToken"] = token
	if nextRefresh := strField(next, "refreshToken"); nextRefresh != "" {
		acc["refreshToken"] = nextRefresh
	}
	logInfo("WorkBuddy 账号[%s] token 已自动续期", accountName(acc))
	return true
}

// wbFetchCredits 查询 WorkBuddy 账号当前剩余积分（只统计 CapacityUnit=credits 的有效套餐）。
func wbFetchCredits(acc map[string]any, persist func(acc map[string]any)) (*float64, error) {
	headers, err := wbHeaders(acc)
	if err != nil {
		return nil, err
	}
	call := func() (int, map[string]any, error) {
		body, _ := json.Marshal(map[string]any{
			"PageNumber":               1,
			"PageSize":                 200,
			"ProductCode":              "p_tcaca",
			"Status":                   []int{0, 3},
			"PackageEndTimeRangeBegin": time.Now().Format("2006-01-02 15:04:05"),
			"PackageEndTimeRangeEnd":   "2127-01-01 00:00:00",
		})
		resp, callErr := doRequest("POST", wbEndpoint+wbResourcePath, headers, body, 20*time.Second)
		if callErr != nil {
			return 0, nil, callErr
		}
		data, parseErr := readJSONBody(resp)
		if parseErr != nil {
			return resp.StatusCode, nil, parseErr
		}
		return resp.StatusCode, jsonMap(data), nil
	}
	status, payload, err := call()
	if wbAuthFailed(status) && wbRefreshTokens(acc) {
		if persist != nil {
			persist(acc)
		}
		if h, err2 := wbHeaders(acc); err2 == nil {
			headers = h
		}
		status, payload, err = call()
	}
	if err != nil {
		return nil, err
	}
	if wbAuthFailed(status) {
		return nil, errTokenExpired
	}
	if !wbOK(status, payload) {
		return nil, fmt.Errorf("积分接口异常 HTTP %d: %s", status, wbErrorText(payload))
	}
	data := asMap(payload["data"])
	respNode := asMap(data["Response"])
	dataNode := asMap(respNode["Data"])
	if dataNode == nil {
		dataNode = respNode
	}
	if dataNode == nil {
		dataNode = data
	}
	items := asMaps(dataNode["Accounts"])
	total := 0.0
	for _, item := range items {
		if v, ok := floatField(item, "Status"); ok && v != 0 {
			continue
		}
		unit := strField(item, "CapacityUnit")
		if unit == "" {
			unit = strField(item, "OriginUnit")
		}
		if unit != "" && !strings.EqualFold(unit, "credits") {
			continue
		}
		remain, _ := floatField(item, "CapacityRemain")
		if remain > 0 {
			total += remain
		}
	}
	return &total, nil
}

func wbStatusMessage(activity, lead string, todayCredit float64, hasCredit bool, totalCredit float64, hasTotal bool, streak float64) string {
	msg := activity + " " + lead
	if hasCredit {
		msg += fmt.Sprintf(" +%s 积分", amountString(todayCredit))
	}
	if hasTotal {
		msg += fmt.Sprintf("，累计 %s", amountString(totalCredit))
	}
	if streak > 0 {
		msg += fmt.Sprintf("，连续 %d 天", int(streak))
	}
	return msg
}

func wbCheckinAccount(acc map[string]any, dryRun bool, persist func(acc map[string]any)) RunResult {
	name := accountName(acc)
	result := RunResult{Name: name, Status: "error", Rewards: []Reward{}}
	if !boolField(acc, "enabled", true) {
		result.Status = "disabled"
		return result
	}
	headers, err := wbHeaders(acc)
	if err != nil {
		result.Message = err.Error()
		return result
	}
	refresh := func() bool {
		if !wbRefreshTokens(acc) {
			return false
		}
		if persist != nil {
			persist(acc)
		}
		if h, err2 := wbHeaders(acc); err2 == nil {
			headers = h
		}
		return true
	}
	call := func(path string) (int, map[string]any, error) {
		status, payload, callErr := wbPostJSON(path, headers)
		if wbAuthFailed(status) && refresh() {
			status, payload, callErr = wbPostJSON(path, headers)
		}
		return status, payload, callErr
	}

	status, payload, callErr := call(wbStatusPath)
	if callErr != nil {
		result.Message = "ConnectionError: " + callErr.Error()
		return result
	}
	if wbAuthFailed(status) {
		result.Status = "unauthorized"
		result.Message = "accessToken 已失效，请更新凭证或填写 refreshToken"
		return result
	}
	if !wbOK(status, payload) {
		result.Message = fmt.Sprintf("状态接口异常 HTTP %d: %s", status, wbErrorText(payload))
		return result
	}

	data := asMap(payload["data"])
	checked := boolField(data, "today_checked_in", false)
	active := boolField(data, "active", true)
	todayCredit, hasCredit := wbCredit(data, "today_credit", "daily_credit")
	totalCredit, hasTotal := wbCredit(data, "total_credits")
	streak, _ := floatField(data, "streak_days")
	activity := strField(data, "activity_name", "theme_name")
	if activity == "" {
		activity = wbNoActivityName
	}
	result.CreditsBefore = floatPtr(totalCredit, hasTotal)

	if checked {
		result.Status = "already"
		result.CreditsAfter = floatPtr(totalCredit, hasTotal)
		result.Rewards = []Reward{{Campaign: activity, Amount: todayCredit, Already: true}}
		if !hasCredit {
			result.Rewards[0].Amount = nil
		}
		result.Message = wbStatusMessage(activity, "今日已领取", todayCredit, hasCredit, totalCredit, hasTotal, streak)
		return result
	}
	if !active {
		result.Status = "no_campaign"
		result.Message = "当前没有进行中的签到活动"
		return result
	}
	if dryRun {
		result.Status = "dry_run"
		var amount any
		if hasCredit {
			amount = todayCredit
		}
		result.Rewards = []Reward{{Campaign: activity, Amount: amount, DryRun: true}}
		result.Message = fmt.Sprintf("%s 可领取 +%s 积分", activity, amountString(amount))
		return result
	}

	claimStatus, claimPayload, claimErr := call(wbClaimPath)
	if claimErr != nil {
		result.Message = "ConnectionError: " + claimErr.Error()
		return result
	}
	if wbAuthFailed(claimStatus) {
		result.Status = "unauthorized"
		result.Message = "accessToken 已失效，请更新凭证或填写 refreshToken"
		return result
	}
	if !wbOK(claimStatus, claimPayload) {
		if wbAlreadyClaimed(claimPayload) {
			result.Status = "already"
			result.CreditsAfter = floatPtr(totalCredit, hasTotal)
			result.Message = "今日已在其他端领取"
			return result
		}
		result.Message = fmt.Sprintf("领取接口异常 HTTP %d: %s", claimStatus, wbErrorText(claimPayload))
		return result
	}

	statusAfter, payloadAfter, errAfter := wbPostJSON(wbStatusPath, headers)
	if errAfter == nil && wbOK(statusAfter, payloadAfter) {
		if after := asMap(payloadAfter["data"]); after != nil {
			data = after
		}
	}
	if !boolField(data, "today_checked_in", false) {
		result.Status = "error"
		result.Message = "接口返回成功但状态仍为未签到，请稍后重试"
		return result
	}
	if v, ok := wbCredit(data, "today_credit", "daily_credit"); ok {
		todayCredit, hasCredit = v, true
	}
	if v, ok := wbCredit(data, "total_credits"); ok {
		totalCredit, hasTotal = v, true
	}
	if v, ok := floatField(data, "streak_days"); ok {
		streak = v
	}
	if v := strField(data, "activity_name", "theme_name"); v != "" {
		activity = v
	}

	result.Status = "claimed"
	result.CreditsAfter = floatPtr(totalCredit, hasTotal)
	var amount any
	if hasCredit {
		amount = todayCredit
	}
	result.Rewards = []Reward{{Campaign: activity, Amount: amount, Claimed: true}}
	result.Message = wbStatusMessage(activity, "领取成功", todayCredit, hasCredit, totalCredit, hasTotal, streak)
	return result
}

func wbRunAll(cfg *Config, dryRun bool, statePath string, persist func(acc map[string]any)) RunSummary {
	state := loadState(statePath)
	accounts := cfg.wbAccounts()
	results := make([]RunResult, 0, len(accounts))
	for _, acc := range accounts {
		name := accountName(acc)
		if !boolField(acc, "enabled", true) {
			results = append(results, RunResult{Name: name, Status: "disabled"})
			continue
		}
		logInfo("== WorkBuddy 账号[%s] 开始领取 ==", name)
		res := wbCheckinAccount(acc, dryRun, persist)
		logInfo("== WorkBuddy 账号[%s] 结果: %s %s ==", res.Name, res.Status, res.Message)
		results = append(results, res)
	}

	summary := RunSummary{
		Time:    time.Now().Format("2006-01-02T15:04:05"),
		DryRun:  dryRun,
		Results: results,
	}
	for _, r := range results {
		switch r.Status {
		case "claimed":
			summary.Claimed++
		case "already", "disabled", "no_campaign":
			summary.Already++
		case "error", "unauthorized":
			summary.Failed++
		}
	}

	if len(state.Runs) > 49 {
		state.Runs = state.Runs[len(state.Runs)-49:]
	}
	state.Runs = append(state.Runs, summary)
	state.LastRun = &summary
	for _, r := range results {
		state.Accounts[r.Name] = AccountState{
			Status:       r.Status,
			Message:      r.Message,
			CreditsAfter: r.CreditsAfter,
			Time:         summary.Time,
		}
	}
	if err := saveState(statePath, state); err != nil {
		logWarn("WorkBuddy 状态文件写入失败(不影响领取结果): %v", err)
	}
	title, content := formatWorkbuddySummary(summary)
	sendNotifyText(cfg.notify(), title, content, summary)
	return summary
}

func formatWorkbuddySummary(summary RunSummary) (string, string) {
	title := fmt.Sprintf("WorkBuddy 签到:%d 成功/%d 跳过/%d 失败", summary.Claimed, summary.Already, summary.Failed)
	if summary.DryRun {
		title += "(试运行)"
	}
	lines := make([]string, 0, len(summary.Results))
	for _, r := range summary.Results {
		lines = append(lines, strings.TrimSpace(fmt.Sprintf("[%s] %s %s", r.Status, r.Name, r.Message)))
	}
	return title, strings.Join(lines, "\n")
}

// wbPersistTokens 把刷新后的 token 写回 config.json 的 workbuddy.accounts。
func wbPersistTokens(configPath string, acc map[string]any) {
	wbPersistMu.Lock()
	defer wbPersistMu.Unlock()
	name := accountName(acc)
	token := strField(acc, "accessToken")
	refresh := strField(acc, "refreshToken")
	cfg, err := loadConfigForLogin(configPath)
	if err != nil {
		return
	}
	wb := asMap(cfg.raw["workbuddy"])
	if wb == nil {
		return
	}
	updated := false
	for _, a := range asMaps(wb["accounts"]) {
		if accountName(a) != name {
			continue
		}
		a["accessToken"] = token
		if refresh != "" {
			a["refreshToken"] = refresh
		}
		updated = true
		break
	}
	if !updated {
		return
	}
	if err := saveJSONAtomic(configPath, cfg.raw); err != nil {
		logWarn("WorkBuddy token 写回失败: %v", err)
		return
	}
	_ = os.Chmod(configPath, 0o600)
}
