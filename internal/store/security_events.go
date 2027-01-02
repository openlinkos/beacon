package store

import (
	"encoding/json"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// The security events of machines: logins, processes that started, listening ports that opened or closed and
// watched files that changed, as each machine's collector reports them (package secevents, which cleans and
// masks them first). An event table of its own (security_events), hash-chained and pruned as the others are.
// Every text in a row is what a machine said.

// SecurityEvent is one row. Text is the line a search looks in; Data is the event itself as package secevents
// keeps it (JSON), and Alert the detection that told people of it, if one did.
type SecurityEvent struct {
	Seq     uint64
	Time    time.Time // when it happened, by the machine's clock
	Machine string
	Kind    string
	User    string
	Source  string
	Text    string
	Alert   string
	Data    string
}

// SecurityEventFilter narrows SecurityEvents: empty strings and zero times leave that part open. Limit is 1 to
// 1000 (100 by default); Offset pages through, newest first.
type SecurityEventFilter struct {
	Machine, Kind, Alert, Text string
	From, To                   time.Time
	Limit, Offset              int
}

// RecordSecurityEvents adds rows to the security events, all of them or none.
func (s *Store) RecordSecurityEvents(rows []SecurityEvent) error {
	if len(rows) == 0 {
		return nil
	}
	es := make([]events.Event, 0, len(rows))
	for _, r := range rows {
		if r.Time.IsZero() {
			r.Time = s.now().UTC()
		}
		es = append(es, events.Event{Time: r.Time, Actor: r.User, Via: "collector", Action: r.Kind, Object: r.Machine, Detail: r.Text,
			Reason: r.Alert, Context: r.Data, IP: r.Source})
	}
	return s.securityEvents.AppendAll(es)
}

// SecurityEvents returns the events of scope that f selects, newest first, and how many match in all. A nil
// scope is every machine's (RecordScope).
func (s *Store) SecurityEvents(f SecurityEventFilter, scope *RecordScope) ([]SecurityEvent, int, error) {
	if scope.none() {
		return []SecurityEvent{}, 0, nil
	}
	ef := events.Filter{Object: f.Machine, Action: f.Kind, Reason: f.Alert, DetailContains: f.Text, From: f.From, To: f.To,
		Limit: f.Limit, Offset: f.Offset, ByTime: true}
	scope.narrow(&ef)
	got, total, err := s.securityEvents.Query(ef)
	if err != nil {
		return nil, 0, err
	}
	out := make([]SecurityEvent, 0, len(got))
	for _, e := range got {
		out = append(out, SecurityEvent{Seq: e.Seq, Time: e.Time, Machine: e.Object, Kind: e.Action, User: e.Actor, Source: e.IP,
			Text: e.Detail, Alert: e.Reason, Data: e.Context})
	}
	return out, total, nil
}

// SecurityEventKept reports whether the list has an event of a machine with this kind, time and id (the id as
// package secevents keeps it in Data). With within, the time is any of the last within before at: for an
// event that had no time of its own and took the one it was received at.
func (s *Store) SecurityEventKept(machine, kind, id string, at time.Time, within time.Duration) (bool, error) {
	mark, err := json.Marshal(id)
	if err != nil || id == "" {
		return false, err
	}
	got, _, err := s.securityEvents.Query(events.Filter{Object: machine, Action: kind, From: at.Add(-within), To: at,
		ContextHolds: []string{`"id":` + string(mark)}, Limit: 1, Uncounted: true})
	return len(got) > 0, err
}

// PruneSecurityEvents removes the events older than retention, keeping the chain verifiable.
func (s *Store) PruneSecurityEvents(retention time.Duration) (int, error) {
	return s.deleted(s.securityEvents.Prune(retention))
}

// VerifySecurityEvents walks the security events' chain, as VerifyAudit does the audit log's.
func (s *Store) VerifySecurityEvents() (events.Result, error) { return s.securityEvents.Verify() }

// keySecurityEvents is what package secevents keeps between restarts: what it knows of each machine, and
// the alerts it raised.
var keySecurityEvents = []byte("security_events")

// SecurityEventsState reads the state of package secevents, nil when there is none yet.
func (s *Store) SecurityEventsState() ([]byte, error) {
	var out []byte
	err := s.db.View(func(tx kv.Tx) error {
		out = append(out, tx.Get(bucketMeta, keySecurityEvents)...)
		return nil
	})
	return out, err
}

// PutSecurityEventsState stores the state of package secevents.
func (s *Store) PutSecurityEventsState(b []byte) error {
	return s.db.Update(func(tx kv.Tx) error { return tx.Put(bucketMeta, keySecurityEvents, b) })
}
