package loom

import (
	"context"
	"strings"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/events"
	"github.com/lucas-lepajollec/loom/internal/loom/nativeagent"
)

const nativeTaskPrefix = "loom-session-"

func nativeEventSession(e events.Event) (string, bool) {
	id, ok := strings.CutPrefix(e.TaskID, nativeTaskPrefix)
	return id, ok && e.Owner == "loom-agent" && nativeSessionPathID.MatchString(id)
}

func nativeChanges(row nativeagent.Row, prior nativeagent.Summary) []events.Event {
	var changes []events.Event
	add := func(kind events.Type, status string) {
		e := events.Event{Type: kind, Owner: "loom-agent", TaskID: nativeTaskPrefix + row.ID, MachineID: "local", Title: "Loom", Status: status}
		if row.FinishedAt >= row.StartedAt && row.StartedAt > 0 {
			e.DurationSeconds = float64(row.FinishedAt-row.StartedAt) / 1000
		}
		changes = append(changes, e)
	}
	if row.FailedAt > prior.FailedAt {
		add(events.TaskFailed, "An agent reported an error")
	}
	if row.FinishedAt > prior.FinishedAt && row.FailedAt < row.StartedAt {
		add(events.TaskCompleted, "An agent finished its turn")
	}
	if row.NoticeAt > prior.NoticeAt {
		add(events.CapabilityDegraded, "Check CLI compatibility in the agent conversation")
	}
	if row.Pending > prior.Pending {
		add(events.TaskWaiting, "An agent needs your attention")
	}
	if row.Pending == 0 && prior.Pending > 0 && row.State == "working" {
		add(events.TaskResumed, "An agent resumed its turn")
	}
	return changes
}

// Pane workers outlive the web process. Observe compact metadata only and
// establish a fresh baseline on server start or vault unlock.
func (s *notificationService) monitorNativeAgents(ctx context.Context) {
	var known map[string]nativeagent.Summary
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		if usageVaultAccessStream() {
			rows, err := nativeagent.Overview(ctx, nativeRoot())
			if err == nil && ctx.Err() == nil {
				next := make(map[string]nativeagent.Summary, len(rows))
				for _, r := range rows {
					if r.Archive {
						continue
					}
					if known != nil {
						for _, e := range nativeChanges(r, known[r.ID]) {
							s.manager.events.Publish(e)
						}
					}
					next[r.ID] = r.Summary
				}
				known = next
			}
		} else {
			known = nil
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
