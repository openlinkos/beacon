package bridge

import (
	"context"
	"reflect"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/store"
)

// What an incident bundle (an alert's export) needs of the bridge: the alert, the audit entries that belong
// to it, the record of the export itself, and what lets its reader check those entries against the audit log's
// hash chain.

// AlertExport is AlertDetail for a bundle, which is handed on: with the whole of the alert's record and of who was
// told of it, and without the signed links to its page, which open it to whoever has them.
func (b *Bridge) AlertExport(ctx context.Context, p store.Principal, id, before string) (AlertDetail, error) {
	d, err := b.AlertDetail(ctx, p, id, before)
	if err != nil {
		return AlertDetail{}, err
	}
	g, ok := b.d.Store.Group(id)
	if !ok {
		return AlertDetail{}, ErrNotFound
	}
	d.Record, d.RecordTruncated = b.record(&g), false
	for d.NotificationsBefore != "" {
		more, err := b.NotificationRecords(id, d.Alert.Episode, d.NotificationsBefore, 200)
		if err != nil {
			return AlertDetail{}, err
		}
		d.Notifications, d.NotificationsBefore = append(d.Notifications, more.Notifications...), more.Before
	}
	d.Alert.Page, d.Evidence.Links.Page = "", ""
	return d, nil
}

// AlertAudit are the numbers of the audit entries on the alert group id, and of those of the agent runs for it,
// from from on, the first limit of them; more says there are others.
func (b *Bridge) AlertAudit(id string, from time.Time, limit int) (seqs []uint64, more bool, err error) {
	for _, f := range []store.AuditFilter{{Target: id}, {Alert: id}} {
		f.From, f.Resume, f.Limit = from, true, 1000
		for n := 0; n <= limit; {
			got, total, err := b.d.Store.AuditQuery(f)
			if err != nil {
				return nil, false, err
			}
			for _, e := range got {
				seqs = append(seqs, e.Seq)
			}
			if n += len(got); len(got) == 0 || total <= len(got) {
				break
			}
			f.After = got[len(got)-1].Seq
		}
	}
	slices.Sort(seqs)
	if seqs = slices.Compact(seqs); len(seqs) > limit {
		return seqs[:limit], true, nil
	}
	return seqs, false, nil
}

// RecordExport writes the audit entry of an export of the alert group id, before anything of it is given (a record
// first, then the data): what it holds, in detail. An export whose entry cannot be written is not made.
func (b *Bridge) RecordExport(ctx context.Context, who Actor, id, detail string) error {
	if err := b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Action: "alert_export", Target: id, Detail: clean(detail, 500, false),
		Run: who.Run, Reason: who.Reason}); err != nil {
		return unrecorded("alert_export", id)
	}
	b.echo(ctx, b.t("%s exported \"%s\" via %s", who.Name, chatSafe(b.AlertTitle(b.rt().Lang, id)), b.viaName(who.Via)))
	return nil
}

// ChainEntry is an audit log's record as its chain holds it, for a reader to hash again: every field the
// hash covers, with the time in nanoseconds since 1970. Redacted says some of it is not shown to this
// reader (as the audit log's route would not show it), so its hash can only be followed, not computed.
type ChainEntry struct {
	events.Event
	TimeUnixNano int64 `json:"time_unix_nano"`
	Redacted     bool  `json:"redacted,omitempty"`
}

// ChainLink is one record of the chain by its hashes alone: its sequence, the hash of the record before
// it, and its own.
type ChainLink struct {
	Seq      uint64 `json:"seq"`
	PrevHash string `json:"prev_hash"`
	Hash     string `json:"hash"`
}

// AuditProof is what lets a reader check audit entries: the entries, the chain's links from the first
// of them to the nearest signed checkpoint (or from the checkpoint to the last of them), and that
// checkpoint. Cut says the links stop short (there were more than an export keeps).
type AuditProof struct {
	Entries    []ChainEntry       `json:"entries"`
	Links      []ChainLink        `json:"links"`
	Checkpoint *events.Checkpoint `json:"checkpoint,omitempty"`
	Cut        bool               `json:"cut,omitempty"`
}

// maxChainLinks bounds the links an export keeps.
const maxChainLinks = 100000

// AuditProofFor builds the proof of the audit entries seqs, as p may see them.
func (b *Bridge) AuditProofFor(p store.Principal, seqs []uint64) (AuditProof, error) {
	out := AuditProof{Entries: []ChainEntry{}, Links: []ChainLink{}}
	if len(seqs) == 0 {
		return out, nil
	}
	seqs = slices.Clone(seqs)
	slices.Sort(seqs)
	seqs = slices.Compact(seqs)
	first, last := seqs[0], seqs[len(seqs)-1]
	cps, err := b.d.Store.AuditCheckpoints()
	if err != nil {
		return out, err
	}
	// The nearest checkpoint: the first at or after the last entry; else the latest one.
	var cp *events.Checkpoint
	for i := range cps {
		if cps[i].Seq >= last {
			cp = &cps[i]
			break
		}
	}
	if cp == nil && len(cps) > 0 {
		cp = &cps[len(cps)-1]
	}
	from, to := first, last
	if cp != nil {
		c := *cp
		out.Checkpoint = &c
		if c.Seq >= last {
			to = c.Seq
		} else {
			from = min(from, c.Seq+1)
		}
	}
	if to-from+1 > maxChainLinks {
		to, out.Cut = from+maxChainLinks-1, true
	}
	want := map[uint64]bool{}
	for _, s := range seqs {
		want[s] = true
	}
	// Read in the chain's order, by sequence (a record's time can be older than the one before it),
	// newest first in pages, then turned around.
	var records []events.Event
	for high := to; high >= from; {
		batch, _, err := b.d.Store.AuditEvents(events.Filter{MinSeq: from, MaxSeq: high, Limit: 1000})
		if err != nil {
			return out, err
		}
		records = append(records, batch...)
		if len(batch) == 0 || batch[len(batch)-1].Seq <= from {
			break
		}
		high = batch[len(batch)-1].Seq - 1
	}
	slices.Reverse(records)
	var wanted []events.Event
	for _, e := range records {
		out.Links = append(out.Links, ChainLink{Seq: e.Seq, PrevHash: e.PrevHash, Hash: e.Hash})
		if want[e.Seq] {
			wanted = append(wanted, e)
		}
	}
	out.Entries = b.chainEntries(p, wanted)
	return out, nil
}

// chainEntries are records as p may see them: whole, or with what the audit log's route would not show
// taken out, and marked so.
func (b *Bridge) chainEntries(p store.Principal, records []events.Event) []ChainEntry {
	shown := make([]store.AuditEntry, 0, len(records))
	for _, e := range records {
		shown = append(shown, store.AuditEntryOf(e))
	}
	b.FilterSessionAudit(p, shown)
	var all []ChainEntry
	for i, e := range records {
		whole, may := store.AuditEntryOf(e), shown[i]
		out := ChainEntry{Event: e, TimeUnixNano: e.Time.UnixNano()}
		if may.Detail != whole.Detail || may.Reason != whole.Reason || !reflect.DeepEqual(may.Kube, whole.Kube) {
			out.Detail, out.Context, out.Redacted = may.Detail, "", true
		}
		if e.IP != "" || e.Client != "" { // where a call came from: the audit log's route does not show it
			out.IP, out.Client, out.Redacted = "", "", true
		}
		all = append(all, out)
	}
	return all
}
