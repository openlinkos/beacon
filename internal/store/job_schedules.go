package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// Saved jobs: a person's or an agent's command on machines, kept under a name and run by hand or on a
// schedule (a cron expression in a time zone, or every so many minutes), as a job of its own each time,
// always as whoever made it and only as far as they may still reach the machines, checked afresh at each run.
// The saved job keeps the history of its runs; each run is a normal job, with each machine's run a
// recorded session.

var bucketJobSchedules = []byte("job_schedules")

// MaxScheduleRuns is how many runs a saved job keeps in its history; the jobs themselves are kept as
// long as jobs are.
const MaxScheduleRuns = 50

// Schedule run states.
const (
	RunStarted = "started" // a job started: Job names it
	RunRefused = "refused" // its maker may not run it now: Error says why
	RunSkipped = "skipped" // the run before was still going
)

// ScheduleRun is one time a saved job came due, or was run by hand.
type ScheduleRun struct {
	At    time.Time `json:"at"`
	Job   string    `json:"job,omitempty"`
	State string    `json:"state"`
	Error string    `json:"error,omitempty"`
}

// JobSchedule is a saved job: a command run on machines, on a schedule given as Cron (five fields in
// TimeZone, UTC when none) or Every (minutes), or only by hand when it has neither. Creator is the
// principal that made it (user:NAME or agent:NAME) and runs it; Enabled is whether its schedule starts it,
// and Next its next run while it does. CreatorCred is the OAuth sign-in (grant:ID) an agent saved it
// through: it runs with no more than that sign-in allows, and not once it has ended.
type JobSchedule struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Command     string        `json:"command"`
	Machines    []string      `json:"machines,omitempty"`
	Groups      []string      `json:"groups,omitempty"`
	Account     string        `json:"account,omitempty"`
	Cwd         string        `json:"cwd,omitempty"`
	Timeout     int           `json:"timeout,omitempty"`
	Cron        string        `json:"cron,omitempty"`
	Every       int           `json:"every,omitempty"`
	TimeZone    string        `json:"time_zone,omitempty"`
	Enabled     bool          `json:"enabled"`
	Creator     string        `json:"creator"`
	CreatorName string        `json:"creator_name"`
	CreatorCred string        `json:"creator_cred,omitempty"`
	Next        time.Time     `json:"next_run,omitzero"`
	Runs        []ScheduleRun `json:"runs,omitempty"` // the latest first
	Version     int64         `json:"version"`
	Created     time.Time     `json:"created"`
	Updated     time.Time     `json:"updated,omitzero"`
	UpdatedBy   string        `json:"updated_by,omitempty"`
}

// ErrBadSchedule is a saved job that cannot be kept.
var ErrBadSchedule = errors.New("invalid job")

func (j JobSchedule) location() (*time.Location, error) {
	if j.TimeZone == "" {
		return time.UTC, nil
	}
	return time.LoadLocation(j.TimeZone)
}

// CheckSchedule says what is wrong with a saved job's own fields, if anything.
func CheckSchedule(j JobSchedule) error {
	switch {
	case strings.TrimSpace(j.Name) == "" || utf8.RuneCountInString(j.Name) > 100 || strings.ContainsAny(j.Name, "\r\n"):
		return fmt.Errorf("%w: a job's name is 1 to 100 characters on one line", ErrBadSchedule)
	case strings.TrimSpace(j.Command) == "" || len(j.Command) > 16<<10:
		return fmt.Errorf("%w: command is 1 byte to 16 KiB", ErrBadSchedule)
	case len(j.Machines)+len(j.Groups) == 0:
		return fmt.Errorf("%w: name the machines, or machine groups", ErrBadSchedule)
	case j.Cron != "" && j.Every != 0:
		return fmt.Errorf("%w: give cron (five fields) or every (minutes), not both; neither for a job run by hand", ErrBadSchedule)
	case j.Every != 0 && (j.Every < 1 || j.Every > 7*24*60):
		return fmt.Errorf("%w: every is 1 to 10080 minutes", ErrBadSchedule)
	case j.Timeout < 0 || j.Timeout > 600:
		return fmt.Errorf("%w: timeout is 0 (the default) to 600 seconds", ErrBadSchedule)
	}
	if j.Cron != "" {
		if _, err := parseCron(j.Cron); err != nil {
			return fmt.Errorf("%w: cron: %w", ErrBadSchedule, err)
		}
	}
	if _, err := j.location(); err != nil {
		return fmt.Errorf("%w: time_zone %q is not a time zone such as Asia/Shanghai", ErrBadSchedule, j.TimeZone)
	}
	return nil
}

// Scheduled reports whether the job has a schedule; one without is run by hand.
func (j JobSchedule) Scheduled() bool { return j.Cron != "" || j.Every != 0 }

// NextRun is the first run after after: the next minute the cron expression matches in the schedule's
// time zone (within a year), or after plus Every minutes. Zero when there is none, as for a job run by
// hand.
func (j JobSchedule) NextRun(after time.Time) time.Time {
	if !j.Scheduled() {
		return time.Time{}
	}
	if j.Every > 0 {
		return after.Add(time.Duration(j.Every) * time.Minute).Truncate(time.Second)
	}
	c, err := parseCron(j.Cron)
	if err != nil {
		return time.Time{}
	}
	loc, err := j.location()
	if err != nil {
		return time.Time{}
	}
	t := after.Truncate(time.Minute).Add(time.Minute)
	for limit := t.Add(366 * 24 * time.Hour); t.Before(limit); t = t.Add(time.Minute) {
		if c.matches(t.In(loc)) {
			return t.UTC()
		}
	}
	return time.Time{}
}

func normalSchedule(j *JobSchedule) {
	j.Name, j.Command, j.Account, j.Cwd = strings.TrimSpace(j.Name), strings.TrimSpace(j.Command), strings.TrimSpace(j.Account), strings.TrimSpace(j.Cwd)
	j.Cron, j.TimeZone = strings.Join(strings.Fields(j.Cron), " "), strings.TrimSpace(j.TimeZone)
	j.Machines, j.Groups = compactNames(j.Machines), compactNames(j.Groups)
}

func getSchedule(tx kv.Tx, id string) (JobSchedule, bool) {
	var j JobSchedule
	return j, decodeKey(tx, bucketJobSchedules, []byte(id), &j)
}

func putSchedule(tx kv.Tx, j JobSchedule) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return tx.Put(bucketJobSchedules, []byte(j.ID), b)
}

// JobSchedules lists the saved jobs, by name.
func (s *Store) JobSchedules() []JobSchedule {
	var out []JobSchedule
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketJobSchedules, kv.Range{}, func(_, v []byte) bool {
			var j JobSchedule
			if json.Unmarshal(v, &j) == nil {
				out = append(out, j)
			}
			return true
		})
		return nil
	})
	slices.SortFunc(out, func(a, b JobSchedule) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

// JobSchedule returns the saved job with id.
func (s *Store) JobSchedule(id string) (JobSchedule, bool) {
	var j JobSchedule
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		j, ok = getSchedule(tx, id)
		return nil
	})
	return j, ok
}

// ScheduleCheck decides, in the same transaction, whether a saved job may change from before (nil: a new
// one) to after (nil: removed), and may say in after which sign-in it is held to from now on (CreatorCred).
type ScheduleCheck func(before, after *JobSchedule) error

// SaveJobSchedule adds a saved job (no ID) or replaces one at version ifVersion (0: whatever it is), with
// its next run worked out afresh; the change and its audit entry are one write. The history of runs and
// who made it are kept.
func (s *Store) SaveJobSchedule(j JobSchedule, ifVersion int64, actor, via string, check ScheduleCheck, why ...Cause) (before *JobSchedule, after JobSchedule, err error) {
	normalSchedule(&j)
	if err := CheckSchedule(j); err != nil {
		return nil, JobSchedule{}, err
	}
	now := s.now().UTC()
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		before = nil
		action := "job_schedule_add"
		if j.ID == "" {
			j.ID, j.Version, j.Created, j.Runs = newRuleID("js-"), 1, now, nil
		} else {
			old, ok := getSchedule(tx, j.ID)
			if !ok {
				return fmt.Errorf("%w: no saved job %q", ErrNotFound, j.ID)
			}
			if ifVersion != 0 && ifVersion != old.Version {
				return ErrConflict
			}
			before, action = &old, "job_schedule_update"
			j.Version, j.Created, j.Runs = old.Version+1, old.Created, old.Runs
			j.Creator, j.CreatorName, j.CreatorCred = old.Creator, old.CreatorName, old.CreatorCred
			j.Updated, j.UpdatedBy = now, actor
		}
		j.Next = time.Time{}
		if j.Enabled {
			j.Next = j.NextRun(now)
		}
		if check != nil {
			if err := check(before, &j); err != nil {
				return err
			}
		}
		if err := putSchedule(tx, j); err != nil {
			return err
		}
		after = j
		return s.audit.AppendTx(raw, &events.Event{Time: now, Actor: actor, Via: via, Context: causeContext(why), Action: action, Object: "schedule:" + j.ID,
			Detail: scheduleSummary(j)})
	})
	return before, after, err
}

// DeleteJobSchedule removes a saved job; its runs stay on record.
func (s *Store) DeleteJobSchedule(id, actor, via string, check ScheduleCheck, why ...Cause) (JobSchedule, error) {
	var old JobSchedule
	err := s.db.Update(func(tx kv.Tx) error {
		var ok bool
		if old, ok = getSchedule(tx, id); !ok {
			return fmt.Errorf("%w: no saved job %q", ErrNotFound, id)
		}
		if check != nil {
			if err := check(&old, nil); err != nil {
				return err
			}
		}
		return tx.Delete(bucketJobSchedules, []byte(id))
	})
	if err != nil {
		return JobSchedule{}, err
	}
	_ = s.Audit(AuditEntry{Actor: actor, Via: via, Run: causeOf(why).Run, Reason: causeOf(why).Reason, Action: "job_schedule_remove", Target: "schedule:" + id, Detail: scheduleSummary(old)})
	return old, nil
}

// DueSchedules lists the enabled jobs whose next run is at or before now.
func (s *Store) DueSchedules(now time.Time) []JobSchedule {
	var out []JobSchedule
	for _, j := range s.JobSchedules() {
		if j.Enabled && !j.Next.IsZero() && !now.Before(j.Next) {
			out = append(out, j)
		}
	}
	return out
}

// TakeScheduleRun takes the run that j, as read, is due for, before it starts: its next run moves on from
// now, and only whoever moved it starts it. So no run starts twice, whether two instances saw it due or
// Beacon stopped in the middle. It reports false when the run was taken already, or the job was changed or
// removed meanwhile.
func (s *Store) TakeScheduleRun(j JobSchedule, now time.Time) (bool, error) {
	taken := false
	err := s.db.Update(func(tx kv.Tx) error {
		cur, ok := getSchedule(tx, j.ID)
		if taken = ok && cur.Enabled && cur.Version == j.Version && cur.Next.Equal(j.Next); !taken {
			return nil
		}
		cur.Next = cur.NextRun(now)
		return putSchedule(tx, cur)
	})
	return taken && err == nil, err
}

// RecordScheduleRun keeps a run in the saved job's history.
func (s *Store) RecordScheduleRun(id string, run ScheduleRun) (JobSchedule, error) {
	var j JobSchedule
	err := s.db.Update(func(tx kv.Tx) error {
		var ok bool
		if j, ok = getSchedule(tx, id); !ok {
			return fmt.Errorf("%w: no saved job %q", ErrNotFound, id)
		}
		j.Runs = append([]ScheduleRun{run}, j.Runs...)
		if len(j.Runs) > MaxScheduleRuns {
			j.Runs = j.Runs[:MaxScheduleRuns]
		}
		return putSchedule(tx, j)
	})
	return j, err
}

// scheduleSummary says a saved job in a line, for the audit log.
func scheduleSummary(j JobSchedule) string {
	when := "by hand"
	switch {
	case j.Every != 0:
		when = "every " + fmt.Sprint(j.Every) + " minutes"
	case j.Cron != "":
		zone := j.TimeZone
		if zone == "" {
			zone = "UTC"
		}
		when = "cron " + j.Cron + " " + zone
	}
	where := append(slices.Clone(j.Machines), func() []string {
		var out []string
		for _, g := range j.Groups {
			out = append(out, "group:"+g)
		}
		return out
	}()...)
	out := fmt.Sprintf("%q: %s on %s as %s", j.Name, when, strings.Join(where, ","), j.CreatorName)
	if !j.Enabled {
		out += "; disabled"
	}
	cmd := j.Command
	if len(cmd) > 200 {
		cmd = cmd[:200] + "…"
	}
	return out + ": " + cmd
}
