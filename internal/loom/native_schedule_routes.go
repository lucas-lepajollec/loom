package loom

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/nativeagent"
)

// Copy a source definition into a disabled local job. Repeated copies return
// the existing job, including any edits or enablement chosen after import.
func copyNativeJob(ctx context.Context, id string) (nativeJob, error) {
	var job nativeJob
	cfg := savedCodemanConfig()
	if cfg == nil || !legacyImportID.MatchString(id) {
		return job, errors.New("invalid source job or missing Codeman connection")
	}
	job.ClosePrevious = true
	if err := codemanAPIRequest(ctx, http.MethodGet, "/cron/jobs/"+url.PathEscape(id), nil, nil, &job); err != nil || job.ID != id {
		return job, errors.New("source job unavailable")
	}
	if err := job.validate(); err != nil {
		return job, err
	}
	source := sha256.Sum256([]byte(cfg.URL + "\x00" + cfg.Username + "\x00" + id))
	job.ID = fmt.Sprintf("import-%x", source[:16])
	job.Enabled = false
	job.Next = 0
	job.Last = 0
	job.LastStatus = ""
	err := scheduleTx(true, func(d *scheduleData) error {
		if old, ok := d.Jobs[job.ID]; ok {
			job = old
			return nil
		}
		if len(d.Jobs) >= 512 {
			return errors.New("job limit reached")
		}
		d.Jobs[job.ID] = job
		return nil
	})
	return job, err
}

func registerNativeSchedule(api func(string, http.HandlerFunc), ctx context.Context) {
	api("/api/agents/schedule", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == "GET" {
			jobs := []nativeJob{}
			runs := []nativeRun{}
			err := scheduleTx(false, func(d *scheduleData) error {
				for _, j := range d.Jobs {
					jobs = append(jobs, j)
				}
				runs = d.Runs
				return nil
			})
			if err != nil {
				nativeError(w, 500, err.Error())
				return
			}
			sort.Slice(jobs, func(i, j int) bool { return jobs[i].Name < jobs[j].Name })
			sendJSON(w, 200, map[string]any{"ok": true, "jobs": jobs, "runs": runs})
			return
		}
		if !workspaceMethod(w, r, http.MethodPost) {
			return
		}
		var a struct {
			Op      string          `json:"op"`
			ID      string          `json:"id"`
			Job     json.RawMessage `json:"job"`
			Enabled bool            `json:"enabled"`
		}
		if !decodeNative(w, r, &a) {
			return
		}
		if a.Op == "import" {
			job, err := copyNativeJob(r.Context(), a.ID)
			if err != nil {
				nativeError(w, 409, err.Error())
				return
			}
			sendJSON(w, 200, map[string]any{"ok": true, "job": job})
			return
		}
		if a.Op == "run" {
			j, run, e := reserveNativeRun(a.ID, "manual_run_now", time.Now())
			if e != nil {
				nativeError(w, 409, e.Error())
				return
			}
			// A client disconnect cannot accidentally resubmit or abort an accepted run.
			if ctx == nil {
				runNativeJob(r.Context(), j, run)
			} else {
				go runNativeJob(ctx, j, run)
			}
			sendJSON(w, 202, map[string]any{"ok": true, "run": run})
			return
		}
		var job nativeJob
		err := scheduleTx(true, func(d *scheduleData) error {
			old, ok := d.Jobs[a.ID]
			if a.Op == "create" {
				old = nativeJob{}
			}
			if a.Op != "create" && !ok {
				return errors.New("unknown job")
			}
			switch a.Op {
			case "create", "update":
				job = old
				if a.Op == "create" {
					if len(d.Jobs) >= 512 {
						return errors.New("job limit reached")
					}
					job.Enabled = true
					job.ClosePrevious = true
				}
				if e := json.Unmarshal(a.Job, &job); e != nil {
					return e
				}
				// Server-owned IDs, counters and history never come from the browser.
				job.ID = old.ID
				job.Last = old.Last
				job.LastStatus = old.LastStatus
				job.Completed = old.Completed && old.Type == job.Type && old.RunAt == job.RunAt
				if job.Completed {
					job.Enabled = false
				}
				if a.Op == "create" {
					job.ID = nativeagent.NewID()
				}
				if e := job.validate(); e != nil {
					return e
				}
			case "enable":
				job = old
				job.Enabled = a.Enabled
				if a.Enabled {
					job.Completed = false
				}
			case "delete":
				delete(d.Jobs, a.ID)
				return nil
			default:
				return errors.New("unknown schedule action")
			}
			next, e := job.next(time.Now())
			if e != nil {
				return e
			}
			if job.Enabled {
				job.Next = next
			} else {
				job.Next = 0
			}
			d.Jobs[job.ID] = job
			return nil
		})
		if err != nil {
			nativeError(w, 400, err.Error())
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "job": job})
	})
	if ctx != nil {
		go nativeScheduler(ctx)
	}
}
