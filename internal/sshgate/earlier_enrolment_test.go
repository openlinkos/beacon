package sshgate

import (
	"errors"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestJobOfAnEarlierEnrolment: a job whose sessions are not kept, on a machine enrolled again under the
// same name since, is not for whoever covers the new machine: neither itself, nor on the list, nor by the
// audit log's detail. One run since is.
func TestJobOfAnEarlierEnrolment(t *testing.T) {
	t.Parallel()
	e := setup(t)
	added := time.Now().UTC().Add(-time.Hour)
	if _, err := e.st.RegisterMachine(store.Machine{Name: "edge-9", User: "beacon", Added: added}, nil, "api"); err != nil {
		t.Fatal(err)
	}
	for id, at := range map[string]time.Time{"20260101-000000-aaaaaa": added.Add(-time.Hour), "20260101-000000-bbbbbb": added.Add(time.Minute)} {
		if err := e.st.PutJob(store.Job{ID: id, Command: "uptime", Actor: "alice", Principal: "user:alice", Via: "api", State: store.JobDone, Created: at,
			Results: []store.JobResult{{Machine: "edge-9", State: "ok", Session: id + "-1", Output: "up"}}}); err != nil {
			t.Fatal(err)
		}
	}
	p := store.Principal{Token: "ci", Scopes: []string{"status:read", "sessions:read"}, MachineAccess: store.NamedAccess("edge-9")}
	if j, err := e.g.Job(p, "20260101-000000-aaaaaa"); !errors.Is(err, ErrNoJob) {
		t.Errorf("the job on the machine before: %+v %v", j, err)
	}
	if j, err := e.g.Job(p, "20260101-000000-bbbbbb"); err != nil || j.Results[0].Output != "up" {
		t.Errorf("the job since: %+v %v", j, err)
	}
	jobs, err := e.g.Jobs(p, JobFilter{Limit: 10})
	if err != nil || len(jobs) != 1 || jobs[0].ID != "20260101-000000-bbbbbb" {
		t.Errorf("the list of jobs: %+v %v", jobs, err)
	}
	may := e.g.MayReadJobs(p, []store.AuditEntry{{Action: "job_start", Target: "20260101-000000-aaaaaa"}, {Action: "job_start", Target: "20260101-000000-bbbbbb"},
		{Action: "job_start", Target: "20250101-000000-cccccc"}, {Action: "job_schedule_add", Target: "schedule:js-1"}})
	if may[0] || !may[1] || may[2] || may[3] {
		t.Errorf("the audit log's details: %v", may)
	}
}
