package secevents

import (
	"cmp"
	"encoding/json"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
)

// Filter narrows List: empty strings and zero times leave that part open. Kind is login, process, port or
// file; Alert a detection's name; Text a part of what the event says (the user and the address of a login,
// a process's executable and command line, a port, a path). Limit is 1 to 1000 (50 by default).
type Filter struct {
	Machine, Kind, Alert, Text string
	From, To                   time.Time
	Limit, Offset              int
}

// AlertOf is the alert an event joined: the detection, its severity and, while that alert fires, its id.
type AlertOf struct {
	Name     string `json:"name"`
	Severity string `json:"severity,omitempty"`
	ID       string `json:"id,omitempty"`
}

// View is one event of the list: when it happened by the machine's clock and when Beacon received it, the
// machine, the alert it joined, and the event's own fields, named as the collector sends them.
type View struct {
	Seq      uint64    `json:"seq"`
	Time     time.Time `json:"time"`
	Received time.Time `json:"received,omitzero"`
	Machine  string    `json:"machine"`
	Kind     string    `json:"kind"`
	ID       string    `json:"id,omitempty"` // the collector's, by which an event is kept once
	Alert    *AlertOf  `json:"alert,omitempty"`

	Result  string `json:"result,omitempty"`
	User    string `json:"user,omitempty"`
	Source  string `json:"source,omitempty"`
	Method  string `json:"method,omitempty"`
	Service string `json:"service,omitempty"`

	PID        int    `json:"pid,omitempty"`
	PPID       int    `json:"ppid,omitempty"`
	Exe        string `json:"exe,omitempty"`
	Comm       string `json:"comm,omitempty"`
	Cmdline    string `json:"cmdline,omitempty"`
	Parent     string `json:"parent,omitempty"`
	DeletedExe bool   `json:"deleted_exe,omitempty"`

	Change   string `json:"change,omitempty"`
	Initial  bool   `json:"initial,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Address  string `json:"address,omitempty"`
	Port     int    `json:"port,omitempty"`
	Process  string `json:"process,omitempty"`

	Path   string `json:"path,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Owner  string `json:"owner,omitempty"`
}

// DroppedOf says how many events of a machine were not kept, and why (Dropped).
type DroppedOf struct {
	Machine string `json:"machine"`
	Why     string `json:"why"`
	Dropped
}

// DuplicatesOf says how many events of a machine came again with the id of one before, and were kept once.
type DuplicatesOf struct {
	Machine string `json:"machine"`
	Dropped
}

// Page is a page of the list, newest first, how many events match in all, and what was left out of the
// machines it is about: over their budgets or no events (Dropped), and sent twice (Duplicates).
type Page struct {
	Events     []View         `json:"events"`
	Total      int            `json:"total"`
	Dropped    []DroppedOf    `json:"dropped"`
	Duplicates []DuplicatesOf `json:"duplicates"`
}

// UntrustedFields are the fields of a Page that hold what machines said.
var UntrustedFields = []string{"events[].id", "events[].user", "events[].source", "events[].method", "events[].service", "events[].exe", "events[].comm",
	"events[].cmdline", "events[].parent", "events[].address", "events[].process", "events[].path", "events[].mode", "events[].owner"}

// List is a page of the security events of the machines in scope (store.RecordScope: nil for every machine).
func (s *Service) List(scope *store.RecordScope, f Filter) (Page, error) {
	if f.Limit == 0 {
		f.Limit = 50
	}
	rows, total, err := s.d.Store.SecurityEvents(store.SecurityEventFilter{Machine: f.Machine, Kind: f.Kind, Alert: f.Alert, Text: f.Text,
		From: f.From, To: f.To, Limit: f.Limit, Offset: f.Offset}, scope)
	if err != nil {
		return Page{}, err
	}
	out := Page{Events: make([]View, 0, len(rows)), Total: total}
	out.Dropped, out.Duplicates = s.dropped(scope, f.Machine)
	var firing map[string]store.Alert
	ids := map[string]string{}
	for _, r := range rows {
		var k kept
		_ = json.Unmarshal([]byte(r.Data), &k)
		e := k.Event
		v := View{Seq: r.Seq, Time: r.Time, Received: k.Received, Machine: r.Machine, Kind: r.Kind, ID: e.ID, Initial: e.Initial,
			Result: e.Result, User: e.User, Source: e.Source, Method: e.Method, Service: e.Service,
			PID: e.PID, PPID: e.PPID, Exe: e.Exe, Comm: e.Comm, Cmdline: e.Cmdline, Parent: e.Parent, DeletedExe: e.DeletedExe,
			Change: e.Change, Protocol: e.Protocol, Address: e.Address, Port: e.Port, Process: e.Process,
			Path: e.Path, SHA256: e.SHA256, Mode: e.Mode, Owner: e.Owner}
		if r.Alert != "" {
			if firing == nil {
				firing = s.firing(ids)
			}
			v.Alert = &AlertOf{Name: r.Alert, Severity: k.Severity}
			key := r.Alert + "\x00" + r.Machine + "\x00" + k.Severity
			if a, ok := firing[key]; ok && !k.Received.Before(a.StartsAt.Add(-time.Minute)) {
				v.Alert.ID = ids[key]
			}
		}
		out.Events = append(out.Events, v)
	}
	return out, nil
}

// firing are the detections' alerts that fire now, by detection, machine and severity, with the ids of
// their groups in ids.
func (s *Service) firing(ids map[string]string) map[string]store.Alert {
	out := map[string]store.Alert{}
	for _, g := range s.d.Store.Groups() {
		if !g.Firing() {
			continue
		}
		for _, a := range g.Alerts {
			name := a.Labels["alertname"]
			if a.Status != "firing" || a.Labels[router.SenderLabel] != "" || !slices.Contains(Alerts, name) {
				continue
			}
			key := name + "\x00" + a.Labels["machine"] + "\x00" + a.Labels["severity"]
			out[key], ids[key] = a, g.ID
		}
	}
	return out
}

// dropped is what was left out of the machines in scope, or of one of them, and what they sent twice.
func (s *Service) dropped(scope *store.RecordScope, machine string) ([]DroppedOf, []DuplicatesOf) {
	out, twice := []DroppedOf{}, []DuplicatesOf{}
	s.mu.Lock()
	hosts := s.st.Hosts
	if !s.loaded { // an instance that does not lead reads what the leading one kept
		var st state
		if raw, err := s.d.Store.SecurityEventsState(); err == nil && len(raw) > 0 && json.Unmarshal(raw, &st) == nil {
			hosts = st.Hosts
		}
	}
	for name, h := range hosts {
		if machine != "" && name != machine {
			continue
		}
		if h == nil {
			continue
		}
		for why, d := range h.Dropped {
			if scope.Holds(name, d.Last) {
				out = append(out, DroppedOf{Machine: name, Why: why, Dropped: *d})
			}
		}
		if d := h.Duplicates; d != nil && scope.Holds(name, d.Last) {
			twice = append(twice, DuplicatesOf{Machine: name, Dropped: *d})
		}
	}
	s.mu.Unlock()
	slices.SortFunc(out, func(a, b DroppedOf) int { return cmp.Or(cmp.Compare(a.Machine, b.Machine), cmp.Compare(a.Why, b.Why)) })
	slices.SortFunc(twice, func(a, b DuplicatesOf) int { return cmp.Compare(a.Machine, b.Machine) })
	return out, twice
}
