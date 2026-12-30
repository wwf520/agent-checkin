package main

import (
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var errTokenExpired = errors.New("token expired")

func accountName(account map[string]any) string {
	if n := strField(account, "name", "userId"); n != "" {
		return n
	}
	return "?"
}

func fetchCredits(account map[string]any) (*float64, error) {
	headers, err := buildHeaders(account)
	if err != nil {
		return nil, err
	}
	creditsURL := openAPIBase + "/sash/api/v1/ai-conversations/credits-summary"
	status, data, err := httpGetJSON(creditsURL, headers)
	if err != nil {
		return nil, nil
	}
	if status == 401 {
		return nil, errTokenExpired
	}
	if status == 200 && data != nil {
		if v, ok := floatField(data, "totalCredits"); ok {
			return &v, nil
		}
	}
	return nil, nil
}

func campaignTitle(item map[string]any) string {
	placements := asMaps(item["placements"])
	for _, p := range placements {
		if strField(p, "type") != "POPUP" {
			continue
		}
		content := asMap(p["content"])
		if content == nil {
			continue
		}
		if zh := asMap(content["zh"]); zh != nil {
			if title := strField(zh, "title"); title != "" {
				return title
			}
		}
		if en := asMap(content["en"]); en != nil {
			if title := strField(en, "title"); title != "" {
				return title
			}
		}
	}
	if key := strField(item, "campaignKey", "campaignId"); key != "" {
		return key
	}
	return ""
}

func checkinAccount(account map[string]any, dryRun bool) RunResult {
	name := accountName(account)
	result := RunResult{Name: name, Status: "error", Rewards: []Reward{}}
	if !boolField(account, "enabled", true) {
		result.Status = "disabled"
		return result
	}
	headers, err := buildHeaders(account)
	if err != nil {
		result.Message = err.Error()
		return result
	}

	creditsBefore, cerr := fetchCredits(account)
	if errors.Is(cerr, errTokenExpired) {
		result.Status = "unauthorized"
		result.Message = "token 已失效,请更新凭证"
		return result
	}

	campaignsURL := gatewayBase + "/sash/api/v1/me/campaigns"
	status, data, err := httpGetJSON(campaignsURL, headers)
	if err != nil {
		result.Message = "ConnectionError: " + err.Error()
		return result
	}
	if status == 401 {
		result.Status = "unauthorized"
		result.Message = "token 已失效,请更新凭证"
		return result
	}
	if status != 200 || data == nil {
		result.Message = fmt.Sprintf("campaigns 接口异常 HTTP %d", status)
		return result
	}

	items := asMaps(data["campaigns"])
	claimable := make([]map[string]any, 0)
	for _, c := range items {
		if strField(c, "actionType") == "CLAIM_BENEFIT" && strings.ToUpper(strField(c, "claimStatus")) == "CLAIMABLE" {
			claimable = append(claimable, c)
		}
	}
	if len(claimable) == 0 {
		claimedTitles := make([]string, 0)
		for _, c := range items {
			if strField(c, "actionType") == "CLAIM_BENEFIT" {
				claimedTitles = append(claimedTitles, fmt.Sprintf("%s(领取状态:%s)", campaignTitle(c), strField(c, "claimStatus")))
			}
		}
		if len(claimedTitles) > 0 {
			result.Status = "already"
			result.Message = strings.Join(claimedTitles, "; ")
		} else {
			result.Status = "no_campaign"
			result.Message = "当前没有可领取的活动"
		}
		result.CreditsBefore = creditsBefore
		return result
	}

	rewards := make([]Reward, 0)
	for _, item := range claimable {
		cid := strField(item, "campaignId")
		title := campaignTitle(item)
		if title == "" {
			title = cid
		}
		if dryRun {
			rewards = append(rewards, Reward{Campaign: title, DryRun: true})
			continue
		}
		claimURL := fmt.Sprintf("%s/sash/api/v1/me/campaigns/%s/claim", gatewayBase, url.PathEscape(cid))
		claimStatus, claimData := claimWithBusyRetry(claimURL, headers)
		reward := Reward{Campaign: title}
		if claimStatus == 200 {
			var amount any
			benefit := asMap(item["benefit"])
			if benefit != nil {
				amount = benefit["amount"]
			}
			if claimData != nil {
				dataBenefit := asMap(claimData["benefit"])
				if dataBenefit == nil {
					dataBenefit = benefit
				}
				if dataBenefit != nil {
					if v, ok := dataBenefit["amount"]; ok {
						amount = v
					}
				}
			}
			reward.Amount = amount
			reward.Claimed = true
			rewards = append(rewards, reward)
		} else if claimStatus == 409 || claimStatus == 400 || alreadyClaimed(claimData) {
			reward.Already = true
			rewards = append(rewards, reward)
		} else {
			reward.Error = fmt.Sprintf("HTTP %d: %s", claimStatus, errorMessage(claimData))
			rewards = append(rewards, reward)
		}
	}
	result.Rewards = rewards

	anyClaimed, anyError, allAlready := false, false, len(rewards) > 0
	for _, r := range rewards {
		if r.Claimed {
			anyClaimed = true
		}
		if r.Error != "" {
			anyError = true
		}
		if !r.Already {
			allAlready = false
		}
	}

	switch {
	case anyClaimed:
		time.Sleep(2 * time.Second)
		creditsAfter, err := fetchCredits(account)
		if err != nil && errors.Is(err, errTokenExpired) {
			creditsAfter = nil
		}
		result.CreditsBefore = creditsBefore
		result.CreditsAfter = creditsAfter
		result.Status = "claimed"
		parts := make([]string, 0)
		for _, r := range rewards {
			if r.Claimed {
				parts = append(parts, fmt.Sprintf("%s +%s Credits", r.Campaign, amountString(r.Amount)))
			}
		}
		result.Message = strings.Join(parts, "; ")
	case allAlready:
		result.Status = "already"
		result.Message = "今日已在其他端领取"
	case anyError:
		result.Status = "error"
		parts := make([]string, 0)
		for _, r := range rewards {
			if r.Error != "" {
				parts = append(parts, r.Error)
			}
		}
		result.Message = strings.Join(parts, "; ")
	default:
		if dryRun {
			result.Status = "dry_run"
		} else {
			result.Status = "no_campaign"
		}
	}
	return result
}

func amountString(v any) string {
	switch n := v.(type) {
	case nil:
		return "?"
	case float64:
		return strconv.FormatFloat(n, 'f', -1, 64)
	case int:
		return strconv.Itoa(n)
	case string:
		return n
	default:
		return fmt.Sprint(n)
	}
}

func claimWithBusyRetry(claimURL string, headers http.Header) (int, map[string]any) {
	maxAttempts := 3
	var status int
	var data map[string]any
	for attempt := 0; attempt < maxAttempts; attempt++ {
		var err error
		status, data, err = httpPostJSON(claimURL, headers)
		if err != nil {
			logWarn("claim 网络异常(%v),复查活动状态", err)
			return 0, nil
		}
		if status == 200 || !businessBusyCodes[status] {
			break
		}
		if attempt < maxAttempts-1 {
			delay := time.Duration(5*(attempt+1)+rand.Intn(2)) * time.Second
			logInfo("claim HTTP %d(限流/繁忙),%.1fs 后重试", status, delay.Seconds())
			time.Sleep(delay)
		}
	}
	return status, data
}

func alreadyClaimed(data map[string]any) bool {
	if data == nil {
		return false
	}
	code := strField(data, "errorCode", "code")
	if strings.Contains(strings.ToUpper(code), "ALREADY") {
		return true
	}
	return strings.EqualFold(strField(data, "claimStatus"), "CLAIMED")
}

func errorMessage(data map[string]any) string {
	if data == nil {
		return "None"
	}
	if s := strField(data, "errorCode", "message"); s != "" {
		runes := []rune(s)
		if len(runes) > 200 {
			s = string(runes[:200])
		}
		return s
	}
	s := fmt.Sprint(data)
	runes := []rune(s)
	if len(runes) > 200 {
		s = string(runes[:200])
	}
	return s
}

func runAll(cfg *Config, dryRun bool, statePath string) RunSummary {
	state := loadState(statePath)
	results := make([]RunResult, 0, len(cfg.accounts()))
	for _, account := range cfg.accounts() {
		name := accountName(account)
		if !boolField(account, "enabled", true) {
			results = append(results, RunResult{Name: name, Status: "disabled"})
			continue
		}
		logInfo("== 账号[%s] 开始签到 ==", name)
		res := checkinAccount(account, dryRun)
		logInfo("== 账号[%s] 结果: %s %s ==", res.Name, res.Status, res.Message)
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
		logWarn("状态文件写入失败(不影响签到结果): %v", err)
	}
	sendNotify(cfg.notify(), summary)
	return summary
}

func formatSummary(summary RunSummary) (string, string) {
	title := fmt.Sprintf("Qoder 签到:%d 成功/%d 跳过/%d 失败", summary.Claimed, summary.Already, summary.Failed)
	if summary.DryRun {
		title += "(试运行)"
	}
	lines := make([]string, 0, len(summary.Results))
	for _, r := range summary.Results {
		lines = append(lines, strings.TrimSpace(fmt.Sprintf("[%s] %s %s", r.Status, r.Name, r.Message)))
	}
	return title, strings.Join(lines, "\n")
}

func printStatus(cfg *Config, statePath string) {
	state := loadState(statePath)
	fmt.Println("最近一次运行:")
	if state.LastRun == nil {
		fmt.Println("  (从未运行)")
	} else {
		last := state.LastRun
		suffix := ""
		if last.DryRun {
			suffix = "  [试运行]"
		}
		fmt.Printf("  时间: %s%s\n", last.Time, suffix)
		for _, res := range last.Results {
			fmt.Printf("  [%s] %s %s\n", res.Status, res.Name, res.Message)
		}
	}
	fmt.Println("\n各账号最近状态:")
	for _, account := range cfg.accounts() {
		name := accountName(account)
		suffix := ""
		if !boolField(account, "enabled", true) {
			suffix = " (未启用)"
		}
		info, ok := state.Accounts[name]
		if ok {
			fmt.Printf("  %s%s: [%s] %s @ %s\n", name, suffix, info.Status, info.Message, info.Time)
		} else {
			fmt.Printf("  %s%s: (无记录)\n", name, suffix)
		}
	}
}
