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
}

// AgentCall is one call of an agent hook for a group: to wake an agent when the group fired, or to tell
// it that the group resolved. Delivery names the call and stays the same across its attempts. Due is
// when a call that waits goes out: a resolved call waits the hook's resolved_after, so that what the
// agent's earlier run writes after its fix is on the timeline when it is told.
type AgentCall struct {
	Hook     string    `json:"hook"`
	Kind     string    `json:"kind"`  // webhook or github
	Event    string    `json:"event"` // firing or resolved
	Delivery string    `json:"delivery"`
	Status   string    `json:"status"` // pending, ok or failed
	Attempts int       `json:"attempts"`
	Code     int       `json:"code,omitempty"`  // the HTTP status of the last attempt
	Error    string    `json:"error,omitempty"` // why the last attempt failed
	At       time.Time `json:"at"`              // when the call was made
	Due      time.Time `json:"due,omitzero"`    // when it goes out, if it waits
	Done     time.Time `json:"done,omitzero"`
	Reporter string    `json:"reporter,omitempty"`  // principal allowed to report this delivery
	Run      *AgentRun `json:"run,omitempty"`       // the latest reported phase of the external programme
	RunStart *AgentRun `json:"run_start,omitempty"` // a reported start retained after a terminal result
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
