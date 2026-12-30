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

// The incident bundle: one zip with what there is of one alert, for a reader who was not there (an auditor, a
// post-mortem, another agent): the alert with its own record and its evidence; the sessions of the agent runs for
// it, with each one's recording, transcript and commands' outputs; their command records and file transfers, with
// the files' diffs; the audit entries on the alert and of those runs, with the chain's links to the nearest signed
// checkpoint; and a manifest with the SHA-256 of every file and how to check them. It holds what its reader may
// see, as the alert and the lists of sessions, commands, file transfers and the audit log show it, and its export
// is on the audit log before it is given.

// Bounds of a bundle.
const (
	MaxBundleBytes   = 256 << 20 // the files' content, before compression
	MaxBundleEntries = 20000     // the sessions, commands, file transfers and audit entries it lists, together
)

// BundleFormat names the bundle's layout, in its manifest. The first, up to v0.3.0-rc.75, was of a
// window in time: one file of its events in place of alert.json, sessions.json, commands.json and
// file-transfers.json, and in the manifest the query it was asked with. How audit/ is checked is the same in both.
const BundleFormat = "beacon-incident-bundle/2"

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
	Format    string           `json:"format"`
	Created   time.Time        `json:"created"`
	By        string           `json:"by"`
	Via       string           `json:"via"`
	Beacon    string           `json:"beacon"`
	Alert     string           `json:"alert"`  // the alert group's id
	Window    bridge.Window    `json:"window"` // the evidence's; what the lists hold began, or was recorded, from its start on
	Sessions  int              `json:"sessions"`
	Commands  int              `json:"commands"`
	Transfers int              `json:"file_transfers"`
	Audit     int              `json:"audit_entries"`
	Cut       bool             `json:"cut"`
	Why       []string         `json:"cut_reasons,omitempty"`
	Omitted   []BundleOmission `json:"omitted,omitempty"`
	Files     []BundleFile     `json:"files"`
	Verify    []string         `json:"verify"`
}

// bundleVerify says how to check a bundle.
var bundleVerify = []string{
	"Every file but this manifest is listed under files with its SHA-256: compute it (sha256sum or shasum -a 256) and compare.",
	"audit/entries.json holds the audit entries on the alert and of the agent runs for it as the audit log's hash chain keeps them. An entry's hash is the SHA-256, " +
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

// bundled is what a bundle lists beside the alert, the oldest first.
type bundled struct {
	sessions  []sshgate.SessionView
	commands  []store.CommandRecord
	transfers []store.TransferRecord
	audit     []uint64 // the entries' numbers
	cut       []string // the lists that hold more than there was room for
}

// upTo reads a list part by part, at most limit entries of it; more says that it has others. Each call of next
// gives the part after the one before, of at most n entries, and whether there is another.
func upTo[T any](limit int, next func(n int) ([]T, bool, error)) (all []T, more bool, err error) {
	all = []T{}
	for more = true; more && len(all) <= limit; {
		var part []T
		if part, more, err = next(min(limit+1-len(all), 1000)); err != nil {
			return nil, false, err
		}
		all = append(all, part...)
	}
	if len(all) > limit {
		return all[:limit], true, nil
	}
	return all, more, nil
}

// bundled reads, as p may see them, the sessions, the commands and the file transfers of the agent runs for the
// alert id since from, and the audit entries on it and of those runs.
func (s *Server) bundled(ctx context.Context, p store.Principal, id string, from time.Time) (out bundled, err error) {
	var more bool
	left := MaxBundleEntries
	read := func(what string, n int) {
		if left -= n; more {
			out.cut = append(out.cut, what)
		}
	}
	if s.SSH != nil {
		f := sshgate.SessionFilter{Alert: id, From: from}
		if out.sessions, more, err = upTo(left, func(n int) ([]sshgate.SessionView, bool, error) {
			f.Limit = n
			page, err := s.SSH.SessionPage(ctx, p, f)
			if err != nil || len(page.Sessions) == 0 {
				return nil, false, err
			}
			f.Before = page.Sessions[len(page.Sessions)-1].ID // the newest come first
			return page.Sessions, len(page.Sessions) == n, nil
		}); err != nil {
			return out, err
		}
		slices.Reverse(out.sessions)
		read("sessions", len(out.sessions))
		c := store.RecordFilter{Alert: id, From: from, Resume: true}
		if out.commands, more, err = upTo(left, func(n int) ([]store.CommandRecord, bool, error) {
			c.Limit = n
			page, err := s.SSH.Commands(p, c)
			if err != nil {
				return nil, false, err
			}
			c.ResumeAfter = *page.Resume
			return page.Commands, page.More, nil
		}); err != nil {
			return out, err
		}
		slices.SortStableFunc(out.commands, func(a, b store.CommandRecord) int { return a.Time.Compare(b.Time) })
		read("commands", len(out.commands))
		t := store.RecordFilter{Alert: id, From: from, Resume: true}
		if out.transfers, more, err = upTo(left, func(n int) ([]store.TransferRecord, bool, error) {
			t.Limit = n
			page, err := s.SSH.Transfers(p, t)
			if err != nil {
				return nil, false, err
			}
			t.ResumeAfter = *page.Resume
			return page.Transfers, page.More, nil
		}); err != nil {
			return out, err
		}
		slices.SortStableFunc(out.transfers, func(a, b store.TransferRecord) int { return a.Time.Compare(b.Time) })
		read("file transfers", len(out.transfers))
	}
	if out.audit, more, err = s.Bridge.AlertAudit(id, from, left); err != nil {
		return out, err
	}
	read("audit entries", len(out.audit))
	return out, nil
}

// exportAlert answers with the bundle of an alert; before is how long before it started the evidence's window
// opens, as when it is read.
func (s *Server) exportAlert(w http.ResponseWriter, r *http.Request, p store.Principal) {
	who := bridge.ActorOf(p, viaOf(r))
	var err error
	if who.Run, who.Reason, err = RunOf(r.Header); err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	d, err := s.Bridge.AlertExport(ctx, p, id, r.URL.Query().Get("before"))
	if err != nil {
		s.opError(w, err)
		return
	}
	from := d.Evidence.Window.From
	l, err := s.bundled(ctx, p, id, from)
	if err != nil {
		s.opError(w, err)
		return
	}
	var why []string
	if len(l.cut) > 0 {
		why = append(why, fmt.Sprintf("a bundle lists at most %d entries: there are more %s", MaxBundleEntries, strings.Join(l.cut, ", ")))
	}
	if err := s.Bridge.RecordExport(ctx, who, id, fmt.Sprintf("%d sessions; %d commands; %d file transfers; %d audit entries",
		len(l.sessions), len(l.commands), len(l.transfers), len(l.audit))); err != nil {
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", "the export could not be put on the audit log, so it was not made")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="beacon-alert-%s.zip"`, d.Alert.StartsAt.UTC().Format("20060102-150405")))
	b := &bundle{zw: zip.NewWriter(w), left: maxBundleBytes}
	b.json("alert.json", d)
	b.json("sessions.json", l.sessions)
	b.json("commands.json", l.commands)
	b.json("file-transfers.json", l.transfers)
	for _, v := range l.sessions {
		s.bundleSession(ctx, b, p, v.ID)
	}
	for _, t := range l.transfers {
		if !t.Diff {
			continue
		}
		name := "diffs/" + strconv.FormatUint(t.Seq, 10) + ".diff"
		switch d, err := s.SSH.TransferDiffFor(ctx, p, t.Seq); {
		case err != nil:
			b.miss(name, "the file transfer was deleted, or its detail is not open to whoever made the export")
		case d.Diff == "":
			b.miss(name, cmp.Or(d.Note, "the diff is empty"))
		default:
			b.add(name, []byte(d.Diff))
		}
	}
	if len(l.audit) > 0 {
		proof, err := s.Bridge.AuditProofFor(p, l.audit)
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
		why = append(why, "some of what the lists name was not there to read: omitted says what and why")
	}
	m, _ := json.MarshalIndent(Manifest{Format: BundleFormat, Created: time.Now().UTC(), By: who.Name, Via: who.Via, Beacon: beaconversion.Version, Alert: id,
		Window: d.Evidence.Window, Sessions: len(l.sessions), Commands: len(l.commands), Transfers: len(l.transfers), Audit: len(l.audit),
		Cut: len(why) > 0, Why: why, Omitted: b.omitted, Files: b.files, Verify: bundleVerify}, "", "  ")
	b.write("MANIFEST.json", append(m, '\n'))
	if b.err == nil {
		b.err = b.zw.Close()
	}
	if b.err != nil {
		s.Log.Warn("an alert's export was cut short", "err", b.err)
	}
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
