package loom

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func withQuotaReaders(t *testing.T, readers []quotaReader) {
	t.Helper()
	t.Setenv("LOOM_HOME", t.TempDir())
	old := quotaReaders
	quotaReaders = readers
	resetQuotaStore()
	t.Cleanup(func() { quotaReaders = old; resetQuotaStore() })
}

// Un CLI en échec ne fait pas disparaître son compte, et ne retient pas les autres.
func TestQuotaStoreKeepsLastValueAndReadsAccountsIndependently(t *testing.T) {
	var fail atomic.Bool
	slow := make(chan struct{})
	withQuotaReaders(t, []quotaReader{
		{"claude", func(context.Context) *quotaAccount {
			if fail.Load() {
				return nil
			}
			return &quotaAccount{ID: "claude", Source: "cli", Limits: []quotaLimit{{ID: "claude-session", Window: "5h", Used: 40}}}
		}},
		{"codex", func(ctx context.Context) *quotaAccount {
			select {
			case <-slow:
			case <-ctx.Done():
			}
			return &quotaAccount{ID: "codex", Source: "cli", Limits: []quotaLimit{{ID: "codex-7d", Window: "7d", Used: 10}}}
		}},
	})
	list := readQuotaAccounts(context.Background(), time.Minute)
	if len(list) != 1 || list[0].ID != "claude" {
		t.Fatalf("a slow reader must not hold the others: %+v", list)
	}
	close(slow)
	list = readQuotaAccounts(context.Background(), time.Minute, true)
	if len(list) != 2 {
		t.Fatalf("both accounts after the slow read: %+v", list)
	}
	fail.Store(true)
	invalidateQuotaAccounts()
	list = readQuotaAccounts(context.Background(), time.Minute, true)
	if len(list) != 2 || list[0].ID != "claude" || !list[0].Stale || list[0].Limits[0].Used != 40 {
		t.Fatalf("failed read keeps the last value, marked stale: %+v", list)
	}
	// Un redémarrage relit le disque : les comptes sont là tout de suite.
	quotaStore.Lock()
	quotaStore.loaded = false
	quotaStore.Unlock()
	list, _ = quotaAccountsSnapshot(context.Background(), time.Hour, false)
	if len(list) != 2 {
		t.Fatalf("saved accounts after restart: %+v", list)
	}
}

// Passé l'heure de remise à zéro, la limite compte pour 0 % et le compte est relu.
func TestQuotaStoreAppliesPassedResets(t *testing.T) {
	var reads atomic.Int32
	past := time.Now().Add(-time.Minute).UnixMilli()
	withQuotaReaders(t, []quotaReader{{"codex", func(context.Context) *quotaAccount {
		reads.Add(1)
		return &quotaAccount{ID: "codex", Source: "cli", Limits: []quotaLimit{{ID: "codex-5h", Window: "5h", Used: 100, ResetAt: past}}}
	}}})
	list := readQuotaAccounts(context.Background(), time.Hour, true)
	if len(list) != 1 || list[0].Limits[0].Used != 0 || list[0].Limits[0].ResetAt != past {
		t.Fatalf("passed reset: %+v", list)
	}
	readQuotaAccounts(context.Background(), time.Hour, true)
	if reads.Load() < 2 {
		t.Fatalf("a passed reset asks for a new reading, got %d reads", reads.Load())
	}
}
