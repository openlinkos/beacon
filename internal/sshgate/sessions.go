package sshgate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
)

// Transcript is a session as an agent reads it back: the record, plus what a command was sent and printed
// (cleaned of terminal codes) or, for an interactive shell, each command with its output and exit status.
// A shell's commands are told apart by the shell-integration marks in its output, which any program the
// shell runs can print too, so CommandsAdvisory says they are a guide; the recording, with what was typed
// and the raw output, is the record. Page is the session's replay URL.
type Transcript struct {
	store.SessionRecord
	Stdin                 string    `json:"stdin,omitempty"`
	Stdout                string    `json:"stdout,omitempty"`
	Stderr                string    `json:"stderr,omitempty"`
	Commands              []Command `json:"commands,omitempty"`
	CommandsAdvisory      bool      `json:"commands_advisory,omitempty"`
	Truncated             bool      `json:"truncated,omitempty"` // the recording or structured text exceeded its capture limit
	Page                  string    `json:"page,omitempty"`
	RecordingAvailable    *bool     `json:"recording_available,omitempty"`
	RecordingPublication  string    `json:"recording_publication,omitempty"`
	TranscriptPublication string    `json:"transcript_publication,omitempty"`
	// CommandOutput and FileDiff are what get_session reads of one command's output or one file
	// transfer's diff in the session, when asked for, in place of its commands and streams.
	CommandOutput *CommandOutput `json:"command_output,omitempty"`
	FileDiff      *FileDiff      `json:"file_diff,omitempty"`

	raw           string // what a command printed, before cleaning: the file tools need the bytes as they are
	textTruncated bool
	used          []store.UsedSecret // the vault's secrets it was given
	note          string             // what to tell whoever ran it besides
}

// SessionView is a session as the API and MCP list it: its record, the link to its page, and whether it
// is open now.
type SessionView struct {
	store.SessionRecord
	Page string `json:"page,omitempty"`
	Live bool   `json:"live"`
	// RecordingAvailable is whether there is a recording to play, for who may play it (SessionPage).
	RecordingAvailable *bool `json:"recording_available,omitempty"`
}

// page is the signed link to a session's page; "" without a public URL.
func (g *Gate) page(id string) string { return g.d.Pages.Session(id) }

var idRe = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{6}(-[0-9]+)?$`)

// sealedTranscript is a transcript as its file keeps it. InputsShown says that its commands' inputs are
// what the terminal showed. Those of older transcripts are the keys that were typed, and so is the stdin of
// a command that had a terminal: passwords typed at a prompt are among them. The files stay as they were
// sealed, and nobody is handed that part of them (withoutKeys does the same for a recording).
type sealedTranscript struct {
	Transcript
	InputsShown bool `json:"inputs_shown,omitempty"`
}

// readTranscript reads a transcript's file for whoever may read it, and says whether that is another than
// the file holds: one without its keys.
func readTranscript(data []byte, r store.SessionRecord) (t Transcript, changed bool, err error) {
	var saved sealedTranscript
	if err := json.Unmarshal(data, &saved); err != nil {
		return Transcript{}, false, err
	}
	if t = saved.Transcript; saved.InputsShown {
		return t, false, nil
	}
	if terminal(r) && t.Stdin != "" {
		t.Stdin, changed = "", true
	}
	for i := range t.Commands {
		if text := newLines(t.Commands[i].Command); text != t.Commands[i].Command { // as a mark carried it
			t.Commands[i].Command, changed = text, true
		}
		if len(t.Commands[i].Inputs) > 0 {
			t.Commands[i].Inputs, changed = nil, true
		}
	}
	return t, changed, nil
}

// file seals the structured transcript independently of the recording.
func (g *Gate) file(t Transcript) error {
	b, err := json.MarshalIndent(sealedTranscript{Transcript: t, InputsShown: true}, "", "  ")
	if err != nil {
		return err
	}
	return writeEvidence(g.d.Files, t.Recording+".json", b)
}

// SessionFilter narrows a list of sessions. Agent matches who ran them: "person / agent", the agent or
// the person alone, or a token's name. Person is a person, with their agents.
type SessionFilter struct {
	Machine string
	Agent   string
	Person  string
	Limit   int
	Offset  int
	// Count has every match counted, not only looked for until the page is full.
	Count bool
	// State is live (open now) or ended; Kind exec, shell, sftp, forward, file…, and Exclude the kinds to
	// leave out (exec: every session of one command, see oneCommand); Risk high; From and To bound when it
	// started; Before is a session ID to list from (the next page).
	State, Kind, Risk string
	Exclude           []string
	From, To          time.Time
	Before            string
	// Run is an agent run, exactly; Alert an alert group's id: the sessions of every run for it (store.OfRun).
	Run, Alert string
	// Resume reads the sessions recorded after the one with the number ResumeAfter (store.SessionsRecorded), in
	// the order they were recorded, when they started. Offset, Count and Before do not go with it.
	Resume      bool
	ResumeAfter uint64
}

// ofPerson reports whether actor is person, or an agent of theirs.
func ofPerson(actor, person string) bool {
	return actor == person || strings.HasPrefix(actor, person+" / ")
}

// Sessions lists sessions for a trusted caller, newest first.
func (g *Gate) Sessions(f SessionFilter) ([]SessionView, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	views, _ := g.sessionViews(f, nil)
	return views, nil
}

// SessionsFor lists sessions visible to p. The machine scope is applied before the result limit.
func (g *Gate) SessionsFor(p store.Principal, f SessionFilter) ([]SessionView, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	access := g.d.Store.SessionAccess(p)
	views, _ := g.sessionViews(f, &access)
	return views, nil
}

// SessionPage is a page of the sessions, and how many match when the filter asks for it. Resume and More
// answer a filter that resumes, as CommandList's do.
type SessionPage struct {
	Sessions []SessionView `json:"sessions"`
	Total    *int          `json:"total,omitempty"`
	Resume   *uint64       `json:"resume,omitempty"`
	More     bool          `json:"more,omitempty"`
}

// SessionPage lists sessions as SessionsFor does. For who may read sessions in detail, each also says how
// many commands its command records count (Commands), which an open one's record does not yet, and whether
// there is a recording to play.
func (g *Gate) SessionPage(ctx context.Context, p store.Principal, f SessionFilter) (SessionPage, error) {
	if g == nil {
		return SessionPage{}, ErrDisabled
	}
	access := g.d.Store.SessionAccess(p)
	var out SessionPage
	if f.Resume {
		var err error
		if out, err = g.sessionsAfter(f, &access); err != nil {
			return SessionPage{}, err
		}
	} else {
		views, total := g.sessionViews(f, &access)
		if out.Sessions = views; f.Count {
			out.Total = &total
		}
	}
	views := out.Sessions
	scope, ok := g.d.Store.RecordScope(p)
	if !ok || !access.Details() {
		return out, nil
	}
	rs := make([]store.SessionRecord, len(views))
	for i, v := range views {
		rs[i] = v.SessionRecord
	}
	counts, err := g.d.Store.CommandsOf(ctx, rs, scope)
	if err != nil {
		return SessionPage{}, err
	}
	for i := range views {
		v := &views[i]
		v.Commands = max(v.Commands, counts[v.ID]) // the record's own, of a session whose commands are no longer kept
		v.RecordingAvailable = new(!v.Live && replays(v.SessionRecord))
	}
	return out, nil
}

// SessionsStartedFor gives each the sessions p may see that started from from until to, one command's
// left out, as the console's list of sessions has them (Exclude exec): for counting them, without a list.
func (g *Gate) SessionsStartedFor(p store.Principal, from, to time.Time, each func(store.SessionRecord)) error {
	if g == nil {
		return ErrDisabled
	}
	access := g.d.Store.SessionAccess(p)
	g.d.Store.SessionsStarted(from, to, 1, func(r store.SessionRecord) bool {
		if !oneCommand(r) && access.Visible(r) {
			each(r)
		}
		return false
	})
	return nil
}

// LiveFor lists the sessions open now that p may see, one command's left out, newest first, at most
// limit: what SessionsFor lists as live, without looking through the ended ones.
func (g *Gate) LiveFor(p store.Principal, limit int) ([]SessionView, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	access := g.d.Store.SessionAccess(p)
	g.live.mu.Lock()
	ids := slices.Sorted(maps.Keys(g.live.by))
	g.live.mu.Unlock()
	out := []SessionView{}
	for _, id := range slices.Backward(ids) { // an ID begins with the second it started
		if len(out) >= limit {
			break
		}
		r, ok := g.d.Store.Session(id)
		if !ok || oneCommand(r) || !access.Visible(r) {
			continue
		}
		if !access.Details() {
			r.Command, r.Recording, r.Address = "", "", ""
		}
		out = append(out, SessionView{SessionRecord: r, Live: true})
	}
	return out, nil
}

// oneCommand tells the sessions that were one command, a line of the command records: a command on a machine,
// a statement run on a database, a command in a pod without a terminal.
func oneCommand(r store.SessionRecord) bool {
	switch r.Kind {
	case "exec":
		return true
	case KindDatabase:
		return r.Command != ""
	case KindKubeExec:
		return r.Command != "" && r.PTY != nil && !*r.PTY
	}
	return false
}

// MaxSessionsListed is the most sessions one list holds: an export's 10,000, and one more to tell that
// there were more.
const MaxSessionsListed = 10001

// limit is how many sessions a page has at most.
func (f SessionFilter) limit() int {
	if f.Limit <= 0 {
		return 50
	}
	return min(f.Limit, MaxSessionsListed)
}

// selects reports whether f selects r, a session access may see (nil: any).
func (g *Gate) selects(f SessionFilter, access *store.SessionAccess, r store.SessionRecord) bool {
	live := g.Live(r.ID)
	return (f.Machine == "" || r.Machine == f.Machine) && (f.Agent == "" || store.RanBy(r.Agent, f.Agent)) &&
		(f.Person == "" || ofPerson(r.Agent, f.Person)) && store.OfRun(r.Run, f.Run, f.Alert) &&
		(f.Kind == "" || r.Kind == f.Kind) && !slices.Contains(f.Exclude, r.Kind) && (!oneCommand(r) || !slices.Contains(f.Exclude, "exec")) && (f.Risk == "" || r.Risk == f.Risk) &&
		(f.State == "" || f.State == "live" && live || f.State == "ended" && !live) &&
		(f.From.IsZero() || !r.Started.Before(f.From)) && (f.To.IsZero() || r.Started.Before(f.To)) &&
		(f.Before == "" || r.ID < f.Before) &&
		(access == nil || access.Visible(r))
}

// sessionsAfter lists the sessions recorded after f.ResumeAfter, in that order.
func (g *Gate) sessionsAfter(f SessionFilter, access *store.SessionAccess) (SessionPage, error) {
	head, err := g.d.Store.SessionHead() // first: what is recorded meanwhile is for the next time
	if err != nil {
		return SessionPage{}, err
	}
	if f.ResumeAfter > head {
		return SessionPage{}, errBeyond
	}
	limit := f.limit()
	rs, order, looked := g.d.Store.SessionsRecorded(f.ResumeAfter, head, limit+1, func(r store.SessionRecord) bool { return g.selects(f, access, r) })
	out := SessionPage{Resume: &looked}
	if len(rs) > limit { // one more, to tell that there are more
		rs, looked, out.More = rs[:limit], order[limit-1], true
	}
	out.Sessions = g.viewsOf(rs, access)
	return out, nil
}

func (g *Gate) sessionViews(f SessionFilter, access *store.SessionAccess) (views []SessionView, total int) {
	f.Limit = f.limit()
	var rs []store.SessionRecord
	enough := f.Offset + f.Limit
	if f.Count { // to the end, for the total
		enough = math.MaxInt
	}
	g.d.Store.Sessions(enough, func(r store.SessionRecord) bool {
		if !g.selects(f, access, r) {
			return false
		}
		if total++; total > f.Offset && len(rs) < f.Limit {
			rs = append(rs, r)
		}
		return !f.Count
	})
	return g.viewsOf(rs, access), total
}

// viewsOf are the sessions as access lists them (nil: a trusted caller).
func (g *Gate) viewsOf(rs []store.SessionRecord, access *store.SessionAccess) []SessionView {
	out := make([]SessionView, 0, len(rs))
	for _, r := range rs {
		view := SessionView{SessionRecord: r, Live: g.Live(r.ID)}
		switch {
		case access == nil:
			view.Page = g.page(r.ID)
		case access.Details():
			view.Page = g.sessionSignIn(r.ID)
		default:
			view.Command, view.Recording, view.Address = "", "", ""
		}
		out = append(out, view)
	}
	return out
}

// Session returns a session's transcript for a trusted caller; an open session has only its record.
func (g *Gate) Session(id string) (Transcript, error) {
	if g == nil {
		return Transcript{}, ErrDisabled
	}
	r, err := g.sessionRecord(id)
	if err != nil {
		return Transcript{}, err
	}
	return g.transcript(context.Background(), r, g.page(id)), nil
}

// SessionFor returns a transcript only when p may see this session's details.
func (g *Gate) SessionFor(p store.Principal, id string) (Transcript, error) {
	r, err := g.sessionRecordFor(p, id)
	if err != nil {
		return Transcript{}, err
	}
	return g.transcript(context.Background(), r, g.sessionSignIn(id)), nil
}

// SessionDetail verifies access to the replay for a caller who has already authorised the session.
func (g *Gate) SessionDetail(ctx context.Context, id string) (Transcript, error) {
	if g == nil {
		return Transcript{}, ErrDisabled
	}
	r, err := g.sessionRecord(id)
	if err != nil {
		return Transcript{}, err
	}
	return g.sessionDetail(ctx, r, g.page(id)), nil
}

// SessionDetailFor verifies the replay only after checking the caller's machine and session scope.
func (g *Gate) SessionDetailFor(ctx context.Context, p store.Principal, id string) (Transcript, error) {
	r, err := g.sessionRecordFor(p, id)
	if err != nil {
		return Transcript{}, err
	}
	return g.sessionDetail(ctx, r, g.sessionSignIn(id)), nil
}

func (g *Gate) sessionDetail(ctx context.Context, r store.SessionRecord, page string) Transcript {
	// Shared storage can be slow or unavailable while a recording is still on the primary.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	t := g.transcript(ctx, r, page)
	if r.Ended.IsZero() { // live: who joined it so far, which its record gets as it ends
		t.Participants = g.joinedSoFar(r.ID)
	}
	f, err := g.openRecording(ctx, r)
	t.RecordingAvailable = new(err == nil)
	if f != nil {
		_ = f.Close()
	}
	if r.Recording != "" {
		if files, ok := g.d.Files.(interface{ Publication(string) string }); ok {
			t.RecordingPublication = files.Publication(r.Recording + ".cast")
			t.TranscriptPublication = files.Publication(r.Recording + ".json")
		}
	}
	return t
}

func (g *Gate) transcript(ctx context.Context, r store.SessionRecord, page string) Transcript {
	t := Transcript{SessionRecord: r, Page: page}
	if r.Ended.IsZero() || r.TranscriptState == store.EvidenceMetadataOnly || r.TranscriptState == store.EvidenceUnavailable {
		return t
	}
	if r.Recording == "" {
		t.TranscriptState = store.EvidenceUnavailable
		return t
	}
	name := r.Recording + ".json"
	var data []byte
	var err error
	if files, ok := g.d.Files.(interface {
		ReadFileContext(context.Context, string) ([]byte, error)
	}); ok {
		data, err = files.ReadFileContext(ctx, name)
	} else {
		data, err = g.d.Files.ReadFile(name)
	}
	var saved Transcript
	if err == nil {
		saved, _, err = readTranscript(data, r)
	}
	if err != nil || !transcriptMatches(r, saved) {
		t.TranscriptState = store.EvidenceUnavailable
		return t
	}
	t.Stdin, t.Stdout, t.Stderr, t.Commands, t.Truncated = saved.Stdin, saved.Stdout, saved.Stderr, saved.Commands, saved.Truncated
	t.CommandsAdvisory = len(t.Commands) > 0
	return t
}

func transcriptMatches(r store.SessionRecord, saved Transcript) bool {
	if saved.ID != "" || r.TranscriptState != "" {
		return saved.ID == r.ID
	}
	// Accept the older sidecars that carried output without a session ID.
	return saved.Stdout != "" || saved.Stderr != "" || saved.Commands != nil
}

func (g *Gate) sessionSignIn(id string) string {
	if g.d.Pages == nil || !idRe.MatchString(id) {
		return ""
	}
	base := g.d.Pages.BaseURL()
	if base == "" {
		return ""
	}
	return base + link.SignInPath(link.SessionPath(id))
}

func (g *Gate) sessionRecord(id string) (store.SessionRecord, error) {
	if idRe.MatchString(id) {
		if r, ok := g.d.Store.Session(id); ok {
			return r, nil
		}
	}
	return store.SessionRecord{}, fmt.Errorf("%w %q", ErrNoSession, id)
}

func (g *Gate) sessionRecordFor(p store.Principal, id string) (store.SessionRecord, error) {
	if g == nil {
		return store.SessionRecord{}, ErrDisabled
	}
	access := g.d.Store.SessionAccess(p)
	if !access.Details() {
		return store.SessionRecord{}, fmt.Errorf("%w %q", ErrNoSession, id)
	}
	r, err := g.sessionRecord(id)
	if err != nil {
		return store.SessionRecord{}, err
	}
	if !access.Visible(r) {
		return store.SessionRecord{}, fmt.Errorf("%w %q", ErrNoSession, id)
	}
	return r, nil
}

// Recording opens a session's recording (asciicast v3) for a trusted caller.
func (g *Gate) Recording(id string) (io.ReadCloser, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	r, err := g.sessionRecord(id)
	if err != nil {
		return nil, err
	}
	return g.openRecording(context.Background(), r)
}

// RecordingFor opens a recording only when p may see this session's details.
func (g *Gate) RecordingFor(p store.Principal, id string) (io.ReadCloser, error) {
	r, err := g.sessionRecordFor(p, id)
	if err != nil {
		return nil, err
	}
	return g.openRecording(context.Background(), r)
}

// ErrRecordingUnavailable identifies a visible session that cannot currently be replayed.
var ErrRecordingUnavailable = errors.New("the session recording is unavailable")

func (g *Gate) openRecording(ctx context.Context, r store.SessionRecord) (io.ReadCloser, error) {
	f, err := g.openRecordingFile(ctx, r)
	if err != nil {
		return nil, err
	}
	if !terminal(r) {
		return replayable(f), nil
	}
	return f, nil
}

// openRecordingFile opens a finished session's recording for whoever may read it: as it was sealed, but
// for the keys that older recordings hold (withoutKeys). Every reader of a recording comes through here.
func (g *Gate) openRecordingFile(ctx context.Context, r store.SessionRecord) (io.ReadCloser, error) {
	if r.Recording == "" || r.Ended.IsZero() {
		return nil, ErrRecordingUnavailable
	}
	switch r.RecordingState {
	case "", store.EvidenceComplete, store.EvidenceTruncated:
	default:
		return nil, ErrRecordingUnavailable
	}
	name := r.Recording + ".cast"
	var f io.ReadCloser
	var err error
	if files, ok := g.d.Files.(interface {
		OpenContext(context.Context, string) (io.ReadCloser, error)
	}); ok {
		f, err = files.OpenContext(ctx, name)
	} else {
		f, err = g.d.Files.Open(name)
	}
	if err != nil {
		return nil, ErrRecordingUnavailable
	}
	return withoutKeys(f), nil
}

// terminal reports whether a session had a terminal. Sessions recorded before Beacon kept it had one
// when they were an interactive shell: the tools (commands, files) never ask for one, and an agent's
// own ssh runs a command without one unless it says -t.
func terminal(r store.SessionRecord) bool {
	if r.PTY != nil {
		return *r.PTY
	}
	return r.Kind == "shell"
}

// Tidy keeps the channel tidy until ctx ends: it forgets sessions older than Keep, with their files,
// sends the chat what agents did, and checks every machine's SSH on a schedule (watchConnectivity).
func (g *Gate) Tidy(ctx context.Context) {
	if g == nil {
		return
	}
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	flush := time.NewTicker(10 * time.Second)
	defer flush.Stop()
	recheck := time.NewTicker(time.Minute)
	defer recheck.Stop()
	schedules := time.NewTicker(15 * time.Second) // scheduled jobs: within a quarter of a minute of their time
	defer schedules.Stop()
	g.prune()
	go g.watchConnectivity(ctx)
	for {
		select {
		case <-ctx.Done():
			g.echo.flush(context.Background(), true)
			return
		case <-flush.C:
			g.echo.flush(ctx, false)
		case <-recheck.C: // credentials that expired meanwhile, and access rules' windows that ended
			g.TidyMachineAccess()
			g.Recheck()
			g.expireShares(g.now()) // as their timers do, should the clock have jumped
		case <-schedules.C:
			g.RunSchedules(ctx)
		case <-prune.C:
			g.prune()
		}
	}
}

func (g *Gate) prune() {
	keep := g.keepDuration()
	if keep <= 0 {
		return
	}
	old := g.d.Store.SessionsStartedBefore(g.now().Add(-keep))
	n := 0
	for _, r := range old {
		if r.Recording != "" {
			if err := g.d.Files.Remove(r.Recording + ".cast"); err != nil {
				g.d.Log.Warn("recording object was not deleted; the session stays until the next tidy", "session", r.ID, "err", err)
				continue
			}
			if err := g.d.Files.Remove(r.Recording + ".json"); err != nil {
				g.d.Log.Warn("transcript object was not deleted; the session stays until the next tidy", "session", r.ID, "err", err)
				continue
			}
			kept := false
			for i := 1; i <= r.Diffs; i++ {
				if err := g.d.Files.Remove(r.DiffName(i)); err != nil {
					g.d.Log.Warn("file diff was not deleted; the session stays until the next tidy", "session", r.ID, "err", err)
					kept = true
					break
				}
			}
			if kept {
				continue
			}
		}
		if err := g.d.Store.DeleteSession(r.ID); err != nil {
			g.d.Log.Warn("session row was not deleted", "session", r.ID, "err", err)
			continue
		}
		n++
	}
	if n > 0 {
		g.d.Log.Info("old SSH sessions forgotten", "sessions", n)
	}
	if gone, err := g.d.Store.PruneSSHRecords(keep); err != nil {
		g.d.Log.Warn("old command records and file transfers were not pruned", "err", err)
	} else if gone > 0 {
		g.d.Log.Info("old command records and file transfers forgotten", "records", gone)
	}
	if jobs := g.d.Store.PruneJobs(g.now().Add(-keep)); jobs > 0 {
		g.d.Log.Info("old jobs forgotten", "jobs", jobs)
	}
	if done, err := g.d.Store.Forget(context.Background()); err != nil {
		g.d.Log.Warn("the database's log was not emptied of what was deleted; the next tidy tries again", "err", err)
	} else if !done {
		g.d.Log.Info("the database's log is in use, and still holds what was deleted until the next tidy")
	}
}

// RunPending publishes sealed evidence when the files store supports it. Every instance runs the
// worker, including a standby which may have local evidence from an earlier term as primary.
func (g *Gate) RunPending(ctx context.Context) {
	if g == nil {
		return
	}
	if worker, ok := g.d.Files.(interface {
		RunPending(context.Context, time.Duration)
	}); ok {
		worker.RunPending(ctx, g.keepDuration())
	}
}
