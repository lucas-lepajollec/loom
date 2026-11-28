package loom

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Relevé des comptes, compte par compte. Chaque CLI est relu de son côté, en
// arrière-plan : un CLI lent ou en échec ne retient ni ne fait disparaître les
// autres, et sa dernière valeur connue reste affichée (marquée « stale ») au
// lieu de s'effacer. Les relevés sont gardés sur disque pour qu'un
// redémarrage de Loom montre tout de suite tous les comptes. Une limite dont
// l'heure de remise à zéro est passée compte pour 0 % jusqu'au relevé suivant,
// demandé aussitôt.

const (
	quotaKeepFailed   = 24 * time.Hour  // dernière valeur montrée après des échecs
	quotaFirstWait    = 8 * time.Second // premier relevé : attente avant de répondre
	quotaReadDeadline = 2 * quotaCLITimeout
)

type quotaReader struct {
	id   string
	read func(context.Context) *quotaAccount
}

var quotaReaders = []quotaReader{
	{"claude", func(ctx context.Context) *quotaAccount { return readClaudeAccount(ctx) }},
	{"codex", func(ctx context.Context) *quotaAccount { return readCodexAccount(ctx) }},
	{"antigravity", func(ctx context.Context) *quotaAccount { return readAntigravityAccount(ctx) }},
}

type quotaEntry struct {
	Account *quotaAccount `json:"account,omitempty"`
	ReadAt  int64         `json:"read_at"`          // dernière tentative réussie
	Failed  int64         `json:"failed,omitempty"` // dernier échec, depuis ReadAt
	Due     bool          `json:"-"`                // relecture demandée
	running bool
}

var quotaStore struct {
	sync.Mutex
	loaded  bool
	entries map[string]*quotaEntry
	done    *sync.Cond
}

func quotaStorePath() string { return filepath.Join(LoomHome(), "quota-accounts.json") }

func quotaStoreLoadLocked() {
	if quotaStore.loaded {
		return
	}
	quotaStore.loaded = true
	quotaStore.entries = map[string]*quotaEntry{}
	if b, err := os.ReadFile(quotaStorePath()); err == nil {
		var saved map[string]*quotaEntry
		if json.Unmarshal(b, &saved) == nil {
			for id, e := range saved {
				if e != nil && e.Account != nil {
					quotaStore.entries[id] = e
				}
			}
		}
	}
}

func quotaStoreSaveLocked() {
	b, err := json.Marshal(quotaStore.entries)
	if err != nil || os.MkdirAll(LoomHome(), 0700) != nil {
		return
	}
	_ = memWriteFileAtomic(quotaStorePath(), b, 0600)
}

// invalidateQuotaAccounts demande une relecture de chaque compte sans
// effacer ce qui est affiché.
func invalidateQuotaAccounts() {
	quotaStore.Lock()
	defer quotaStore.Unlock()
	quotaStoreLoadLocked()
	for _, r := range quotaReaders {
		if e := quotaStore.entries[r.id]; e != nil {
			e.Due = true
		}
	}
}

// resetQuotaStore oublie tout (tests).
func resetQuotaStore() {
	quotaStore.Lock()
	quotaStore.loaded, quotaStore.entries = true, map[string]*quotaEntry{}
	quotaStore.Unlock()
}

func refreshQuotaEntry(r quotaReader) {
	ctx, cancel := context.WithTimeout(context.Background(), quotaReadDeadline)
	defer cancel()
	a := r.read(ctx)
	now := time.Now()
	quotaStore.Lock()
	defer quotaStore.Unlock()
	e := quotaStore.entries[r.id]
	if e == nil {
		e = &quotaEntry{}
		quotaStore.entries[r.id] = e
	}
	e.running, e.Due = false, false
	if a != nil {
		e.Account, e.ReadAt, e.Failed = a, now.UnixMilli(), 0
	} else {
		e.Failed = now.UnixMilli()
		if e.Account != nil && now.Sub(time.UnixMilli(e.ReadAt)) > quotaKeepFailed {
			e.Account = nil
		}
	}
	quotaStoreSaveLocked()
	if quotaStore.done != nil {
		quotaStore.done.Broadcast()
	}
}

// startQuotaRefreshLocked relance les comptes plus vieux que maxAge (ou
// demandés) et indique si un relevé est en cours.
func startQuotaRefreshLocked(maxAge time.Duration, now time.Time) bool {
	busy := false
	for _, r := range quotaReaders {
		e := quotaStore.entries[r.id]
		if e == nil {
			e = &quotaEntry{Due: true}
			quotaStore.entries[r.id] = e
		}
		last := e.ReadAt
		if e.Failed > last {
			last = e.Failed
		}
		if !e.running && (e.Due || last == 0 || now.Sub(time.UnixMilli(last)) >= maxAge) {
			e.running = true
			go refreshQuotaEntry(r)
		}
		busy = busy || e.running
	}
	return busy
}

// readQuotaAccounts renvoie les comptes connus et relance en arrière-plan
// ceux de plus de maxAge. wait attend la fin des relectures (relevé
// périodique) ; sinon, seul un tout premier relevé est attendu, brièvement.
func readQuotaAccounts(ctx context.Context, maxAge time.Duration, wait ...bool) []quotaAccount {
	list, _ := quotaAccountsSnapshot(ctx, maxAge, len(wait) > 0 && wait[0])
	return list
}

func quotaAccountsSnapshot(ctx context.Context, maxAge time.Duration, wait bool) ([]quotaAccount, bool) {
	now := time.Now()
	quotaStore.Lock()
	quotaStoreLoadLocked()
	if quotaStore.done == nil {
		quotaStore.done = sync.NewCond(&quotaStore.Mutex)
	}
	busy := startQuotaRefreshLocked(maxAge, now)
	if busy && (wait || quotaEmptyLocked()) {
		limit := quotaFirstWait
		if wait {
			limit = quotaReadDeadline
		}
		deadline := time.Now().Add(limit)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		stop := time.AfterFunc(time.Until(deadline), func() {
			quotaStore.Lock()
			quotaStore.done.Broadcast()
			quotaStore.Unlock()
		})
		// Premier relevé : répondre dès qu'un compte est connu, les autres suivent.
		for quotaRunningLocked() && (wait || quotaEmptyLocked()) && time.Now().Before(deadline) && ctx.Err() == nil {
			quotaStore.done.Wait()
		}
		stop.Stop()
	}
	list := []quotaAccount{}
	resetPassed := false
	now = time.Now()
	for _, r := range quotaReaders {
		e := quotaStore.entries[r.id]
		if e == nil || e.Account == nil {
			continue
		}
		a := *e.Account
		a.Limits = append([]quotaLimit{}, e.Account.Limits...)
		a.Stale = e.Failed != 0 || now.Sub(time.UnixMilli(e.ReadAt)) > 3*maxAge
		for i, l := range a.Limits {
			if l.ResetAt > 0 && l.ResetAt <= now.UnixMilli() && l.Used > 0 {
				a.Limits[i].Used = 0
				if !e.running && !e.Due {
					e.Due = true
					resetPassed = true
				}
			}
		}
		list = append(list, a)
	}
	if resetPassed {
		startQuotaRefreshLocked(maxAge, now)
	}
	busy = quotaRunningLocked()
	quotaStore.Unlock()
	return mergeCodemanAccounts(list), busy
}

func quotaRunningLocked() bool {
	for _, e := range quotaStore.entries {
		if e.running {
			return true
		}
	}
	return false
}

func quotaEmptyLocked() bool {
	for _, e := range quotaStore.entries {
		if e.Account != nil {
			return false
		}
	}
	return true
}
