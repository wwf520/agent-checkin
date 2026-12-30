package main

import (
	"net/http"
	"sync"
)

type creditsRefreshResult struct {
	Name    string   `json:"name"`
	Credits *float64 `json:"credits,omitempty"`
	Error   string   `json:"error,omitempty"`
}

func updateStateCredits(statePath string, results []creditsRefreshResult) {
	state := loadState(statePath)
	changed := false
	for _, r := range results {
		if r.Credits == nil {
			continue
		}
		info := state.Accounts[r.Name]
		value := *r.Credits
		info.CreditsNow = &value
		state.Accounts[r.Name] = info
		changed = true
	}
	if !changed {
		return
	}
	if err := saveState(statePath, state); err != nil {
		logWarn("余额写入状态失败: %v", err)
	}
}

func (s *webServer) refreshQoderCredits() []creditsRefreshResult {
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil {
		return nil
	}
	accounts := cfg.accounts()
	results := make([]creditsRefreshResult, len(accounts))
	var wg sync.WaitGroup
	for i, acc := range accounts {
		wg.Add(1)
		go func(idx int, account map[string]any) {
			defer wg.Done()
			res := creditsRefreshResult{Name: accountName(account)}
			credits, fetchErr := fetchCredits(account)
			if fetchErr != nil {
				res.Error = fetchErr.Error()
			} else if credits != nil {
				res.Credits = credits
			}
			results[idx] = res
		}(i, acc)
	}
	wg.Wait()
	updateStateCredits(s.statePath, results)
	return results
}

func (s *webServer) refreshWorkbuddyCredits() []creditsRefreshResult {
	cfg, err := loadConfigForLogin(s.configPath)
	if err != nil {
		return nil
	}
	accounts := cfg.wbAccounts()
	results := make([]creditsRefreshResult, len(accounts))
	var wg sync.WaitGroup
	for i, acc := range accounts {
		wg.Add(1)
		go func(idx int, account map[string]any) {
			defer wg.Done()
			res := creditsRefreshResult{Name: accountName(account)}
			credits, fetchErr := wbFetchCredits(account, func(a map[string]any) {
				wbPersistTokens(s.configPath, a)
			})
			if fetchErr != nil {
				res.Error = fetchErr.Error()
			} else if credits != nil {
				res.Credits = credits
			}
			results[idx] = res
		}(i, acc)
	}
	wg.Wait()
	updateStateCredits(s.wbStateFile(), results)
	return results
}

func (s *webServer) handleCreditsRefresh(w http.ResponseWriter, r *http.Request) {
	results := s.refreshQoderCredits()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "results": results})
}

func (s *webServer) handleWorkbuddyCreditsRefresh(w http.ResponseWriter, r *http.Request) {
	results := s.refreshWorkbuddyCredits()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "results": results})
}
