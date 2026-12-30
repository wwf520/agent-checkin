package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed web
var webFiles embed.FS

const consoleVersion = "1.1.0"

var (
	errCheckinRunning = errors.New("签到正在进行中")
	timePattern       = regexp.MustCompile(`^(\d{1,2}):(\d{2})$`)
	notifyRequired    = map[string][]string{
		"serverchan": {"sendKey"},
		"wecom":      {"webhook"},
		"telegram":   {"botToken", "chatId"},
		"generic":    {"webhook"},
	}
	notifyFieldLabels = map[string]string{
		"sendKey":  "SendKey",
		"webhook":  "Webhook 地址",
		"botToken": "Bot Token",
		"chatId":   "Chat ID",
	}
)

type deviceFlow struct {
	ID        string
	Name      string
	Nonce     string
	Verifier  string
	MachineID string
	ExpiresAt time.Time
}

type webServer struct {
	configPath string
	statePath  string
	authPath   string
	logDir     string
	assets     fs.FS
	authMu     sync.RWMutex
	auth       *authConfig
	throttle   *loginThrottle

	runMu          sync.Mutex
	running        bool
	lastWebSummary *RunSummary
	lastWebError   string
	lastRunStarted time.Time

	wbRunMu     sync.Mutex
	wbRunning   bool
	wbLastError string

	flowsMu sync.Mutex
	flows   map[string]*deviceFlow

	wbFlowsMu sync.Mutex
	wbFlows   map[string]*wbLoginFlow
}

func (s *webServer) wbStateFile() string {
	if s.statePath == "" {
		return "workbuddy-state.json"
	}
	return filepath.Join(filepath.Dir(s.statePath), "workbuddy-state.json")
}

func runWebServer(addr, configPath, statePath, authPath, tlsCert, tlsKey string, scheduler bool) error {
	setupLogging(false)
	auth, err := loadAuthConfig(authPath)
	if err != nil {
		return err
	}
	assets, err := fs.Sub(webFiles, "web")
	if err != nil {
		return err
	}
	s := &webServer{
		configPath: configPath,
		statePath:  statePath,
		authPath:   authPath,
		logDir:     filepath.Join(executableDir(), "logs"),
		assets:     assets,
		auth:       auth,
		throttle:   newLoginThrottle(),
		flows:      map[string]*deviceFlow{},
		wbFlows:    map[string]*wbLoginFlow{},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if scheduler {
		go s.schedulerLoop(ctx)
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	logInfo("Web 控制台启动: %s (config=%s)", addr, configPath)
	if tlsCert != "" && tlsKey != "" {
		err = srv.ListenAndServeTLS(tlsCert, tlsKey)
	} else {
		err = srv.ListenAndServe()
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *webServer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.serveAsset("index.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /app.css", s.serveAsset("app.css", "text/css; charset=utf-8"))
	mux.HandleFunc("GET /app.js", s.serveAsset("app.js", "application/javascript; charset=utf-8"))

	mux.HandleFunc("GET /api/session", s.handleSession)
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", s.handleLogout)

	mux.HandleFunc("GET /api/overview", s.authed(s.handleOverview))
	mux.HandleFunc("POST /api/checkin", s.authed(s.handleCheckin))
	mux.HandleFunc("POST /api/accounts", s.authed(s.handleAddAccount))
	mux.HandleFunc("PUT /api/accounts/{idx}", s.authed(s.handleUpdateAccount))
	mux.HandleFunc("DELETE /api/accounts/{idx}", s.authed(s.handleDeleteAccount))
	mux.HandleFunc("POST /api/device/start", s.authed(s.handleDeviceStart))
	mux.HandleFunc("GET /api/device/status", s.authed(s.handleDeviceStatus))
	mux.HandleFunc("PUT /api/settings", s.authed(s.handleSettings))
	mux.HandleFunc("POST /api/password", s.authed(s.handlePassword))
	mux.HandleFunc("GET /api/logs", s.authed(s.handleLogs))

	mux.HandleFunc("GET /api/workbuddy/overview", s.authed(s.handleWorkbuddyOverview))
	mux.HandleFunc("POST /api/workbuddy/checkin", s.authed(s.handleWorkbuddyCheckin))
	mux.HandleFunc("POST /api/workbuddy/accounts", s.authed(s.handleWorkbuddyAddAccount))
	mux.HandleFunc("PUT /api/workbuddy/accounts/{idx}", s.authed(s.handleWorkbuddyUpdateAccount))
	mux.HandleFunc("DELETE /api/workbuddy/accounts/{idx}", s.authed(s.handleWorkbuddyDeleteAccount))
	mux.HandleFunc("PUT /api/workbuddy/settings", s.authed(s.handleWorkbuddySettings))
	mux.HandleFunc("POST /api/workbuddy/device/start", s.authed(s.handleWorkbuddyDeviceStart))
	mux.HandleFunc("GET /api/workbuddy/device/status", s.authed(s.handleWorkbuddyDeviceStatus))
	mux.HandleFunc("POST /api/credits/refresh", s.authed(s.handleCreditsRefresh))
	mux.HandleFunc("POST /api/workbuddy/credits/refresh", s.authed(s.handleWorkbuddyCreditsRefresh))

	var handler http.Handler = mux
	handler = sameOriginMutations(handler)
	handler = securityHeaders(handler)
	return handler
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; font-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func sameOriginMutations(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if r.Header.Get("X-Requested-With") != "qoder-web" {
				writeErr(w, http.StatusForbidden, "无效的请求来源")
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || !strings.EqualFold(u.Host, r.Host) {
					writeErr(w, http.StatusForbidden, "无效的请求来源")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil {
		return errors.New("请求格式错误")
	}
	return nil
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *webServer) authed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.currentUser(r); !ok {
			writeErr(w, http.StatusUnauthorized, "未登录或会话已过期")
			return
		}
		next(w, r)
	}
}

func (s *webServer) currentUser(r *http.Request) (string, bool) {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return "", false
	}
	s.authMu.RLock()
	auth := s.auth
	s.authMu.RUnlock()
	if auth == nil {
		return "", false
	}
	return verifySessionToken(auth, c.Value, time.Now())
}

func (s *webServer) serveAsset(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := fs.ReadFile(s.assets, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}

// ------------------------------------------------------------------ session

func (s *webServer) handleSession(w http.ResponseWriter, r *http.Request) {
	username, ok := s.currentUser(r)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true, "username": username})
}

func (s *webServer) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ip := clientIP(r)
	if wait := s.throttle.locked(ip); wait > 0 {
		writeErr(w, http.StatusTooManyRequests, fmt.Sprintf("尝试次数过多，请 %d 秒后再试", int(wait.Seconds())+1))
		return
	}
	s.authMu.RLock()
	auth := s.auth
	s.authMu.RUnlock()
	if auth == nil || !auth.verifyPassword(req.Password) {
		s.throttle.fail(ip)
		logWarn("Web 登录失败: %s", ip)
		writeErr(w, http.StatusUnauthorized, "密码错误")
		return
	}
	s.throttle.success(ip)
	setSessionCookie(w, auth)
	logInfo("Web 登录成功: %s", ip)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": auth.Username})
}

func (s *webServer) handleLogout(w http.ResponseWriter, r *http.Request) {
	clearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ----------------------------------------------------------------- overview

type apiAccount struct {
	Index              int      `json:"index"`
	Name               string   `json:"name"`
	Enabled            bool     `json:"enabled"`
	TokenMasked        string   `json:"tokenMasked"`
	HasToken           bool     `json:"hasToken"`
	UserID             string   `json:"userId,omitempty"`
	MachineID          string   `json:"machineId,omitempty"`
	MachineCode        string   `json:"machineCode,omitempty"`
	MachineTokenMasked string   `json:"machineTokenMasked,omitempty"`
	HasMachineToken    bool     `json:"hasMachineToken"`
	MachineType        string   `json:"machineType,omitempty"`
	ExpiresAt          string   `json:"expiresAt,omitempty"`
	Source             string   `json:"source,omitempty"`
	UID                string   `json:"uid,omitempty"`
	Domain             string   `json:"domain,omitempty"`
	HasRefreshToken    bool     `json:"hasRefreshToken,omitempty"`
	LatestStatus       string   `json:"latestStatus"`
	LatestMessage      string   `json:"latestMessage"`
	LatestTime         string   `json:"latestTime,omitempty"`
	CreditsAfter       *float64 `json:"creditsAfter,omitempty"`
	CreditsNow         *float64 `json:"creditsNow,omitempty"`
}

type apiSecret struct {
	Set     bool   `json:"set"`
	Preview string `json:"preview"`
}

type apiNotify struct {
	Enabled bool                 `json:"enabled"`
	Type    string               `json:"type"`
	Fields  map[string]apiSecret `json:"fields"`
}

type apiSchedule struct {
	Time    string `json:"time"`
	NextRun string `json:"nextRun"`
}

type apiOverview struct {
	Accounts []apiAccount `json:"accounts"`
	Schedule apiSchedule  `json:"schedule"`
	Notify   apiNotify    `json:"notify"`
	Runs     []RunSummary `json:"runs"`
	LastRun  *RunSummary  `json:"lastRun,omitempty"`
	Checkin  struct {
		Running   bool   `json:"running"`
		LastError string `json:"lastError,omitempty"`
	} `json:"checkin"`
	Server struct {
		Now       string `json:"now"`
		Version   string `json:"version"`
		Timezone  string `json:"timezone"`
		ConfigOK  bool   `json:"configOk"`
		ConfigErr string `json:"configErr,omitempty"`
	} `json:"server"`
}

func parseTimeHHMM(raw, fallback string) (int, int) {
	for _, candidate := range []string{raw, fallback, "10:08"} {
		m := timePattern.FindStringSubmatch(strings.TrimSpace(candidate))
		if len(m) != 3 {
			continue
		}
		hh, err1 := strconv.Atoi(m[1])
		mm, err2 := strconv.Atoi(m[2])
		if err1 == nil && err2 == nil && hh >= 0 && hh <= 23 && mm >= 0 && mm <= 59 {
			return hh, mm
		}
	}
	return 10, 8
}

func normalizeTimeHHMM(raw string) (string, bool) {
	m := timePattern.FindStringSubmatch(strings.TrimSpace(raw))
	if len(m) != 3 {
		return "", false
	}
	hh, err1 := strconv.Atoi(m[1])
	mm, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return "", false
	}
	return fmt.Sprintf("%02d:%02d", hh, mm), true
}

func scheduleTimeFromConfig(cfg *Config) string {
	if cfg == nil {
		return "10:08"
	}
	if m := asMap(cfg.raw["schedule"]); m != nil {
		if raw := strField(m, "time"); raw != "" {
			if normalized, ok := normalizeTimeHHMM(raw); ok {
				return normalized
			}
		}
	}
	return "10:08"
}

func nextScheduledTime(schedule string, now time.Time) time.Time {
	hh, mm := parseTimeHHMM(schedule, "10:08")
	cand := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, now.Location())
	if !cand.After(now) {
		cand = cand.AddDate(0, 0, 1)
	}
	return cand
}

func maskedValue(value string) string {
	if value == "" {
		return ""
	}
	return maskToken(value)
}

func (s *webServer) handleOverview(w http.ResponseWriter, r *http.Request) {
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	state := loadState(s.statePath)
	var out apiOverview
	out.Accounts = make([]apiAccount, 0, len(cfg.accounts()))
	for idx, acc := range cfg.accounts() {
		name := accountName(acc)
		token := strField(acc, "token")
		machineToken := strField(acc, "machineToken")
		item := apiAccount{
			Index:           idx,
			Name:            name,
			Enabled:         boolField(acc, "enabled", true),
			TokenMasked:     maskedValue(token),
			HasToken:        token != "",
			UserID:          strField(acc, "userId"),
			MachineID:       strField(acc, "machineId"),
			MachineCode:     strField(acc, "machineCode"),
			HasMachineToken: machineToken != "",
			MachineType:     strField(acc, "machineType"),
			ExpiresAt:       strField(acc, "expiresAt"),
			Source:          strField(acc, "source"),
		}
		if machineToken != "" {
			item.MachineTokenMasked = "已配置"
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
	scheduleTime := scheduleTimeFromConfig(cfg)
	out.Schedule = apiSchedule{
		Time:    scheduleTime,
		NextRun: nextScheduledTime(scheduleTime, time.Now()).Format("2006-01-02T15:04:05"),
	}
	notifyMap := cfg.notify()
	if notifyMap == nil {
		notifyMap = map[string]any{}
	}
	out.Notify.Enabled = boolField(notifyMap, "enabled", false)
	out.Notify.Type = strField(notifyMap, "type")
	if out.Notify.Type == "" {
		out.Notify.Type = "serverchan"
	}
	out.Notify.Fields = map[string]apiSecret{}
	for _, key := range []string{"sendKey", "webhook", "botToken", "chatId"} {
		set := strField(notifyMap, key) != ""
		preview := ""
		if set {
			preview = "已配置"
		}
		out.Notify.Fields[key] = apiSecret{Set: set, Preview: preview}
	}

	out.Runs = make([]RunSummary, 0, 20)
	for i := len(state.Runs) - 1; i >= 0 && len(out.Runs) < 20; i-- {
		out.Runs = append(out.Runs, state.Runs[i])
	}
	out.LastRun = state.LastRun

	s.runMu.Lock()
	out.Checkin.Running = s.running
	out.Checkin.LastError = s.lastWebError
	s.runMu.Unlock()

	now := time.Now()
	out.Server.Now = now.Format("2006-01-02T15:04:05")
	out.Server.Version = consoleVersion
	out.Server.Timezone = now.Format("MST")
	out.Server.ConfigOK = true
	writeJSON(w, http.StatusOK, out)
}

// ------------------------------------------------------------------ checkin

func (s *webServer) startCheckin(source string) error {
	s.runMu.Lock()
	if s.running {
		s.runMu.Unlock()
		return errCheckinRunning
	}
	cfg, err := loadConfig(s.configPath)
	if err != nil {
		s.runMu.Unlock()
		return err
	}
	s.running = true
	s.lastWebError = ""
	s.lastRunStarted = time.Now()
	s.runMu.Unlock()

	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				logError("签到异常: %v", rec)
				s.runMu.Lock()
				s.lastWebError = fmt.Sprintf("签到异常: %v", rec)
				s.runMu.Unlock()
			}
			s.runMu.Lock()
			s.running = false
			s.runMu.Unlock()
		}()
		logInfo("[%s] 开始签到", source)
		summary := runAll(cfg, false, s.statePath)
		copied := summary
		s.runMu.Lock()
		s.lastWebSummary = &copied
		s.runMu.Unlock()
	}()
	return nil
}

func (s *webServer) handleCheckin(w http.ResponseWriter, r *http.Request) {
	if err := s.startCheckin("控制台手动"); err != nil {
		if errors.Is(err, errCheckinRunning) {
			writeErr(w, http.StatusConflict, "签到正在进行中")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"started": true})
}

func (s *webServer) schedulerLoop(ctx context.Context) {
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			s.schedulerTick()
			timer.Reset(20 * time.Second)
		}
	}
}

func (s *webServer) schedulerTick() {
	s.qoderSchedulerTick()
	s.workbuddySchedulerTick()
}

func (s *webServer) qoderSchedulerTick() {
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil || len(cfg.accounts()) == 0 {
		return
	}
	hh, mm := parseTimeHHMM(scheduleTimeFromConfig(cfg), "10:08")
	now := time.Now()
	boundary := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, now.Location())
	if now.Before(boundary) {
		return
	}
	state := loadState(s.statePath)
	if state.LastRun != nil {
		if t, err := time.ParseInLocation("2006-01-02T15:04:05", state.LastRun.Time, now.Location()); err == nil && !t.Before(boundary) {
			return
		}
	}
	if err := s.startCheckin("定时"); err != nil {
		if !errors.Is(err, errCheckinRunning) {
			logWarn("定时签到启动失败: %v", err)
		}
		return
	}
	logInfo("定时签到触发: 计划 %s", boundary.Format("2006-01-02 15:04"))
}

func (s *webServer) workbuddySchedulerTick() {
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil || len(cfg.wbAccounts()) == 0 {
		return
	}
	hh, mm := parseTimeHHMM(wbScheduleTimeFromConfig(cfg), wbDefaultTime)
	now := time.Now()
	boundary := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, now.Location())
	if now.Before(boundary) {
		return
	}
	state := loadState(s.wbStateFile())
	if state.LastRun != nil {
		if t, err := time.ParseInLocation("2006-01-02T15:04:05", state.LastRun.Time, now.Location()); err == nil && !t.Before(boundary) {
			return
		}
	}
	if err := s.startWorkbuddyCheckin("定时"); err != nil {
		if !errors.Is(err, errCheckinRunning) {
			logWarn("WorkBuddy 定时签到启动失败: %v", err)
		}
		return
	}
	logInfo("WorkBuddy 定时签到触发: 计划 %s", boundary.Format("2006-01-02 15:04"))
}

// ----------------------------------------------------------------- accounts

func (s *webServer) saveConfigRaw(cfg *Config) error {
	if err := saveJSONAtomic(s.configPath, cfg.raw); err != nil {
		return err
	}
	_ = os.Chmod(s.configPath, 0o600)
	return nil
}

func (s *webServer) handleAddAccount(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name         string `json:"name"`
		Enabled      *bool  `json:"enabled"`
		Token        string `json:"token"`
		MachineID    string `json:"machineId"`
		MachineCode  string `json:"machineCode"`
		MachineToken string `json:"machineToken"`
		MachineType  string `json:"machineType"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	token := strings.TrimSpace(req.Token)
	if token == "" {
		writeErr(w, http.StatusBadRequest, "请填写 Token")
		return
	}
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	accounts := cfg.accounts()
	name := strings.TrimSpace(req.Name)
	if name == "" {
		names := map[string]bool{}
		for _, a := range accounts {
			names[strField(a, "name")] = true
		}
		n := len(accounts) + 1
		for {
			name = fmt.Sprintf("账号%d", n)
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
		"name":          name,
		"enabled":       enabled,
		"token":         token,
		"tokenType":     "accessToken",
		"clientVersion": appVersion,
		"source":        "manual",
	}
	if v := strings.TrimSpace(req.MachineID); v != "" {
		record["machineId"] = v
	}
	if v := strings.TrimSpace(req.MachineCode); v != "" {
		record["machineCode"] = v
	}
	if v := strings.TrimSpace(req.MachineToken); v != "" {
		record["machineToken"] = v
	}
	if v := strings.TrimSpace(req.MachineType); v != "" {
		record["machineType"] = v
	}
	arr, _ := cfg.raw["accounts"].([]any)
	cfg.raw["accounts"] = append(arr, record)
	if err := s.saveConfigRaw(cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, "配置写入失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "index": len(arr)})
}

func setOrDeleteField(acc map[string]any, key, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		delete(acc, key)
	} else {
		acc[key] = value
	}
}

func (s *webServer) handleUpdateAccount(w http.ResponseWriter, r *http.Request) {
	idx, err := strconv.Atoi(r.PathValue("idx"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "无效的账号索引")
		return
	}
	var req struct {
		Name         *string `json:"name"`
		Enabled      *bool   `json:"enabled"`
		Token        *string `json:"token"`
		MachineID    *string `json:"machineId"`
		MachineCode  *string `json:"machineCode"`
		MachineToken *string `json:"machineToken"`
		MachineType  *string `json:"machineType"`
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
	accounts := cfg.accounts()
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
	if req.Token != nil {
		if token := strings.TrimSpace(*req.Token); token != "" {
			acc["token"] = token
			if strField(acc, "tokenType") == "" {
				acc["tokenType"] = "accessToken"
			}
		}
	}
	if req.MachineID != nil {
		setOrDeleteField(acc, "machineId", *req.MachineID)
	}
	if req.MachineCode != nil {
		setOrDeleteField(acc, "machineCode", *req.MachineCode)
	}
	if req.MachineType != nil {
		setOrDeleteField(acc, "machineType", *req.MachineType)
	}
	if req.MachineToken != nil {
		if token := strings.TrimSpace(*req.MachineToken); token != "" {
			acc["machineToken"] = token
		}
	}
	if err := s.saveConfigRaw(cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, "配置写入失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *webServer) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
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
	arr, _ := cfg.raw["accounts"].([]any)
	if idx < 0 || idx >= len(arr) {
		writeErr(w, http.StatusNotFound, "账号不存在")
		return
	}
	cfg.raw["accounts"] = append(arr[:idx], arr[idx+1:]...)
	if err := s.saveConfigRaw(cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, "配置写入失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// -------------------------------------------------------------- device flow

func (s *webServer) handleDeviceStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	_ = decodeJSON(r, &req)
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	machineID := ""
	for _, a := range cfg.accounts() {
		if id := normalizeMachineID(strField(a, "machineId")); id != "" {
			machineID = id
			break
		}
	}
	if machineID == "" {
		machineID = randomUUID()
	}
	verifier, challenge := pkcePair()
	nonce := randomNonce()
	id := randomNonce()
	flow := &deviceFlow{
		ID:        id,
		Name:      strings.TrimSpace(req.Name),
		Nonce:     nonce,
		Verifier:  verifier,
		MachineID: machineID,
		ExpiresAt: time.Now().Add(300 * time.Second),
	}
	s.flowsMu.Lock()
	for key, f := range s.flows {
		if time.Now().After(f.ExpiresAt) {
			delete(s.flows, key)
		}
	}
	s.flows[id] = flow
	s.flowsMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"id":        id,
		"url":       buildLoginURL(nonce, challenge, machineID),
		"expiresIn": 300,
		"expiresAt": flow.ExpiresAt.Format(time.RFC3339),
	})
}

func (s *webServer) handleDeviceStatus(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		writeErr(w, http.StatusBadRequest, "缺少 id")
		return
	}
	s.flowsMu.Lock()
	flowPtr := s.flows[id]
	var flow deviceFlow
	if flowPtr != nil {
		flow = *flowPtr
		if time.Now().After(flow.ExpiresAt) {
			delete(s.flows, id)
			s.flowsMu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"status": "expired"})
			return
		}
	}
	s.flowsMu.Unlock()
	if flowPtr == nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "expired"})
		return
	}
	payload, done, err := pollDeviceTokenOnce(flow.Nonce, flow.Verifier)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "error", "message": err.Error()})
		return
	}
	if !done {
		writeJSON(w, http.StatusOK, map[string]any{"status": "pending"})
		return
	}
	token := strField(payload, "token", "device_token")
	user := fetchUserinfo(token)
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "error", "message": err.Error()})
		return
	}
	merged, err := storeDeviceAccount(cfg, s.configPath, flow.Name, payload, user, flow.MachineID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "error", "message": err.Error()})
		return
	}
	s.flowsMu.Lock()
	delete(s.flows, id)
	s.flowsMu.Unlock()
	logInfo("Web 设备登录完成: %s", strField(merged, "name"))
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "done",
		"name":    strField(merged, "name"),
		"message": "登录成功，账号已保存",
	})
}

// ----------------------------------------------------------------- settings

func (s *webServer) handleSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ScheduleTime string `json:"scheduleTime"`
		Notify       struct {
			Enabled  *bool  `json:"enabled"`
			Type     string `json:"type"`
			SendKey  string `json:"sendKey"`
			Webhook  string `json:"webhook"`
			BotToken string `json:"botToken"`
			ChatID   string `json:"chatId"`
		} `json:"notify"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	schedule, ok := normalizeTimeHHMM(req.ScheduleTime)
	if !ok {
		writeErr(w, http.StatusBadRequest, "时间格式应为 HH:MM，例如 10:08")
		return
	}
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	notifyMap := asMap(cfg.raw["notify"])
	if notifyMap == nil {
		notifyMap = map[string]any{}
		cfg.raw["notify"] = notifyMap
	}
	notifyEnabled := boolField(notifyMap, "enabled", false)
	if req.Notify.Enabled != nil {
		notifyEnabled = *req.Notify.Enabled
	}
	notifyType := strings.ToLower(strings.TrimSpace(req.Notify.Type))
	if notifyType == "" {
		notifyType = strField(notifyMap, "type")
	}
	if notifyType == "" {
		notifyType = "serverchan"
	}
	if _, ok := notifyRequired[notifyType]; !ok {
		writeErr(w, http.StatusBadRequest, "未知的通知类型")
		return
	}
	provided := map[string]string{
		"sendKey":  strings.TrimSpace(req.Notify.SendKey),
		"webhook":  strings.TrimSpace(req.Notify.Webhook),
		"botToken": strings.TrimSpace(req.Notify.BotToken),
		"chatId":   strings.TrimSpace(req.Notify.ChatID),
	}
	if notifyEnabled {
		for _, key := range notifyRequired[notifyType] {
			value := provided[key]
			if value == "" {
				value = strField(notifyMap, key)
			}
			if value == "" {
				writeErr(w, http.StatusBadRequest, "请填写 "+notifyFieldLabels[key])
				return
			}
		}
	}
	schedMap := asMap(cfg.raw["schedule"])
	if schedMap == nil {
		schedMap = map[string]any{}
		cfg.raw["schedule"] = schedMap
	}
	schedMap["time"] = schedule
	notifyMap["enabled"] = notifyEnabled
	notifyMap["type"] = notifyType
	for key, value := range provided {
		if value != "" {
			notifyMap[key] = value
		}
	}
	if err := s.saveConfigRaw(cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, "配置写入失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "scheduleTime": schedule})
}

func (s *webServer) handlePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.authMu.RLock()
	auth := s.auth
	s.authMu.RUnlock()
	if auth == nil || !auth.verifyPassword(req.CurrentPassword) {
		writeErr(w, http.StatusBadRequest, "当前密码不正确")
		return
	}
	if len(req.NewPassword) < 8 {
		writeErr(w, http.StatusBadRequest, "新密码至少需要 8 位")
		return
	}
	if len(req.NewPassword) > 128 {
		writeErr(w, http.StatusBadRequest, "新密码过长")
		return
	}
	updated := *auth
	if err := setAuthPassword(&updated, req.NewPassword, auth.Iterations); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := saveAuthConfig(s.authPath, &updated); err != nil {
		writeErr(w, http.StatusInternalServerError, "密码保存失败: "+err.Error())
		return
	}
	s.authMu.Lock()
	s.auth = &updated
	s.authMu.Unlock()
	clearSessionCookie(w)
	logInfo("Web 管理员密码已修改")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "密码已更新，请重新登录"})
}

// --------------------------------------------------------------------- logs

func (s *webServer) handleLogs(w http.ResponseWriter, r *http.Request) {
	dir := s.logDir
	if dir == "" {
		dir = filepath.Join(executableDir(), "logs")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"file": "", "lines": []string{}})
		return
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() && strings.HasPrefix(name, "checkin-") && strings.HasSuffix(name, ".log") {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"file": "", "lines": []string{}})
		return
	}
	sort.Strings(names)
	name := names[len(names)-1]
	path := filepath.Join(dir, name)
	lines, err := tailLines(path, 300, 2<<20)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "日志读取失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"file": name, "lines": lines})
}

func tailLines(path string, maxLines int, maxBytes int64) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err == nil && info.Size() > maxBytes {
		if _, seekErr := f.Seek(-maxBytes, io.SeekEnd); seekErr != nil {
			return nil, seekErr
		}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	parts := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(parts) > maxLines {
		parts = parts[len(parts)-maxLines:]
	}
	if len(parts) == 1 && parts[0] == "" {
		parts = []string{}
	}
	return parts, nil
}
