package loom

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Historique des quotas d'abonnement (CLI natifs : Claude Code, Codex, Antigravity).
// Lit et écrit le fichier historique existant (codeman-quotas.json) pour préserver
// les courbes et barres sur 14 jours sans dépendre de Codeman.

const (
	quotaHistoryEvery   = 5 * time.Minute
	quotaHistoryKeep    = 14 * 24 * time.Hour
	quotaHistoryMax     = 6000
	quotaHistoryRefresh = 30 * time.Second
	quotaHistoryIdleGap = 30 * time.Minute
)

type quotaWindow struct {
	Used    float64 `json:"used"`
	ResetAt int64   `json:"reset_at,omitempty"`
}

type quotaSample struct {
	At          int64                  `json:"at"`
	Claude      map[string]quotaWindow `json:"claude,omitempty"`
	Codex       map[string]quotaWindow `json:"codex,omitempty"`
	Copilot     map[string]quotaWindow `json:"copilot,omitempty"`
	Antigravity map[string]quotaWindow `json:"antigravity,omitempty"`
}

func (s quotaSample) empty() bool {
	return len(s.Claude) == 0 && len(s.Codex) == 0 && len(s.Copilot) == 0 && len(s.Antigravity) == 0
}

func (s quotaSample) same(o quotaSample) bool {
	eq := func(a, b map[string]quotaWindow) bool {
		if len(a) != len(b) {
			return false
		}
		for k, v := range a {
			if w, ok := b[k]; !ok || w != v {
				return false
			}
		}
		return true
	}
	return eq(s.Claude, o.Claude) && eq(s.Codex, o.Codex) && eq(s.Copilot, o.Copilot) && eq(s.Antigravity, o.Antigravity)
}

var quotaHistory struct {
	sync.Mutex
	loaded  bool
	samples []quotaSample
	latest  quotaSample
	probed  time.Time
}

func quotaHistoryPath() string { return filepath.Join(LoomHome(), "codeman-quotas.json") }

func loadQuotaHistoryLocked() {
	if quotaHistory.loaded {
		return
	}
	quotaHistory.loaded = true
	b, err := os.ReadFile(quotaHistoryPath())
	if err != nil {
		return
	}
	var saved []quotaSample
	if json.Unmarshal(b, &saved) == nil {
		quotaHistory.samples = saved
		if n := len(saved); n > 0 {
			quotaHistory.latest = saved[n-1]
		}
	}
}

func roundResets(m map[string]quotaWindow) map[string]quotaWindow {
	if m == nil {
		return nil
	}
	out := make(map[string]quotaWindow, len(m))
	for k, w := range m {
		if w.ResetAt > 0 {
			w.ResetAt = (w.ResetAt + 30000) / 60000 * 60000
		}
		out[k] = w
	}
	return out
}

func recordQuotaSample(s quotaSample, now time.Time) {
	if s.empty() {
		return
	}
	s.Claude, s.Codex, s.Copilot, s.Antigravity = roundResets(s.Claude), roundResets(s.Codex), roundResets(s.Copilot), roundResets(s.Antigravity)
	s.At = now.UnixMilli()
	quotaHistory.Lock()
	defer quotaHistory.Unlock()
	loadQuotaHistoryLocked()
	quotaHistory.latest = s
	list := quotaHistory.samples
	if n := len(list); n > 0 && list[n-1].same(s) && now.Sub(time.UnixMilli(list[n-1].At)) < quotaHistoryIdleGap {
		return
	}
	list = append(list, s)
	cut := now.Add(-quotaHistoryKeep).UnixMilli()
	start := 0
	for start < len(list) && (list[start].At < cut || len(list)-start > quotaHistoryMax) {
		start++
	}
	quotaHistory.samples = append([]quotaSample(nil), list[start:]...)
	if b, err := json.Marshal(quotaHistory.samples); err == nil {
		if os.MkdirAll(LoomHome(), 0700) == nil {
			_ = memWriteFileAtomic(quotaHistoryPath(), b, 0600)
		}
	}
}

func sampleFromAccounts(accounts []quotaAccount) quotaSample {
	var s quotaSample
	byWindow := func(a quotaAccount) map[string]quotaWindow {
		m := map[string]quotaWindow{}
		for _, l := range a.Limits {
			if l.Label == "" && (l.Window == "5h" || l.Window == "7d" || l.Window == "month") {
				m[l.Window] = quotaWindow{Used: l.Used, ResetAt: l.ResetAt}
			}
		}
		if len(m) == 0 {
			return nil
		}
		return m
	}
	for _, a := range accounts {
		switch a.ID {
		case "claude":
			s.Claude = byWindow(a)
		case "codex":
			s.Codex = byWindow(a)
		case "antigravity":
			s.Antigravity = map[string]quotaWindow{}
			for _, l := range a.Limits {
				s.Antigravity[l.ID] = quotaWindow{Used: l.Used, ResetAt: l.ResetAt}
			}
		}
	}
	return s
}

func sampleQuotas(ctx context.Context, accountsAge time.Duration, wait bool) {
	recordQuotaSample(sampleFromAccounts(readQuotaAccounts(ctx, accountsAge, wait)), time.Now())
	quotaHistory.Lock()
	quotaHistory.probed = time.Now()
	quotaHistory.Unlock()
}

func quotaHistoryLoop(ctx context.Context) {
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			sampleQuotas(ctx, quotaHistoryEvery-time.Minute, true)
			timer.Reset(quotaHistoryEvery)
		}
	}
}

func handleQuotas(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	if r.URL.Query().Get("refresh") == "1" {
		invalidateQuotaAccounts()
	}
	quotaHistory.Lock()
	stale := time.Since(quotaHistory.probed) > quotaHistoryRefresh
	quotaHistory.Unlock()
	if stale {
		sampleQuotas(r.Context(), quotaAccountsMaxAge, false)
	}
	accounts, refreshing := quotaAccountsSnapshot(r.Context(), quotaAccountsMaxAge, false)
	quotaHistory.Lock()
	defer quotaHistory.Unlock()
	loadQuotaHistoryLocked()
	samples := quotaHistory.samples
	if samples == nil {
		samples = []quotaSample{}
	}
	var latest any
	if !quotaHistory.latest.empty() {
		latest = quotaHistory.latest
	}
	sendJSON(w, 200, map[string]any{
		"ok":         true,
		"latest":     latest,
		"samples":    samples,
		"every_ms":   quotaHistoryEvery.Milliseconds(),
		"accounts":   accounts,
		"refreshing": refreshing,
	})
}
