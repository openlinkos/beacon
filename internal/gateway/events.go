package gateway

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// Security events from the machines' collectors (targets.EventsPath): JSON lines, one targets.Event
// each, gzipped or plain. The machine is the token's, whatever the events say: a host token's host, a
// probe token's location, which must be active as for its samples. Deps.Events keeps them; while it
// cannot, the collector is answered 503 and sends them again from its queue.
//
// A post holds at most targets.MaxEvents events and targets.MaxEventsBytes once decompressed. A line
// that is not JSON refuses the whole post, so that a collector does not send it again. A line that is
// JSON and no event this gateway knows (a kind a newer collector sends, a field of another type) is
// passed on as an event of its kind alone, which whoever keeps events drops and counts as invalid: the
// other events of the post are kept, as the probe protocol asks of an older gateway. A command line
// longer than targets.MaxCmdline is cut, and an event's time is kept within what a queue can explain:
// not in the future, not older than eventMaxAge.

const eventMaxAge = 7 * 24 * time.Hour

func (g *gateway) events(w http.ResponseWriter, r *http.Request, t store.Token) {
	if g.refuseStandby(w) {
		return
	}
	labels, why := g.labels(t)
	if why != "" {
		fail(w, http.StatusForbidden, "location.inactive", why)
		return
	}
	host := t.Subject
	for _, l := range labels {
		if l[0] == "host" {
			host = l[1]
		}
	}
	if host == "" {
		fail(w, http.StatusForbidden, "events.unnamed", "this token names no machine; enrol the machine with beacon enroll host NAME and send with its token")
		return
	}
	var body io.Reader = http.MaxBytesReader(w, r.Body, targets.MaxEventsBytes)
	switch enc := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))); enc {
	case "", "identity":
	case "gzip":
		zr, err := gzip.NewReader(body)
		if err != nil {
			fail(w, http.StatusBadRequest, "bad_input", "the body is not gzip")
			return
		}
		defer func() { _ = zr.Close() }()
		body = zr
	default:
		fail(w, http.StatusUnsupportedMediaType, "events.encoding", "send events plain or with Content-Encoding gzip, not "+strconv.Quote(enc[:min(len(enc), 40)]))
		return
	}
	events, err := readEvents(io.LimitReader(body, targets.MaxEventsBytes+1), g.Now())
	if err != nil {
		var ee *eventsError
		if errors.As(err, &ee) {
			fail(w, http.StatusBadRequest, ee.code, ee.msg)
		} else {
			fail(w, http.StatusBadRequest, "bad_input", "the body could not be read: "+err.Error())
		}
		return
	}
	if len(events) > 0 {
		if err := g.Events(host, events); err != nil {
			if g.Log != nil {
				g.Log.Warn("security events not kept", "host", host, "events", len(events), "err", err)
			}
			fail(w, http.StatusServiceUnavailable, "events.not_kept", "the events could not be kept; send them again")
			return
		}
	}
	g.wrote(t)
	w.WriteHeader(http.StatusNoContent)
}

type eventsError struct{ code, msg string }

func (e *eventsError) Error() string { return e.msg }

// readEvents reads the lines of a post, each an event, and bounds what each may hold.
func readEvents(r io.Reader, now time.Time) ([]targets.Event, error) {
	var out []targets.Event
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 16<<10), 64<<10)
	read := 0
	for sc.Scan() {
		line := sc.Bytes()
		if read += len(line) + 1; read > targets.MaxEventsBytes {
			return nil, &eventsError{"events.too_large", "a post of events holds at most " + strconv.Itoa(targets.MaxEventsBytes>>20) + " MiB once decompressed; send less at once"}
		}
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		if len(out) == targets.MaxEvents {
			return nil, &eventsError{"events.too_many", "a post holds at most " + strconv.Itoa(targets.MaxEvents) + " events; send less at once"}
		}
		var e targets.Event
		if err := json.Unmarshal(line, &e); err != nil {
			var object map[string]json.RawMessage
			if json.Unmarshal(line, &object) != nil {
				return nil, &eventsError{"bad_input", "line " + strconv.Itoa(len(out)+1) + " is not an event as JSON"}
			}
			// an object that is no event as this gateway knows them: only its kind goes on, to be counted
			e = targets.Event{}
			_ = json.Unmarshal(object["kind"], &e.Kind)
			if targets.ValidEventKind(e.Kind) {
				e.Kind = ""
			}
		}
		if !targets.ValidEventKind(e.Kind) {
			out = append(out, targets.Event{Kind: cutText(e.Kind, maxEventKind), At: now.UTC()})
			continue
		}
		if e.At.IsZero() || e.At.After(now) {
			e.At = now
		} else if e.At.Before(now.Add(-eventMaxAge)) {
			continue // older than any queue keeps: not an event of now
		}
		e.At = e.At.UTC()
		e.Cmdline = cutText(e.Cmdline, targets.MaxCmdline)
		for _, s := range []*string{&e.ID, &e.CertCA, &e.Result, &e.User, &e.Source, &e.Method, &e.Service, &e.Exe, &e.Comm, &e.Parent,
			&e.Change, &e.Protocol, &e.Address, &e.Process, &e.Path, &e.SHA256, &e.Mode, &e.Owner} {
			*s = cutText(*s, maxEventField)
		}
		out = append(out, e)
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, &eventsError{"bad_input", "a line of events holds at most 64 KiB"}
		}
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, &eventsError{"events.too_large", "a post of events holds at most " + strconv.Itoa(targets.MaxEventsBytes>>20) + " MiB; send less at once"}
		}
		return nil, err
	}
	return out, nil
}

// maxEventKind is the most bytes of a kind this gateway does not know that goes on.
const maxEventKind = 64

// maxEventField is the most bytes of an event's field other than the command line: a path's length.
const maxEventField = 4096

// cutText is s as valid UTF-8 of at most n bytes, cut on a character's boundary.
func cutText(s string, n int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}
