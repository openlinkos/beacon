package store

import "time"

// Note is a note left on an alert group by a person or an agent: what was found, what was done.
type Note struct {
	By   string    `json:"by"`
	Via  string    `json:"via"` // api or mcp
	Text string    `json:"text"`
	At   time.Time `json:"at"`
	// Run and Reason are the agent run the caller said it acted for, and why (run.go).
	Run    string `json:"run,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Private keeps the note off the public status pages, whatever they publish: its author may not handle
	// alerts, only raise them (RaiseScope).
	Private bool `json:"private,omitempty"`
}

// AgentCall is one call of an agent hook for a group: to wake an agent when the group fired, or to tell
// it that the group resolved. Delivery names the call and stays the same across its attempts. Due is
// when a call that waits goes out: a resolved call waits the hook's resolved_after, so that what the
// agent's earlier run writes after its fix is on the timeline when it is told.
//
// Hook is the rule's ID, and HookName what the rule was called then, when that is not its ID.
type AgentCall struct {
	Hook     string    `json:"hook"`
	HookName string    `json:"hook_name,omitempty"`
	Kind     string    `json:"kind"`  // job, webhook or github
	Event    string    `json:"event"` // firing or resolved
	Delivery string    `json:"delivery"`
	Status   string    `json:"status"` // pending, ok, failed or refused; a job's also running or skipped
	Attempts int       `json:"attempts"`
	Code     int       `json:"code,omitempty"`  // the HTTP status of the last attempt
	Error    string    `json:"error,omitempty"` // why the last attempt failed
	At       time.Time `json:"at"`              // when the call was made
	Due      time.Time `json:"due,omitzero"`    // when it goes out, if it waits
	Done     time.Time `json:"done,omitzero"`
	Reporter string    `json:"reporter,omitempty"`  // principal allowed to report this delivery
	Run      *AgentRun `json:"run,omitempty"`       // the latest reported phase of the external programme
	RunStart *AgentRun `json:"run_start,omitempty"` // a reported start retained after a terminal result
	JobCall
}

// Called is the rule's name for people, empty for a job run by hand.
func (c AgentCall) Called() string { return called(c.Hook, c.HookName) }

func called(id, name string) string {
	if name != "" {
		return name
	}
	return id
}

// Statuses of a call besides pending, ok and failed; only one of the kind job runs or is skipped.
const (
	CallRunning = "running" // the job goes on
	CallSkipped = "skipped" // it was not started: the run before goes on, or the rule ran too often
	CallRefused = "refused" // it could not be, or the rule does not take the alert: Reason and Error say why
)

// KindJob is the kind of a call that runs a saved job on machines: by a healing rule, or by hand from the
// alert (Hook empty, By who did).
const KindJob = "job"

// JobCall is what a call of the kind job has more: the saved job and its name then, the machines, whose
// rights it ran with, the run in the execution history once it started, and the stable code of why it did
// not.
type JobCall struct {
	SavedJob string   `json:"saved_job,omitempty"`
	JobName  string   `json:"job_name,omitempty"`
	Machines []string `json:"machines,omitempty"`
	By       string   `json:"by,omitempty"`
	Job      string   `json:"job,omitempty"`
	Reason   string   `json:"reason,omitempty"`
}

// AgentRun is an execution report for an accepted hook delivery. The time is when Beacon recorded it.
type AgentRun struct {
	Status   string    `json:"status"`
	ExitCode *int      `json:"exit_code,omitempty"`
	At       time.Time `json:"at"`
	By       string    `json:"by"`
	Via      string    `json:"via"`
}

// ProbeRun records what each expected target and location returned during an alert's on-demand check.
type ProbeRun struct {
	ID        string             `json:"id"`
	At        time.Time          `json:"at"` // when Beacon finished collecting these results
	By        string             `json:"by"`
	Via       string             `json:"via"`
	ActorKind string             `json:"actor_kind,omitempty"`
	Results   []ProbeObservation `json:"results"`
}

type ProbeObservation struct {
	Location string `json:"location"`
	Instance string `json:"instance"`
	Module   string `json:"module"`
	Status   string `json:"status"` // ok, failed or missing
	Reason   string `json:"reason,omitempty"`
	HTTPCode int    `json:"http_status,omitempty"`
}
