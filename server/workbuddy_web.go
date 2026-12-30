package main

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type wbApiOverview struct {
	Accounts []apiAccount `json:"accounts"`
	Schedule apiSchedule  `json:"schedule"`
	Runs     []RunSummary `json:"runs"`
	LastRun  *RunSummary  `json:"lastRun,omitempty"`
	Checkin  struct {
		Running   bool   `json:"running"`
		LastError string `json:"lastError,omitempty"`
	} `json:"checkin"`
	Server struct {
		Now      string `json:"now"`
		Version  string `json:"version"`
		Timezone string `json:"timezone"`
		ConfigOK bool   `json:"configOk"`
	} `json:"server"`
}

func ensureWorkbuddyMap(cfg *Config) map[string]any {
	wb := asMap(cfg.raw["workbuddy"])
	if wb == nil {
		wb = map[string]any{}
		cfg.raw["workbuddy"] = wb
	}
	if _, ok := wb["accounts"].([]any); !ok {
		wb["accounts"] = []any{}
	}
	return wb
}

func (s *webServer) handleWorkbuddyOverview(w http.ResponseWriter, r *http.Request) {
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	state := loadState(s.wbStateFile())
	var out wbApiOverview
	out.Accounts = make([]apiAccount, 0)
	for idx, acc := range cfg.wbAccounts() {
		name := accountName(acc)
		token := strField(acc, "accessToken")
		item := apiAccount{
			Index:           idx,
			Name:            name,
			Enabled:         boolField(acc, "enabled", true),
			TokenMasked:     maskedValue(token),
			HasToken:        token != "",
			UID:             strField(acc, "uid"),
			Domain:          strField(acc, "domain"),
			HasRefreshToken: strField(acc, "refreshToken") != "",
			Source:          strField(acc, "source"),
		}
		if item.Source == "" {
			item.Source = "manual"
		}
		if info, ok := state.Accounts[name]; ok {
			item.LatestStatus = info.Status
			item.LatestMessage = info.Message
			item.LatestTime = info.Time
			item.CreditsAfter = info.CreditsAfter
			item.CreditsNow = info.CreditsNow
		} else if !item.Enabled {
			item.LatestStatus = "disabled"
		}
		out.Accounts = append(out.Accounts, item)
	}
	scheduleTime := wbScheduleTimeFromConfig(cfg)
	out.Schedule = apiSchedule{
		Time:    scheduleTime,
		NextRun: nextScheduledTime(scheduleTime, time.Now()).Format("2006-01-02T15:04:05"),
	}
	out.Runs = make([]RunSummary, 0, 20)
	for i := len(state.Runs) - 1; i >= 0 && len(out.Runs) < 20; i-- {
		out.Runs = append(out.Runs, state.Runs[i])
	}
	out.LastRun = state.LastRun

	s.wbRunMu.Lock()
	out.Checkin.Running = s.wbRunning
	out.Checkin.LastError = s.wbLastError
	s.wbRunMu.Unlock()

	now := time.Now()
	out.Server.Now = now.Format("2006-01-02T15:04:05")
	out.Server.Version = consoleVersion
	out.Server.Timezone = now.Format("MST")
	out.Server.ConfigOK = true
	writeJSON(w, http.StatusOK, out)
}

func (s *webServer) startWorkbuddyCheckin(source string) error {
	s.wbRunMu.Lock()
	if s.wbRunning {
		s.wbRunMu.Unlock()
		return errCheckinRunning
	}
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil {
		s.wbRunMu.Unlock()
		return err
	}
	if len(cfg.wbAccounts()) == 0 {
		s.wbRunMu.Unlock()
		return errWbNoAccounts
	}
	s.wbRunning = true
	s.wbLastError = ""
	s.wbRunMu.Unlock()

	statePath := s.wbStateFile()
	configPath := s.configPath
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				logError("WorkBuddy 签到异常: %v", rec)
				s.wbRunMu.Lock()
				s.wbLastError = fmt.Sprintf("签到异常: %v", rec)
				s.wbRunMu.Unlock()
			}
			s.wbRunMu.Lock()
			s.wbRunning = false
			s.wbRunMu.Unlock()
		}()
		logInfo("[WorkBuddy][%s] 开始签到", source)
		wbRunAll(cfg, false, statePath, func(acc map[string]any) {
			wbPersistTokens(configPath, acc)
		})
	}()
	return nil
}

func (s *webServer) handleWorkbuddyCheckin(w http.ResponseWriter, r *http.Request) {
	if err := s.startWorkbuddyCheckin("控制台手动"); err != nil {
		if errors.Is(err, errCheckinRunning) {
			writeErr(w, http.StatusConflict, "签到正在进行中")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"started": true})
}

func (s *webServer) handleWorkbuddyAddAccount(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name         string `json:"name"`
		Enabled      *bool  `json:"enabled"`
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
		UID          string `json:"uid"`
		Domain       string `json:"domain"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	token := strings.TrimSpace(req.AccessToken)
	if token == "" {
		writeErr(w, http.StatusBadRequest, "请填写 accessToken")
		return
	}
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	wb := ensureWorkbuddyMap(cfg)
	arr, _ := wb["accounts"].([]any)
	accounts := asMaps(wb["accounts"])
	name := strings.TrimSpace(req.Name)
	if name == "" {
		names := map[string]bool{}
		for _, a := range accounts {
			names[accountName(a)] = true
		}
		n := len(accounts) + 1
		for {
			name = fmt.Sprintf("WB账号%d", n)
			if !names[name] {
				break
			}
			n++
		}
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	record := map[string]any{
		"name":        name,
		"enabled":     enabled,
		"accessToken": token,
		"source":      "manual",
	}
	if v := strings.TrimSpace(req.RefreshToken); v != "" {
		record["refreshToken"] = v
	}
	if v := strings.TrimSpace(req.UID); v != "" {
		record["uid"] = v
	}
	if v := strings.TrimSpace(req.Domain); v != "" {
		record["domain"] = v
	}
	wb["accounts"] = append(arr, record)
	if err := s.saveConfigRaw(cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, "配置写入失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "index": len(arr)})
}

func (s *webServer) handleWorkbuddyUpdateAccount(w http.ResponseWriter, r *http.Request) {
	idx, err := strconv.Atoi(r.PathValue("idx"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "无效的账号索引")
		return
	}
	var req struct {
		Name         *string `json:"name"`
		Enabled      *bool   `json:"enabled"`
		AccessToken  *string `json:"accessToken"`
		RefreshToken *string `json:"refreshToken"`
		UID          *string `json:"uid"`
		Domain       *string `json:"domain"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	wb := asMap(cfg.raw["workbuddy"])
	if wb == nil {
		writeErr(w, http.StatusNotFound, "账号不存在")
		return
	}
	accounts := asMaps(wb["accounts"])
	if idx < 0 || idx >= len(accounts) {
		writeErr(w, http.StatusNotFound, "账号不存在")
		return
	}
	acc := accounts[idx]
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			writeErr(w, http.StatusBadRequest, "账号备注名不能为空")
			return
		}
		acc["name"] = name
	}
	if req.Enabled != nil {
		acc["enabled"] = *req.Enabled
	}
	if req.AccessToken != nil {
		if token := strings.TrimSpace(*req.AccessToken); token != "" {
			acc["accessToken"] = token
		}
	}
	if req.RefreshToken != nil {
		if token := strings.TrimSpace(*req.RefreshToken); token != "" {
			acc["refreshToken"] = token
		}
	}
	if req.UID != nil {
		setOrDeleteField(acc, "uid", *req.UID)
	}
	if req.Domain != nil {
		setOrDeleteField(acc, "domain", *req.Domain)
	}
	if err := s.saveConfigRaw(cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, "配置写入失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *webServer) handleWorkbuddyDeleteAccount(w http.ResponseWriter, r *http.Request) {
	idx, err := strconv.Atoi(r.PathValue("idx"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "无效的账号索引")
		return
	}
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	wb := asMap(cfg.raw["workbuddy"])
	if wb == nil {
		writeErr(w, http.StatusNotFound, "账号不存在")
		return
	}
	arr, _ := wb["accounts"].([]any)
	if idx < 0 || idx >= len(arr) {
		writeErr(w, http.StatusNotFound, "账号不存在")
		return
	}
	wb["accounts"] = append(arr[:idx], arr[idx+1:]...)
	if err := s.saveConfigRaw(cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, "配置写入失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *webServer) handleWorkbuddySettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ScheduleTime string `json:"scheduleTime"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	schedule, ok := normalizeTimeHHMM(req.ScheduleTime)
	if !ok {
		writeErr(w, http.StatusBadRequest, "时间格式应为 HH:MM，例如 09:05")
		return
	}
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	wb := ensureWorkbuddyMap(cfg)
	sched := asMap(wb["schedule"])
	if sched == nil {
		sched = map[string]any{}
		wb["schedule"] = sched
	}
	sched["time"] = schedule
	if err := s.saveConfigRaw(cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, "配置写入失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "scheduleTime": schedule})
}
