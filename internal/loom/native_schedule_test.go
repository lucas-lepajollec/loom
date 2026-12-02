package loom

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativeScheduleOnceClaimSurvivesRestart(t *testing.T) {
	testHome(t)
	now := time.Now()
	const id = "one"
	e := scheduleTx(true, func(d *scheduleData) error {
		d.Jobs[id] = nativeJob{ID: id, Type: "once", RunAt: now.UnixMilli(), Next: now.UnixMilli(), Enabled: true}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	var got atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			_, _, e := reserveNativeRun(id, "scheduled", now)
			if e == nil {
				got.Add(1)
			}
		})
	}
	wg.Wait()
	if got.Load() != 1 {
		t.Fatal(got.Load())
	}
	if e = scheduleTx(false, func(d *scheduleData) error {
		if !d.Jobs[id].Completed || d.Jobs[id].Enabled || len(d.Runs) != 1 {
			t.Fatal(d)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
func TestNativeScheduleCalendarAndPath(t *testing.T) {
	loc, e := time.LoadLocation("Europe/Paris")
	if e != nil {
		t.Fatal(e)
	}
	j := nativeJob{Type: "weekly", Zone: "Europe/Paris", Weekly: "09:15", Days: []int{1}}
	before := time.Date(2026, 3, 28, 12, 0, 0, 0, loc)
	next, e := j.next(before)
	if e != nil || time.UnixMilli(next).In(loc).Format("2006-01-02 15:04 MST") != "2026-03-30 09:15 CEST" {
		t.Fatal(next, e)
	}
	j.Dir = t.TempDir()
	j.PromptMode = "prompt_file_path"
	j.File = "../outside"
	if _, e = j.prompt(); e == nil {
		t.Fatal("escaped working directory")
	}
}

func TestNativeScheduleSkipRacingLaunch(t *testing.T) {
	testHome(t)
	now := time.Now()
	if err := scheduleTx(true, func(d *scheduleData) error {
		for _, id := range []string{"a", "b"} {
			d.Jobs[id] = nativeJob{ID: id, Agent: "shell", Type: "once", Next: now.UnixMilli(), Enabled: true, Concurrency: "skip_if_same_agent_running"}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, r, e := reserveNativeRun("a", "scheduled", now); e != nil || r.Status != "created" {
		t.Fatal(r, e)
	}
	j, r, e := reserveNativeRun("b", "scheduled", now)
	if e != nil || r.Status != "skipped" || j.Next <= now.UnixMilli() || j.Completed || !j.Enabled {
		t.Fatal(j, r, e)
	}
}
