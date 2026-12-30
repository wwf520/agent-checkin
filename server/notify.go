package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func sendNotify(cfg map[string]any, summary RunSummary) {
	title, content := formatSummary(summary)
	sendNotifyText(cfg, title, content, summary)
}

func sendNotifyText(cfg map[string]any, title, content string, summary any) {
	if cfg == nil || !boolField(cfg, "enabled", false) {
		return
	}
	kind := strings.ToLower(strField(cfg, "type"))
	var err error
	switch kind {
	case "serverchan":
		key := strField(cfg, "sendKey")
		target := fmt.Sprintf("https://sctapi.ftqq.com/%s.send", key)
		form := url.Values{"title": {title}, "desp": {content}}
		err = postNotify(target, []byte(form.Encode()), "application/x-www-form-urlencoded")
	case "wecom":
		target := strField(cfg, "webhook")
		payload, _ := json.Marshal(map[string]any{
			"msgtype": "text",
			"text":    map[string]any{"content": title + "\n" + content},
		})
		err = postNotify(target, payload, "application/json")
	case "telegram":
		token, chatID := strField(cfg, "botToken"), strField(cfg, "chatId")
		target := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", token)
		payload, _ := json.Marshal(map[string]any{
			"chat_id": chatID,
			"text":    title + "\n" + content,
		})
		err = postNotify(target, payload, "application/json")
	case "generic":
		target := strField(cfg, "webhook")
		payload, _ := json.Marshal(map[string]any{
			"title":   title,
			"content": content,
			"summary": summary,
		})
		err = postNotify(target, payload, "application/json")
	default:
		logWarn("未知通知类型: %s", kind)
		return
	}
	if err != nil {
		label := kind
		if label == "" {
			label = "webhook"
		}
		logWarn("通知发送失败(%s): %v", label, err)
		return
	}
	logInfo("通知已发送(%s)", kind)
}

func postNotify(target string, body []byte, contentType string) error {
	headers := http.Header{}
	headers.Set("Content-Type", contentType)
	resp, err := doRequest("POST", target, headers, body, 15*time.Second)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}
