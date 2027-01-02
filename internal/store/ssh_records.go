package store

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// Command records and file transfers: one record for every command run on a machine (a shell's lines,
// a command, a job's) and every file moved to or from one (SFTP, scp, the file tools), across sessions,
// in event logs of their own with the audit log's hash chain. They are kept as long as sessions are
// (ssh.keep), and pruned with them.

// CommandRecord is one command run on a machine. Offset is where it starts in its session's recording,
// in seconds. Risk and Rule are on records from before command rules were removed: high when an alert
// rule matched the command, blocked when a block rule refused it, and the rule's name.
//
// A statement sent to a database is a command record of kind sql (KindSQL): its session is the forward or
// the connection Beacon made to a database it keeps the login of (Machine DatabaseTarget, Account the
// database's account), Offset how far into it the statement came, Command the statement's text,
// Database and DatabaseUser the database and the user it went to, and Prepared says it was prepared to
// run later, perhaps many times, with parameters that are not recorded. Where Beacon read the server's
// answer (on a database it keeps the login of), Rows is how many rows the statement returned or
// affected, Error the server's error (its code and message), and Ms how long the answer took.
//
// A command whose session ended before it ran (the machine refused it, access ended first, Beacon could
// not sign in to a Telnet device) is on record too, without an exit status: Error says why it did not run.
type CommandRecord struct {
	Seq       uint64    `json:"seq"`
	Time      time.Time `json:"time"`
	Session   string    `json:"session"`
	Offset    float64   `json:"offset"`
	Actor     string    `json:"actor"`
	Person    string    `json:"person,omitempty"`
	Agent     string    `json:"agent,omitempty"`
	Principal string    `json:"principal,omitempty"`
	Via       string    `json:"via"`
	Kind      string    `json:"kind"` // shell, exec, job, sql, kube_exec or beacon
	Machine   string    `json:"machine"`
	Account   string    `json:"account,omitempty"`
	Command   string    `json:"command"`
	// Within is the command it was entered inside, sudo -i say; empty at the machine's own shell.
	Within       string `json:"within,omitempty"`
	Exit         *int   `json:"exit,omitempty"`
	Ms           int64  `json:"duration_ms,omitempty"`
	Risk         string `json:"risk,omitempty"`
	Rule         string `json:"rule,omitempty"`
	Database     string `json:"database,omitempty"`
	DatabaseUser string `json:"database_user,omitempty"`
	Prepared     bool   `json:"prepared,omitempty"`
	Rows         *int64 `json:"rows,omitempty"`
	// Reply is, for a Redis command, the type of the server's reply and its size (array of 3, bulk
	// string of 12 bytes, integer, nil): its value is not kept.
	Reply string `json:"reply,omitempty"`
	Error string `json:"error,omitempty"`
	// Run is the agent run the client said the command was for, and Reason why (run.go).
	Run    string `json:"run,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Secrets are the vault's secrets the command was given, which it is recorded without.
	Secrets []UsedSecret `json:"secrets,omitempty"`
	// Running says the command runs still, in a session open now: it has no record yet (Seq 0), and none
	// is stored so.
	Running bool `json:"running,omitempty"`
	// SessionState and RecordingAvailable say what is there of its session as the record is read, for a
	// list to offer its replay or not; neither is stored. SessionState is live (open now), ended or gone
	// (deleted since, or never kept: its output and its recording are gone with it), and
	// RecordingAvailable whether the session keeps a recording that can be played.
	SessionState       string `json:"session_state,omitempty"`
	RecordingAvailable *bool  `json:"recording_available,omitempty"`
}

// UsedSecret is a field of a vault item a command was given: the item's id and name, the field, and As, the
// environment variable it was in (of a file, the one with its path) or stdin. An item in someone's own vault
// is named by its id alone.
type UsedSecret struct {
	Item  string `json:"item"`
	Name  string `json:"name,omitempty"`
	Field string `json:"field,omitempty"`
	As    string `json:"as,omitempty"`
}

// The states of a command record's session, as the record is read.
const (
	SessionLive  = "live"
	SessionEnded = "ended"
	SessionGone  = "gone"
)

// MarshalJSON writes the record with duration_ms wherever Beacon timed it, a duration under a
// millisecond as 0: a command that ended (with its exit) and a statement whose answer Beacon read (its
// rows or its error). Where it is not known, as of a command that did not run, duration_ms is left out.
func (c CommandRecord) MarshalJSON() ([]byte, error) {
	type plain CommandRecord
	out := struct {
		plain
		Ms *int64 `json:"duration_ms,omitempty"`
	}{plain: plain(c)}
	if c.Ms != 0 || c.Exit != nil || c.Rows != nil || c.Reply != "" || c.Error != "" && c.Kind == KindSQL {
		ms := c.Ms
		out.Ms = &ms
	}
	return json.Marshal(out)
}

// KindSQL is the kind of a command record that is a statement sent to a database through a forward.
const KindSQL = "sql"

// KindBeacon is the kind of a command record that is a command Beacon ran for one of its own pages: a
// machine's users read for a person to choose accounts from, a pod's files listed. The session is the
// person's who opened the page.
const KindBeacon = "beacon"

// The operations of a file transfer: those that move a file, to the machine and from it, and what is done to
// files on it. A chmod sets permissions alone; attributes are the others, or several set at once.
const (
	TransferUpload     = "upload"
	TransferDownload   = "download"
	TransferChmod      = "chmod"
	TransferAttributes = "attributes"
	TransferSymlink    = "symlink"
	TransferHardlink   = "hardlink"
	TransferCopy       = "copy"
)

// commandContext is what a command record keeps beyond the event's own fields.
type commandContext struct {
	Session      string  `json:"session"`
	Offset       float64 `json:"offset"`
	Agent        string  `json:"agent,omitempty"`
	Principal    string  `json:"principal,omitempty"`
	Account      string  `json:"account,omitempty"`
	Within       string  `json:"within,omitempty"`
	Exit         *int    `json:"exit,omitempty"`
	Ms           int64   `json:"ms,omitempty"`
	Rule         string  `json:"rule,omitempty"`
	Database     string  `json:"database,omitempty"`
	DatabaseUser string  `json:"database_user,omitempty"`
	Prepared     bool    `json:"prepared,omitempty"`
	Rows         *int64  `json:"rows,omitempty"`
	Reply        string  `json:"reply,omitempty"`
	Error        string  `json:"error,omitempty"`
	Run          string  `json:"run,omitempty"`
	Reason       string  `json:"reason,omitempty"`

	Secrets []UsedSecret `json:"secrets,omitempty"`
}

// RecordCommand appends a command record.
func (s *Store) RecordCommand(r CommandRecord) error { return s.RecordCommands([]CommandRecord{r}) }

// RecordCommands appends command records in the order given, in one write.
func (s *Store) RecordCommands(rs []CommandRecord) error {
	es := make([]events.Event, 0, len(rs))
	for _, r := range rs {
		es = append(es, s.commandEvent(r))
	}
	return s.cmds.AppendAll(es)
}

// RecordCommandSeq appends one command record and returns its sequence number, for an answer that names
// it (where its output is read).
func (s *Store) RecordCommandSeq(r CommandRecord) (uint64, error) {
	e, err := s.cmds.Append(s.commandEvent(r))
	return e.Seq, err
}

func (s *Store) commandEvent(r CommandRecord) events.Event {
	if r.Time.IsZero() {
		r.Time = s.now().UTC()
	}
	c, _ := json.Marshal(commandContext{Session: r.Session, Offset: r.Offset, Agent: r.Agent, Principal: r.Principal, Account: r.Account,
		Within: r.Within, Exit: r.Exit, Ms: r.Ms, Rule: r.Rule, Database: r.Database, DatabaseUser: r.DatabaseUser, Prepared: r.Prepared,
		Rows: r.Rows, Reply: r.Reply, Error: r.Error, Run: r.Run, Reason: r.Reason, Secrets: r.Secrets})
	return events.Event{Time: r.Time, Actor: r.Actor, OnBehalf: r.Person, Via: r.Via, Action: r.Kind,
		Object: r.Machine, Detail: r.Command, Reason: r.Risk, Context: string(c)}
}

// RecordFilter narrows command records and file transfers. Person matches a person and their agents;
// Actor who acted exactly (person, person / agent, token); By either (RanBy); Exclude leaves kinds out; Search a part of the
// command or the path; Account and Session the machine's account and the session, exactly; Failed those
// that ended with an exit status that is not 0 or with an error; Run the records of one agent run
// and Alert those of every run for an alert group (run.go). Ascending and After read them oldest first,
// after a place (events.Filter); MaxSeq leaves out those written after it.
type RecordFilter struct {
	Person, Actor, Machine, Kind, Risk, Search string
	By                                         string
	Account, Session                           string
	Exclude                                    []string
	Failed                                     bool
	From, To                                   time.Time
	Limit, Offset                              int
	Run, Alert                                 string
	Ascending, After                           bool
	AfterTime                                  time.Time
	AfterSeq                                   uint64
	Seq                                        uint64 // the one record with this sequence number
	MaxSeq                                     uint64
	// Resume reads the records written after the one with the sequence ResumeAfter, in the order they were
	// written, when what they record ended: a command that ran for an hour comes after those that began and
	// ended meanwhile, and none is missed.
	Resume      bool
	ResumeAfter uint64
}

func (f RecordFilter) events() events.Filter {
	holds := ofRun(f.Run, f.Alert)
	if f.Session != "" {
		holds = append(holds, contextField("session", f.Session))
		// a session's id begins with the second its connection opened: nothing of it is older
		if t, err := time.Parse(sessionStamp, f.Session[:min(len(f.Session), len(sessionStamp))]); err == nil && t.Add(-time.Minute).After(f.From) {
			f.From = t.Add(-time.Minute)
		}
	}
	if f.Account != "" {
		holds = append(holds, contextField("account", f.Account))
	}
	out := events.Filter{Actor: f.Actor, ActorOrPart: f.By, OnBehalf: f.Person, Action: f.Kind, NotActions: f.Exclude, Object: f.Machine, Reason: f.Risk,
		DetailContains: f.Search, From: f.From, To: f.To, Limit: f.Limit, Offset: f.Offset,
		ContextHolds: holds, ContextFailed: f.Failed, Ascending: f.Ascending, After: f.After, AfterTime: f.AfterTime, AfterSeq: f.AfterSeq,
		Seq: f.Seq, MaxSeq: f.MaxSeq}
	if f.Resume {
		out.Recorded, out.MinSeq = true, f.ResumeAfter+1
	}
	return out
}

// sessionStamp is how a session's id begins.
const sessionStamp = "20060102-150405"

// contextField is a field of a record's context as it is written there.
func contextField(name, value string) string {
	v, _ := json.Marshal(value)
	return `"` + name + `":` + string(v)
}

// Running reports whether f selects c, a command that runs still, as it would select its record: not by
// what it does not have yet, a sequence number or a result.
func (f RecordFilter) Running(c CommandRecord) bool {
	return (f.Person == "" || c.Person == f.Person) && (f.Actor == "" || c.Actor == f.Actor) && (f.By == "" || RanBy(c.Actor, f.By)) &&
		(f.Machine == "" || c.Machine == f.Machine) &&
		(f.Kind == "" || c.Kind == f.Kind) && !slices.Contains(f.Exclude, c.Kind) && f.Risk == "" && !f.Failed && f.Seq == 0 &&
		(f.Search == "" || strings.Contains(strings.ToLower(c.Command), strings.ToLower(f.Search))) &&
		(f.Account == "" || c.Account == f.Account) && (f.Session == "" || c.Session == f.Session) && OfRun(c.Run, f.Run, f.Alert) &&
		(f.From.IsZero() || !c.Time.Before(f.From)) && (f.To.IsZero() || !c.Time.After(f.To))
}

// CommandRecords returns the command records matching f, newest first by the time they started, and how
// many match in all.
func (s *Store) CommandRecords(f RecordFilter) ([]CommandRecord, int, error) {
	return s.CommandRecordsOn(f, nil)
}

// CommandRecordsOn is CommandRecords within scope only (nil: any record).
func (s *Store) CommandRecordsOn(f RecordFilter, scope *RecordScope) ([]CommandRecord, int, error) {
	if scope.none() {
		return []CommandRecord{}, 0, nil
	}
	if r, ok := s.Session(f.Session); ok && !f.Resume { // its commands ran on its machine, before it ended: found by index
		if f.Machine == "" {
			f.Machine = r.Machine
		}
		if end := r.Ended.Add(time.Minute); !r.Ended.IsZero() && (f.To.IsZero() || end.Before(f.To)) {
			f.To = end
		}
	}
	ef := f.events()
	ef.ByTime = !f.Resume
	scope.narrow(&ef)
	got, total, err := s.cmds.Query(ef)
	if err != nil {
		return nil, 0, err
	}
	out := make([]CommandRecord, 0, len(got))
	for _, e := range got {
		out = append(out, commandOf(e))
	}
	return out, total, nil
}

func commandOf(e events.Event) CommandRecord {
	var c commandContext
	_ = json.Unmarshal([]byte(e.Context), &c)
	return CommandRecord{Seq: e.Seq, Time: e.Time, Session: c.Session, Offset: c.Offset, Actor: e.Actor, Person: e.OnBehalf,
		Agent: c.Agent, Principal: c.Principal, Via: e.Via, Kind: e.Action, Machine: e.Object, Account: c.Account, Command: e.Detail,
		Within: c.Within, Exit: c.Exit, Ms: c.Ms, Risk: e.Reason, Rule: c.Rule, Database: c.Database, DatabaseUser: c.DatabaseUser, Prepared: c.Prepared,
		Rows: c.Rows, Reply: c.Reply, Error: c.Error, Run: c.Run, Reason: c.Reason, Secrets: c.Secrets}
}

// CommandRecordsWhere returns the command records f selects (Object is the machine, Action the kind,
// OnBehalf the person), in f's order, as far as f's limit.
func (s *Store) CommandRecordsWhere(f events.Filter) ([]CommandRecord, error) {
	got, _, err := s.cmds.Query(f)
	if err != nil {
		return nil, err
	}
	out := make([]CommandRecord, 0, len(got))
	for _, e := range got {
		out = append(out, commandOf(e))
	}
	return out, nil
}

// LastCommand is the sequence number of the newest command record written; 0 when there is none.
func (s *Store) LastCommand() uint64 {
	seq, _ := s.cmds.Head()
	return seq
}

// CommandTallies counts the command records within scope (nil: any) from start to end, the kinds in
// exclude left out, by slots of width, who ran them and where, without reading them.
func (s *Store) CommandTallies(ctx context.Context, scope *RecordScope, exclude []string, start, end time.Time, width time.Duration) ([]events.Tally, error) {
	if scope.none() {
		return nil, nil
	}
	f := events.Filter{NotActions: exclude, To: end}
	scope.narrow(&f)
	return s.cmds.Tallies(ctx, f, start, width)
}

// CommandsOf counts the command records of each session named, by its id, within scope only (nil: any),
// in one query. A session without any has no count.
func (s *Store) CommandsOf(ctx context.Context, sessions []SessionRecord, scope *RecordScope) (map[string]int, error) {
	return s.countOf(ctx, s.cmds, sessions, scope)
}

// TransfersOf counts the file transfers of each session named, as CommandsOf counts its commands.
func (s *Store) TransfersOf(ctx context.Context, sessions []SessionRecord, scope *RecordScope) (map[string]int, error) {
	return s.countOf(ctx, s.moves, sessions, scope)
}

func (s *Store) countOf(ctx context.Context, log *events.Log, sessions []SessionRecord, scope *RecordScope) (map[string]int, error) {
	var f events.Filter
	of := map[string]bool{}
	for _, r := range sessions {
		if !scope.Holds(r.Machine, r.Started) {
			continue
		}
		if len(of) == 0 || r.Started.Before(f.From) {
			f.From = r.Started
		}
		end := r.Ended
		if end.IsZero() {
			end = s.now()
		}
		if end.After(f.To) {
			f.To = end
		}
		if !slices.Contains(f.Objects, r.Machine) {
			f.Objects = append(f.Objects, r.Machine)
		}
		of[r.ID] = true
	}
	if len(of) == 0 {
		return map[string]int{}, nil
	}
	f.From, f.To = f.From.Add(-time.Minute), f.To.Add(time.Minute) // their commands ran while they did
	out, err := log.CountByField(ctx, f, "session")
	maps.DeleteFunc(out, func(id string, _ int) bool { return !of[id] })
	return out, err
}

// CommandRecord returns the command record with sequence number seq.
func (s *Store) CommandRecord(seq uint64) (CommandRecord, bool) {
	if seq == 0 {
		return CommandRecord{}, false
	}
	got, _, err := s.CommandRecords(RecordFilter{Seq: seq, Limit: 1})
	if err != nil || len(got) == 0 {
		return CommandRecord{}, false
	}
	return got[0], true
}

// TransferRecord is one file operation on a machine: a file uploaded or downloaded (Size its bytes, as
// far as they went), or a file or directory removed, renamed or made. Result is ok, failed or denied
// (refused by an access rule).
type TransferRecord struct {
	Seq       uint64    `json:"seq"`
	Time      time.Time `json:"time"`
	Session   string    `json:"session"`
	Actor     string    `json:"actor"`
	Person    string    `json:"person,omitempty"`
	Agent     string    `json:"agent,omitempty"`
	Principal string    `json:"principal,omitempty"`
	Via       string    `json:"via"`
	Machine   string    `json:"machine"`
	Account   string    `json:"account,omitempty"`
	Operation string    `json:"operation"` // upload, download, remove, rename, mkdir, rmdir, chmod, attributes, symlink, hardlink, copy
	Path      string    `json:"path"`
	To        string    `json:"to,omitempty"`       // a rename's new path, a copy's, or what a link points at
	Mode      string    `json:"mode,omitempty"`     // new permissions, in octal: 0755
	Owner     string    `json:"owner,omitempty"`    // a new owner and group, as numbers: 1000:1000
	NewSize   *int64    `json:"new_size,omitempty"` // the size a file was cut or extended to
	Modified  time.Time `json:"modified,omitzero"`  // the time of its last change, as it was set
	Size      int64     `json:"size"`
	Result    string    `json:"result"`
	Error     string    `json:"error,omitempty"`
	Protocol  string    `json:"protocol"` // sftp, scp or tool
	// Run is the agent run the client said the transfer was for, and Reason why (run.go).
	Run    string `json:"run,omitempty"`
	Reason string `json:"reason,omitempty"`
	// What a file written to the machine was and became, when Beacon can know: the SHA-256 of its
	// content before and after (hex), whether there was no file before (NewFile), and whether a unified
	// diff of the change is sealed beside the session's recording (Diff; DiffFile names it).
	// DiffOmitted says why no diff is kept for a file written: DiffSecret (its name says it holds
	// secrets, so only the hashes are kept), DiffBinary, DiffTooLarge or DiffUnknown.
	SHA256Before string `json:"sha256_before,omitempty"`
	SHA256After  string `json:"sha256_after,omitempty"`
	NewFile      bool   `json:"new_file,omitempty"`
	Diff         bool   `json:"diff,omitempty"`
	DiffOmitted  string `json:"diff_omitted,omitempty"`
	DiffFile     string `json:"-"`

	// SessionState is what is there of its session, as CommandRecord's; worked out when it is listed.
	SessionState string `json:"session_state,omitempty"`
}

// Why no diff is kept for a file written (TransferRecord.DiffOmitted).
const (
	DiffSecret   = "secret"    // the file's name says it holds secrets: contents not kept, only the hashes
	DiffBinary   = "binary"    // not text
	DiffTooLarge = "too_large" // over the bound a diff is kept for
	DiffUnknown  = "unknown"   // Beacon could not tell what was there before, or what was written
)

// Results of a transfer.
const (
	TransferOK     = "ok"
	TransferFailed = "failed"
	TransferDenied = "denied"
)

type transferContext struct {
	Session      string    `json:"session"`
	Agent        string    `json:"agent,omitempty"`
	Principal    string    `json:"principal,omitempty"`
	Account      string    `json:"account,omitempty"`
	To           string    `json:"to,omitempty"`
	Mode         string    `json:"mode,omitempty"`
	Owner        string    `json:"owner,omitempty"`
	NewSize      *int64    `json:"new_size,omitempty"`
	Modified     time.Time `json:"modified,omitzero"`
	Size         int64     `json:"size"`
	Error        string    `json:"error,omitempty"`
	Protocol     string    `json:"protocol"`
	Run          string    `json:"run,omitempty"`
	Reason       string    `json:"reason,omitempty"`
	SHA256Before string    `json:"sha256_before,omitempty"`
	SHA256After  string    `json:"sha256_after,omitempty"`
	NewFile      bool      `json:"new_file,omitempty"`
	DiffFile     string    `json:"diff_file,omitempty"`
	DiffOmitted  string    `json:"diff_omitted,omitempty"`
}

// RecordTransfer appends a file transfer.
func (s *Store) RecordTransfer(r TransferRecord) error {
	if r.Time.IsZero() {
		r.Time = s.now().UTC()
	}
	c, _ := json.Marshal(transferContext{Session: r.Session, Agent: r.Agent, Principal: r.Principal, Account: r.Account, To: r.To, Mode: r.Mode,
		Owner: r.Owner, NewSize: r.NewSize, Modified: r.Modified, Size: r.Size, Error: r.Error, Protocol: r.Protocol, Run: r.Run, Reason: r.Reason, SHA256Before: r.SHA256Before,
		SHA256After: r.SHA256After, NewFile: r.NewFile, DiffFile: r.DiffFile, DiffOmitted: r.DiffOmitted})
	_, err := s.moves.Append(events.Event{Time: r.Time, Actor: r.Actor, OnBehalf: r.Person, Via: r.Via, Action: r.Operation,
		Object: r.Machine, Detail: r.Path, Reason: r.Result, Context: string(c)})
	return err
}

// TransferRecords returns the file transfers matching f (Kind is the operation, Risk the result),
// newest first, and how many match in all.
func (s *Store) TransferRecords(f RecordFilter) ([]TransferRecord, int, error) {
	return s.TransferRecordsOn(f, nil)
}

// TransferRecordsOn is TransferRecords within scope only (nil: any record).
func (s *Store) TransferRecordsOn(f RecordFilter, scope *RecordScope) ([]TransferRecord, int, error) {
	if scope.none() {
		return []TransferRecord{}, 0, nil
	}
	ef := f.events()
	scope.narrow(&ef)
	got, total, err := s.moves.Query(ef)
	if err != nil {
		return nil, 0, err
	}
	out := make([]TransferRecord, 0, len(got))
	for _, e := range got {
		out = append(out, transferOf(e))
	}
	return out, total, nil
}

func transferOf(e events.Event) TransferRecord {
	var c transferContext
	_ = json.Unmarshal([]byte(e.Context), &c)
	return TransferRecord{Seq: e.Seq, Time: e.Time, Session: c.Session, Actor: e.Actor, Person: e.OnBehalf, Agent: c.Agent,
		Principal: c.Principal, Via: e.Via, Machine: e.Object, Account: c.Account, Operation: e.Action, Path: e.Detail, To: c.To, Mode: c.Mode,
		Owner: c.Owner, NewSize: c.NewSize, Modified: c.Modified, Size: c.Size, Result: e.Reason, Error: c.Error, Protocol: c.Protocol, Run: c.Run, Reason: c.Reason,
		SHA256Before: c.SHA256Before, SHA256After: c.SHA256After, NewFile: c.NewFile, Diff: c.DiffFile != "", DiffFile: c.DiffFile,
		DiffOmitted: c.DiffOmitted}
}

// TransferRecordsWhere returns the file transfers f selects (Object is the machine, Action the
// operation), in f's order, as far as f's limit.
func (s *Store) TransferRecordsWhere(f events.Filter) ([]TransferRecord, error) {
	got, _, err := s.moves.Query(f)
	if err != nil {
		return nil, err
	}
	out := make([]TransferRecord, 0, len(got))
	for _, e := range got {
		out = append(out, transferOf(e))
	}
	return out, nil
}

// TransferTallies counts the file transfers within scope (nil: any) from start to end, by slots of width,
// who made them and where, without reading them.
func (s *Store) TransferTallies(ctx context.Context, scope *RecordScope, start, end time.Time, width time.Duration) ([]events.Tally, error) {
	if scope.none() {
		return nil, nil
	}
	f := events.Filter{To: end}
	scope.narrow(&f)
	return s.moves.Tallies(ctx, f, start, width)
}

// TransferRecord returns the file transfer with sequence number seq.
func (s *Store) TransferRecord(seq uint64) (TransferRecord, bool) {
	if seq == 0 {
		return TransferRecord{}, false
	}
	got, _, err := s.TransferRecords(RecordFilter{Seq: seq, Limit: 1})
	if err != nil || len(got) == 0 {
		return TransferRecord{}, false
	}
	return got[0], true
}

// PruneSSHRecords removes the command records and file transfers older than keep.
func (s *Store) PruneSSHRecords(keep time.Duration) (int, error) {
	a, err := s.cmds.Prune(keep)
	b, err2 := s.moves.Prune(keep)
	return s.deleted(a+b, errors.Join(err, err2))
}

// ---- jobs

var bucketJobs = []byte("jobs")

// Job is a command run on several machines at once: a batch from the console, or an agent's command in
// the background. Each machine's run is a session of its own.
type Job struct {
	ID         string `json:"id"`
	Command    string `json:"command"`
	Cwd        string `json:"cwd,omitempty"`
	Timeout    int    `json:"timeout"` // seconds, per machine
	Actor      string `json:"actor"`
	Principal  string `json:"principal,omitempty"`
	Via        string `json:"via"`
	Background bool   `json:"background,omitempty"`
	Schedule   string `json:"schedule,omitempty"` // the saved job whose run it is (job_schedules.go)
	// Trigger is the alert it ran for, when it ran for one.
	Trigger *JobTrigger `json:"trigger,omitempty"`
	// File is a file sent to the machines (kind file) instead of a command.
	File *JobFile `json:"file,omitempty"`
	// Collector is the installation or the removal of the machines' collectors (kind collector) instead of
	// a command.
	Collector *JobCollector `json:"collector,omitempty"`
	State     string        `json:"state"` // running, done, stopped, interrupted
	Created   time.Time     `json:"created"`
	Ended     time.Time     `json:"ended,omitzero"`
	StoppedBy string        `json:"stopped_by,omitempty"`
	Results   []JobResult   `json:"results"`
}

// JobTrigger is the alert group a job ran for: the incident of it (Episode), the healing rule that started it
// (none: a person or an agent did, from the alert), and the delivery the alert keeps it under.
type JobTrigger struct {
	Alert    string `json:"alert"`
	Episode  string `json:"episode,omitempty"`
	Rule     string `json:"rule,omitempty"`      // the healing rule's ID
	RuleName string `json:"rule_name,omitempty"` // what it was called then, when that is not its ID
	Delivery string `json:"delivery"`
}

// JobCollector is what a job does to its machines' collectors: it installs (or upgrades) or removes them.
// Gateway is the address an installed collector was given; Forget a removal that did not touch the machines.
type JobCollector struct {
	Action  string `json:"action"`
	Gateway string `json:"gateway,omitempty"`
	Forget  bool   `json:"forget,omitempty"`
}

// JobFile is a file a job sends to its machines: its name, size and SHA-256, and the path it goes to.
type JobFile struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Path   string `json:"path"`
}

// JobResult is one machine's part of a job. State is pending, running, ok (exit 0), failed (another exit),
// timed_out, refused (not run: no access, a command rule, the machine unreachable), stopped or
// interrupted (Beacon restarted while it ran). Output is what it printed, stdout and stderr in the order
// they came, cut to MaxJobOutput.
type JobResult struct {
	Machine   string    `json:"machine"`
	Account   string    `json:"account,omitempty"`
	State     string    `json:"state"`
	Exit      *int      `json:"exit_code,omitempty"`
	Session   string    `json:"session,omitempty"`
	Started   time.Time `json:"started,omitzero"`
	Ended     time.Time `json:"ended,omitzero"`
	Ms        int64     `json:"duration_ms,omitempty"`
	Output    string    `json:"output,omitempty"`
	Truncated bool      `json:"truncated,omitempty"`
	Error     string    `json:"error,omitempty"`
	Code      string    `json:"code,omitempty"` // the stable error code, for refused
}

// MaxJobOutput is how much of each machine's output a job keeps; the session's transcript keeps more.
const MaxJobOutput = 64 << 10

// Job states.
const (
	JobRunning     = "running"
	JobDone        = "done"
	JobStopped     = "stopped"
	JobInterrupted = "interrupted"
)

// JobRan is a machine's state in a job when the command ran to its end on a Telnet device, which reports
// no exit status: neither ok nor failed.
const JobRan = "done"

// PutJob stores a job.
func (s *Store) PutJob(j Job) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return s.db.Update(func(tx kv.Tx) error { return tx.Put(bucketJobs, []byte(j.ID), b) })
}

// Job returns the job with id.
func (s *Store) Job(id string) (Job, bool) {
	var j Job
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		ok = decodeKey(tx, bucketJobs, []byte(id), &j)
		return nil
	})
	return j, ok
}

// jobsAtOnce is how many jobs JobsBack reads at a time.
const jobsAtOnce = 50

// JobsBack gives each the jobs created from from until to (zero: no bound), the newest first and without
// what their machines printed, until it returns false. No read is open while each runs, so it may read the
// store: a read inside another waits for a second connection, and once every connection is held by one
// that waits, for ever.
func (s *Store) JobsBack(from, to time.Time, each func(Job) bool) {
	const second = "20060102-150405" // ids begin with the second their job was created
	r := kv.Range{Reverse: true}
	if !to.IsZero() {
		r.Start = []byte(to.UTC().Format(second) + "~") // after every id of that second
	}
	for more := true; more; {
		more = false
		page, last := make([]Job, 0, jobsAtOnce), []byte(nil)
		_ = s.db.View(func(tx kv.Tx) error {
			tx.Range(bucketJobs, r, func(k, v []byte) bool {
				if !from.IsZero() && string(k[:min(len(k), len(second))]) < from.UTC().Format(second) {
					return false
				}
				var j struct {
					Job
					Results []struct {
						Machine string `json:"machine"`
						Account string `json:"account"`
						State   string `json:"state"`
						Session string `json:"session"`
					} `json:"results"`
				}
				if json.Unmarshal(v, &j) != nil || j.Created.Before(from) || !to.IsZero() && !j.Created.Before(to) {
					return true
				}
				for _, r := range j.Results {
					j.Job.Results = append(j.Job.Results, JobResult{Machine: r.Machine, Account: r.Account, State: r.State, Session: r.Session})
				}
				page = append(page, j.Job)
				if more = len(page) == jobsAtOnce; more {
					last = bytesClone(k)
				}
				return !more
			})
			return nil
		})
		for _, j := range page {
			if !each(j) {
				return
			}
		}
		r.Start = last // the next are those before it
	}
}

// InterruptJobs marks the jobs that were running when Beacon stopped as interrupted, and their machines'
// runs still pending or running too; not those alive says go on.
func (s *Store) InterruptJobs(alive func(id string) bool) (int, error) {
	n := 0
	err := s.db.Update(func(tx kv.Tx) error {
		var puts []Job
		tx.Range(bucketJobs, kv.Range{}, func(_, v []byte) bool {
			var j Job
			if json.Unmarshal(v, &j) == nil && j.State == JobRunning && (alive == nil || !alive(j.ID)) {
				puts = append(puts, j)
			}
			return true
		})
		now := s.now().UTC()
		for _, j := range puts {
			j.State, j.Ended = JobInterrupted, now
			for i := range j.Results {
				if slices.Contains([]string{"pending", "running"}, j.Results[i].State) {
					j.Results[i].State = JobInterrupted
				}
			}
			b, err := json.Marshal(j)
			if err != nil {
				return err
			}
			if err := tx.Put(bucketJobs, []byte(j.ID), b); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

// PruneJobs forgets the jobs created before t.
func (s *Store) PruneJobs(t time.Time) int {
	n := 0
	_ = s.db.Update(func(tx kv.Tx) error {
		var keys [][]byte
		tx.Range(bucketJobs, kv.Range{}, func(k, v []byte) bool {
			var j Job
			if json.Unmarshal(v, &j) == nil && j.Created.Before(t) && j.State != JobRunning {
				keys = append(keys, bytesClone(k))
			}
			return true
		})
		for _, k := range keys {
			if err := tx.Delete(bucketJobs, k); err != nil {
				return err
			}
		}
		n = len(keys)
		return nil
	})
	n, _ = s.deleted(n, nil)
	return n
}

// fillTokens gives the tokens of their own in a cache their machine access, which their own rules hold.
func fillTokens(tx kv.Tx, tokens map[string]Token) {
	for h, t := range tokens {
		if t.Agent == "" {
			t.MachineAccess = directAccess(tx, "token:"+t.Name)
			tokens[h] = t
		}
	}
}
