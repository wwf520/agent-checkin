package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

func executableDir() string {
	exe, err := os.Executable()
	if err == nil {
		if resolved, err2 := filepath.EvalSymlinks(exe); err2 == nil {
			exe = resolved
		}
		return filepath.Dir(exe)
	}
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}

func strField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func boolField(m map[string]any, key string, def bool) bool {
	if v, ok := m[key]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return def
}

func floatField(m map[string]any, key string) (float64, bool) {
	if v, ok := m[key]; ok {
		switch n := v.(type) {
		case float64:
			if !math.IsNaN(n) && !math.IsInf(n, 0) {
				return n, true
			}
		case int:
			return float64(n), true
		case json.Number:
			if f, err := n.Float64(); err == nil {
				return f, true
			}
		}
	}
	return 0, false
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func asMaps(v any) []map[string]any {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		if m := asMap(item); m != nil {
			out = append(out, m)
		}
	}
	return out
}

type Config struct {
	raw map[string]any
}

func (c *Config) accounts() []map[string]any {
	if c == nil || c.raw == nil {
		return nil
	}
	return asMaps(c.raw["accounts"])
}

func (c *Config) notify() map[string]any {
	if c == nil || c.raw == nil {
		return nil
	}
	return asMap(c.raw["notify"])
}

func loadJSONFile(path string, out any) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return true, nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return true, fmt.Errorf("%s 不是合法 JSON: %w", path, err)
	}
	return true, nil
}

func loadConfig(path string) (*Config, error) {
	var raw map[string]any
	found, err := loadJSONFile(path, &raw)
	if err != nil {
		return nil, fmt.Errorf("[配置错误] %w", err)
	}
	if !found || raw == nil {
		return nil, fmt.Errorf("[配置缺失] 未找到 %s。\n请复制 config.example.json 为 config.json 并填入账号凭证,或在桌面端托盘程序中一键导入。", path)
	}
	cfg := &Config{raw: raw}
	if len(cfg.accounts()) == 0 {
		return nil, errors.New("[配置错误] config.json 需要至少一个 accounts[] 条目")
	}
	return cfg, nil
}

func loadConfigForLogin(path string) (*Config, error) {
	var raw map[string]any
	found, err := loadJSONFile(path, &raw)
	if err != nil {
		return nil, fmt.Errorf("[配置错误] %w", err)
	}
	if !found || raw == nil {
		raw = map[string]any{"accounts": []any{}, "notify": map[string]any{"enabled": false}}
	}
	if _, ok := raw["accounts"].([]any); !ok {
		raw["accounts"] = []any{}
	}
	if asMap(raw["notify"]) == nil {
		raw["notify"] = map[string]any{"enabled": false}
	}
	return &Config{raw: raw}, nil
}

func saveJSONAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

type AccountState struct {
	Status       string   `json:"status"`
	Message      string   `json:"message"`
	CreditsAfter *float64 `json:"creditsAfter"`
	CreditsNow   *float64 `json:"creditsNow,omitempty"`
	Time         string   `json:"time"`
}

type Reward struct {
	Campaign string `json:"campaign"`
	Amount   any    `json:"amount,omitempty"`
	Claimed  bool   `json:"claimed,omitempty"`
	Already  bool   `json:"already,omitempty"`
	Error    string `json:"error,omitempty"`
	DryRun   bool   `json:"dryRun,omitempty"`
}

type RunResult struct {
	Name          string   `json:"name"`
	Status        string   `json:"status"`
	Rewards       []Reward `json:"rewards,omitempty"`
	Message       string   `json:"message,omitempty"`
	CreditsBefore *float64 `json:"creditsBefore,omitempty"`
	CreditsAfter  *float64 `json:"creditsAfter,omitempty"`
}

type RunSummary struct {
	Time    string      `json:"time"`
	DryRun  bool        `json:"dryRun"`
	Results []RunResult `json:"results"`
	Claimed int         `json:"claimed"`
	Already int         `json:"already"`
	Failed  int         `json:"failed"`
}

type State struct {
	Accounts map[string]AccountState `json:"accounts"`
	Runs     []RunSummary            `json:"runs"`
	LastRun  *RunSummary             `json:"lastRun,omitempty"`
}

func loadState(path string) State {
	st := State{Accounts: map[string]AccountState{}}
	_, err := loadJSONFile(path, &st)
	if err != nil {
		logWarn("状态文件读取失败: %v", err)
	}
	if st.Accounts == nil {
		st.Accounts = map[string]AccountState{}
	}
	if st.Runs == nil {
		st.Runs = []RunSummary{}
	}
	return st
}

func saveState(path string, st State) error {
	return saveJSONAtomic(path, st)
}
