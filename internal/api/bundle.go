package api

import (
	"archive/zip"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	beaconversion "github.com/openlinkos/beacon/internal/version"
)

// The incident bundle: one zip with what the timeline of a window holds, for a reader who was not there
// (an auditor, a post-mortem, another agent): the timeline itself, each session's recording and
// transcript and its commands' outputs, the files' diffs, the audit entries with the chain's links to
// the nearest signed checkpoint, and a manifest with the SHA-256 of every file and how to check them.
// It holds what its reader may see, as the timeline does, and its export is on the audit log before it
// is given.

// Bounds of a bundle.
const (
	MaxBundleBytes  = 256 << 20 // the files' content, before compression
	MaxBundleEvents = 20000     // the timeline's events
)

// BundleFormat names the bundle's layout, in its manifest.
const BundleFormat = "beacon-incident-bundle/1"

// maxBundleBytes is the bound a bundle is held to: MaxBundleBytes, which tests lower.
var maxBundleBytes = MaxBundleBytes

// BundleFile is one file of a bundle, in its manifest.
type BundleFile struct {
	Name   string `json:"name"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
}

// BundleOmission is a file a bundle left out, or files of a directory, and why.
type BundleOmission struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

// Manifest is a bundle's MANIFEST.json.
type Manifest struct {
	Format   string           `json:"format"`
	Created  time.Time        `json:"created"`
	By       string           `json:"by"`
	Via      string           `json:"via"`
	Beacon   string           `json:"beacon"`
	Query    TimelineInput    `json:"query"`
	Window   bridge.Window    `json:"window"`
	Events   int              `json:"events"`
	Sessions int              `json:"sessions"`
	Cut      bool             `json:"cut"`
	Why      []string         `json:"cut_reasons,omitempty"`
	Omitted  []BundleOmission `json:"omitted,omitempty"`
	Files    []BundleFile     `json:"files"`
	Verify   []string         `json:"verify"`
}

// bundleVerify says how to check a bundle.
var bundleVerify = []string{
	"Every file but this manifest is listed under files with its SHA-256: compute it (sha256sum or shasum -a 256) and compare.",
	"audit/entries.json holds the audit entries of the timeline as the audit log's hash chain keeps them. An entry's hash is the SHA-256, " +
		"hex-encoded, of: the bytes \"beacon/event/v1\" and a zero byte; seq as 8 bytes, big-endian; time_unix_nano as 8 bytes, big-endian; " +
		"then actor, on_behalf, via, action, object, detail, reason, context, ip, client and prev_hash, each as its length in 4 bytes, " +
		"big-endian, followed by its UTF-8 bytes. Compute it and compare it with hash. An entry marked redacted has fields you may not " +
		"see taken out: its hash can be followed in the chain, not computed.",
	"audit/chain.json lists every record of the chain, by seq, prev_hash and hash, from the first entry to the checkpoint, or from the " +
		"checkpoint to the last entry: each record's prev_hash is the hash of the one before it.",
	"audit/checkpoint.json is the nearest signed checkpoint: its head is the hash of the record at its seq. Its signature is an HMAC " +
		"with a key only Beacon holds: on the host, beacon audit verify walks the whole chain and checks every checkpoint's signature.",
	"Recordings (sessions/ID/recording.cast) are asciicast v3, as Beacon sealed them; transcripts (transcript.json) as Beacon sealed " +
		"them; commands/SEQ.txt and SEQ.stderr.txt are each command's output, cleaned of terminal codes; diffs/SEQ.diff are unified diffs.",
}

// bundle writes a bundle's files, counting them against its bound.
type bundle struct {
	zw      *zip.Writer
	left    int
	files   []BundleFile
	omitted []BundleOmission
	cut     bool // it reached its bound
	missed  bool // something was not there to add
	err     error
}

// miss names what a bundle would hold and was not there to add.
func (b *bundle) miss(name, why string) {
	b.omitted = append(b.omitted, BundleOmission{Name: name, Why: why})
	b.missed = true
}

// add writes a file, or leaves it out when the bundle has no room for it.
func (b *bundle) add(name string, data []byte) {
	if b.err != nil {
		return
	}
	if len(data) > b.left {
		b.omitted = append(b.omitted, BundleOmission{Name: name, Why: fmt.Sprintf("the bundle reached its bound of %d bytes", maxBundleBytes)})
		b.cut = true
		return
	}
	b.left -= len(data)
	b.write(name, data)
}

// write writes a file, counted or not.
func (b *bundle) write(name string, data []byte) {
	if b.err != nil {
		return
	}
	f, err := b.zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now().UTC()})
	if err == nil {
		_, err = f.Write(data)
	}
	if err != nil {
		b.err = err
		return
	}
	sum := sha256.Sum256(data)
	b.files = append(b.files, BundleFile{Name: name, Size: len(data), SHA256: hex.EncodeToString(sum[:])})
}

func (b *bundle) json(name string, v any) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		b.err = err
		return
	}
	b.add(name, append(data, '\n'))
}

// exportTimeline answers with the bundle of the timeline its body chooses (the timeline's filters, as
// JSON; none for the last hour).
func (s *Server) exportTimeline(w http.ResponseWriter, r *http.Request, p store.Principal) {
	in, ok := readTimelineBody(w, r)
	if !ok {
		return
	}
	if in.After != "" { // an export is of a window, proven by its files
		writeError(w, http.StatusBadRequest, "bad_input", "an export is of a window: give from and to, not after")
		return
	}
	in.Cursor, in.Limit = "", bridge.MaxTimelineLimit
	q, err := in.Query()
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	who := bridge.ActorOf(p, viaOf(r))
	if who.Run, who.Reason, err = RunOf(r.Header); err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	ctx := r.Context()
	var first bridge.TimelinePage
	var evs []bridge.Event
	var why []string
	for {
		page, err := s.Bridge.TimelineRecords(ctx, p, q)
		if err != nil {
			s.timelineError(w, err)
			return
		}
		if q.Cursor == "" {
			first = page
		}
		evs = append(evs, page.Events...)
		if page.Next == "" {
			break
		}
		if len(evs) >= MaxBundleEvents {
			why = append(why, fmt.Sprintf("the timeline holds more than %d events: the bundle has the first of them", MaxBundleEvents))
			break
		}
		q.Cursor = page.Next
	}
	if err := s.Bridge.RecordExport(ctx, who, exportDetail(in, first.Window, len(evs))); err != nil {
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", "the export could not be put on the audit log, so it was not made")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="beacon-timeline-%s.zip"`, first.Window.From.UTC().Format("20060102-150405")))
	b := &bundle{zw: zip.NewWriter(w), left: maxBundleBytes}
	b.json("timeline.json", struct {
		Window    bridge.Window      `json:"window"`
		Alert     *bridge.AlertBrief `json:"alert,omitempty"`
		Kinds     []string           `json:"kinds"`
		Untrusted bridge.Untrusted   `json:"untrusted"`
		Events    []bridge.Event     `json:"events"`
	}{first.Window, first.Alert, first.Kinds, first.Untrusted, evs})
	sessions := sessionsOf(evs)
	if s.SSH != nil {
		for _, id := range sessions {
			s.bundleSession(ctx, b, p, id)
		}
		for _, e := range evs {
			if e.Kind == bridge.KindFile && e.Diff && e.Transfer != 0 {
				name := "diffs/" + strconv.FormatUint(e.Transfer, 10) + ".diff"
				switch d, err := s.SSH.TransferDiffFor(ctx, p, e.Transfer); {
				case err != nil:
					b.miss(name, "the file transfer was deleted, or its detail is not open to whoever made the export")
				case d.Diff == "":
					b.miss(name, cmp.Or(d.Note, "the diff is empty"))
				default:
					b.add(name, []byte(d.Diff))
				}
			}
		}
	}
	var seqs []uint64
	for _, e := range evs {
		if e.Audit != 0 {
			seqs = append(seqs, e.Audit)
		}
	}
	if len(seqs) > 0 {
		proof, err := s.Bridge.AuditProofFor(p, seqs)
		if err != nil {
			why = append(why, "the audit log's chain could not be read: audit/ is incomplete")
		}
		b.json("audit/entries.json", proof.Entries)
		first, last := uint64(0), uint64(0)
		if len(proof.Links) > 0 {
			first, last = proof.Links[0].Seq, proof.Links[len(proof.Links)-1].Seq
		}
		b.json("audit/chain.json", struct {
			From  uint64             `json:"from_seq"`
			To    uint64             `json:"to_seq"`
			Cut   bool               `json:"cut,omitempty"`
			Links []bridge.ChainLink `json:"links"`
		}{first, last, proof.Cut, proof.Links})
		if proof.Checkpoint != nil {
			b.json("audit/checkpoint.json", proof.Checkpoint)
		}
		if proof.Cut {
			why = append(why, "the chain between the entries and the checkpoint is longer than a bundle keeps: audit/chain.json stops short")
		}
	}
	if b.cut {
		why = append(why, fmt.Sprintf("the bundle reached its bound of %d bytes: the files under omitted are left out", maxBundleBytes))
	}
	if b.missed {
		why = append(why, "some of what the timeline names was not there to read: omitted says what and why")
	}
	b.write("MANIFEST.json", manifest(b, who, in, first.Window, len(evs), len(sessions), why))
	if b.err == nil {
		b.err = b.zw.Close()
	}
	if b.err != nil {
		s.Log.Warn("timeline export cut short", "err", b.err)
	}
}

func manifest(b *bundle, who bridge.Actor, in TimelineInput, w bridge.Window, events, sessions int, why []string) []byte {
	in.Cursor, in.Limit = "", 0
	m := Manifest{Format: BundleFormat, Created: time.Now().UTC(), By: who.Name, Via: who.Via, Beacon: beaconversion.Version, Query: in, Window: w,
		Events: events, Sessions: sessions, Cut: len(why) > 0, Why: why, Omitted: b.omitted, Files: b.files, Verify: bundleVerify}
	data, _ := json.MarshalIndent(m, "", "  ")
	return append(data, '\n')
}

// exportDetail says what an export covered, for its audit entry.
func exportDetail(in TimelineInput, w bridge.Window, events int) string {
	parts := []string{w.From.UTC().Format(time.RFC3339) + " to " + w.To.UTC().Format(time.RFC3339), strconv.Itoa(events) + " events"}
	for name, v := range map[string]string{"alert": in.Alert, "run": in.Run, "actor": in.Actor, "cluster": in.Cluster, "database": in.Database} {
		if v != "" {
			parts = append(parts, name+" "+v)
		}
	}
	if len(in.Machines) > 0 {
		parts = append(parts, "machines "+strings.Join(in.Machines, ","))
	}
	if len(in.Kinds) > 0 {
		parts = append(parts, "kinds "+strings.Join(in.Kinds, ","))
	}
	return strings.Join(parts, "; ")
}

// bundleSession adds a session's recording, its transcript and its commands' outputs, when p may see
// its detail. What is not there to add is named.
func (s *Server) bundleSession(ctx context.Context, b *bundle, p store.Principal, id string) {
	dir := "sessions/" + id + "/"
	ev, err := s.SSH.SessionEvidenceFor(ctx, p, id)
	if err != nil {
		b.miss(dir, "the session was deleted, or its detail is not open to whoever made the export")
		return
	}
	r := ev.Record
	unread := func(state store.EvidenceState) string {
		if r.Ended.IsZero() {
			return "the session is still open"
		}
		return "it cannot be read (" + cmp.Or(string(state), "unknown") + ")"
	}
	switch {
	case ev.Recording != nil:
		data, err := io.ReadAll(io.LimitReader(ev.Recording, int64(b.left)+1))
		_ = ev.Recording.Close()
		if err != nil {
			b.miss(dir+"recording.cast", unread(r.RecordingState))
			break
		}
		b.add(dir+"recording.cast", data)
	case r.Recording != "" && r.RecordingState != store.EvidenceMetadataOnly:
		b.miss(dir+"recording.cast", unread(r.RecordingState))
	}
	switch {
	case ev.Transcript != nil:
		b.add(dir+"transcript.json", ev.Transcript)
	case r.Recording != "" && r.TranscriptState != store.EvidenceMetadataOnly:
		b.miss(dir+"transcript.json", unread(r.TranscriptState))
	}
	missing := map[string]int{} // how many outputs are not there, by why
	err = s.SSH.SessionOutputs(ctx, r, func(c store.CommandRecord, out, stderr sshgate.CommandOutput) {
		if c.Kind == store.KindSQL && r.Kind != sshgate.KindDatabase { // a forward to a machine's port keeps no output
			return
		}
		if out.Source == sshgate.SourceNone {
			missing[out.Note]++
			return
		}
		name := dir + "commands/" + strconv.FormatUint(c.Seq, 10)
		if out.Output != "" {
			b.add(name+".txt", []byte(out.Output))
		}
		if stderr.Output != "" {
			b.add(name+".stderr.txt", []byte(stderr.Output))
		}
	})
	for _, why := range slices.Sorted(maps.Keys(missing)) {
		commands := "commands"
		if missing[why] == 1 {
			commands = "command"
		}
		b.miss(dir+"commands/", fmt.Sprintf("the output of %d %s: %s", missing[why], commands, why))
	}
	if err != nil {
		b.miss(dir+"commands/", "the session's command records could not be read to the end")
	}
}
