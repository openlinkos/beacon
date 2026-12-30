package bridge

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/notify"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/version"
)

// Waking agents. A hook from the configuration's agents list is called when a new alert group it
// matches is first notified, and, if it asks for that, when the group resolves: a webhook gets a signed
// JSON payload, a GitHub workflow is dispatched. Either way the agent learns the group's id and where to
// fetch the evidence; Beacon calls no model and decides nothing for it. The calls run beside alert
// delivery and never hold it up. Each is retried with backoff, and its outcome is kept on the group, in
// the audit log, on the card and in the alert chat.

// wakeBackoff is the wait before each retry: a call is tried at most five times, within about five
// minutes. Tests shorten it.
var wakeBackoff = []time.Duration{5 * time.Second, 20 * time.Second, time.Minute, 3 * time.Minute}

const (
	wakeTimeout = 10 * time.Second // for one attempt
	wakeResume  = 10 * time.Minute // a call that a restart interrupted is taken up again when younger
	wakeAtOnce  = 8                // calls in flight
)

// hooks are the calls in flight.
type hooks struct {
	once sync.Once
	sem  chan struct{}
	hc   *http.Client
	wg   sync.WaitGroup // what the tests wait for
}

func (h *hooks) init() {
	h.once.Do(func() {
		h.sem = make(chan struct{}, wakeAtOnce)
		// A hook that redirects has its answer taken as it is: the payload and its signature go to the
		// address configured and nowhere else.
		h.hc = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	})
}

// HookPayload is what a webhook receives. Delivery stays the same when a call is retried, and At is when
// the event happened, so a receiver can refuse a delivery it has seen or one that is too old. A resolved
// payload has the FiringCall that woke the agent for this episode.
type HookPayload struct {
	Delivery   string      `json:"delivery"`
	Event      string      `json:"event"` // firing or resolved
	At         time.Time   `json:"at"`
	Hook       string      `json:"hook"`
	Alert      AlertBrief  `json:"alert"`
	Links      AlertLinks  `json:"links"`
	FiringCall *FiringCall `json:"firing_call,omitempty"`
	Hint       string      `json:"hint,omitempty"` // for an agent; none on a job's standard input
	Untrusted  Untrusted   `json:"untrusted"`
}

// FiringCall is, in a resolved payload, the hook's call that woke the agent when the group fired: its
// delivery, when it was made and how it went. Recent says it was made less than recentFiring before the
// group resolved, so the run it started may still be going, writing its notes.
type FiringCall struct {
	Delivery string    `json:"delivery"`
	At       time.Time `json:"at"`
	Status   string    `json:"status"` // pending, ok or failed
	Recent   bool      `json:"recent"`
}

// recentFiring is how long after a firing call the run it started may still be going.
const recentFiring = 10 * time.Minute

const (
	hintFiring = "This alert group fired. Get its evidence and its record in one call: the MCP tool get_alert with " +
		"alert.id, or GET links.alert with a token that has status:read. add_note leaves what you find or do on the alert, " +
		"for people to see; probe_now checks again from every location after a fix. Beacon does not decide what to do: you do."
	hintResolved = "This alert group has resolved. get_alert shows what happened, in its record; add_note leaves a closing note for people to see."
	// hintResolvedSoon is the hint when the firing call is recent: the agent's earlier run may still be at work.
	hintResolvedSoon = "This alert group has resolved soon after the call that told you of it (firing_call), so the run that call started " +
		"may still be finishing its notes. Read get_alert first, its record with the notes included, and leave a closing note with add_note only " +
		"if what it says is not there yet."
)

// dispatch is the body of a GitHub workflow_dispatch. A reporting workflow also declares the delivery input.
type dispatch struct {
	Ref    string            `json:"ref"`
	Inputs map[string]string `json:"inputs"`
}

func newDelivery() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// takes reports whether hook h is called for g on event. A resolved group calls back only the hooks
// that were woken for it and asked to hear of the end.
func (b *Bridge) takes(h config.Agent, g *store.Group, event string) bool {
	if event == "resolved" {
		return h.Resolved && slices.ContainsFunc(g.Agents, func(c store.AgentCall) bool {
			return c.Hook == h.Key() && c.Event == "firing" && c.Status != store.CallRefused
		})
	}
	if !slices.Contains(h.Severities, g.Severity) {
		return false
	}
	if h.Service == "" {
		return true
	}
	re := h.ServiceRe
	if re == nil {
		var err error
		if re, err = regexp.Compile("^(?:" + h.Service + ")$"); err != nil {
			return false
		}
	}
	return slices.ContainsFunc(b.groupServices(g), re.MatchString)
}

// wake calls the hooks that take g for event (firing or resolved), recording each call on g as pending.
// It is called with b.mu held, before g is saved; the calls run on their own. A resolved call waits the
// hook's resolved_after (Due), so that a closing note the agent's earlier run writes right after its fix
// is in the record when the agent is told. Not are the calls it did not make, for the record: an alert that
// somebody raised or sent calls only the rules that take those (config.Agent.External).
func (b *Bridge) wake(g *store.Group, event string) (not []store.AgentCall) {
	for _, h := range b.d.Config.Agents {
		if h.Kind == config.RuleJob || !h.On() || !b.takes(h, g, event) { // a job's: heal
			continue
		}
		c := store.AgentCall{Hook: h.Key(), HookName: ruleName(h), Kind: h.Kind, Event: event, Delivery: newDelivery(), Status: "pending", At: b.now(), Reporter: h.Reporter}
		if event == "firing" && !h.External && !fromRuleEngine(g) {
			if !slices.ContainsFunc(g.Agents, func(x store.AgentCall) bool { return x.Hook == c.Hook && x.Reason == reasonExternal }) {
				c.Reporter = ""
				c = b.unrun(c, store.CallRefused, reasonExternal, reasonText(reasonExternal))
				g.Agents, not = append(g.Agents, c), append(not, c)
			}
			continue
		}
		if d := h.ResolvedWait(); event == "resolved" && d > 0 {
			c.Due = c.At.Add(d)
		}
		g.Agents = append(g.Agents, c)
		var body []byte // a call that waits is made from the group as it is when it goes out
		if c.Due.IsZero() {
			body = b.hookBody(g, h, c)
		}
		b.startCall(h, g.ID, c, body)
	}
	return not
}

func (b *Bridge) hookBody(g *store.Group, h config.Agent, c store.AgentCall) []byte {
	var v any
	if h.Kind == "github" {
		inputs := map[string]string{"alert": g.ID, "event": c.Event}
		if c.Reporter != "" {
			inputs["delivery"] = c.Delivery
		}
		v = dispatch{Ref: h.Ref, Inputs: inputs}
	} else {
		p := HookPayload{Delivery: c.Delivery, Event: c.Event, At: c.At, Hook: h.Key(), Alert: b.brief("", g), Links: b.links(g),
			Hint: hintFiring + b.heartbeatHint(g), Untrusted: untrusted("alert.title", "alert.description", "alert.annotations", "alert.service", "alert.services", "alert.labels",
				"links.runbook", "links.dashboard")}
		if c.Event == "resolved" {
			p.Hint, p.FiringCall = hintResolved, firingCall(g, h.Key(), c.At)
			if p.FiringCall != nil && p.FiringCall.Recent {
				p.Hint = hintResolvedSoon
			}
		}
		v = p
	}
	body, _ := json.Marshal(v)
	return body
}

// firingCall is the latest call of hook on g for the group firing, as a resolved payload tells of it;
// resolvedAt is when the group resolved.
func firingCall(g *store.Group, hook string, resolvedAt time.Time) *FiringCall {
	for i := len(g.Agents) - 1; i >= 0; i-- {
		if c := g.Agents[i]; c.Hook == hook && c.Event == "firing" {
			return &FiringCall{Delivery: c.Delivery, At: c.At, Status: c.Status, Recent: resolvedAt.Sub(c.At) < recentFiring}
		}
	}
	return nil
}

// startCall makes call c on its own: at once with body, or, for a call that waits (body nil), when it is
// due and only if it still belongs to its group.
func (b *Bridge) startCall(h config.Agent, groupID string, c store.AgentCall, body []byte) {
	b.hooks.init()
	b.hooks.wg.Add(1)
	wait := c.Due.Sub(b.now())
	go func() {
		defer b.hooks.wg.Done()
		if body == nil {
			var ok bool
			if body, ok = b.whenDue(h, groupID, c, wait); !ok {
				return
			}
		}
		b.hooks.sem <- struct{}{}
		defer func() { <-b.hooks.sem }()
		b.call(h, groupID, c, body)
	}()
}

// whenDue waits until call c is due (wait from when it was started), then makes its body from the group
// as it is then. A group that fired again meanwhile is a new episode, which forgot the call (and wakes
// the hook anew): the call is not made, and the audit log says so.
func (b *Bridge) whenDue(h config.Agent, groupID string, c store.AgentCall, wait time.Duration) ([]byte, bool) {
	if wait > 0 {
		time.Sleep(wait)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	g, ok := b.d.Store.Group(groupID)
	i := -1
	if ok {
		i = slices.IndexFunc(g.Agents, func(x store.AgentCall) bool { return x.Delivery == c.Delivery })
	}
	if i < 0 || g.Firing() {
		b.d.Log.Info("agent call not made: its alert group fired again or is gone", "group", groupID, "hook", c.Hook, "delivery", c.Delivery)
		c.Status, c.Done = "failed", b.now()
		b.recordArchivedCall(groupID, c, "not made, the alert group fired again or is gone before it was due")
		return nil, false
	}
	return b.hookBody(&g, h, g.Agents[i]), true
}

// call tries the hook until it answers, it refuses for good, or the retries run out. What an agent saved is
// not called once the agent is disabled or has ended.
func (b *Bridge) call(h config.Agent, groupID string, c store.AgentCall, body []byte) {
	ctx := context.Background()
	for {
		if why := b.stoppedWith(h); why != "" {
			c.Status, c.Done, c.Code, c.Reason, c.Error = "failed", b.now(), 0, why, reasonText(why)
			b.count("agent", "error")
			b.recordCall(ctx, groupID, c)
			return
		}
		code, err := b.send(ctx, h, c, body)
		c.Attempts++
		c.Code, c.Error = code, ""
		switch {
		case err == nil:
			c.Status, c.Done = "ok", b.now()
			b.count("agent", "ok")
		case c.Attempts > len(wakeBackoff) || !retryable(code):
			c.Status, c.Done, c.Error = "failed", b.now(), err.Error()
			b.count("agent", "error")
		default:
			c.Error = err.Error()
		}
		b.recordCall(ctx, groupID, c)
		if c.Status != "pending" {
			return
		}
		time.Sleep(wakeBackoff[c.Attempts-1])
	}
}

// retryable says whether a failed attempt is worth repeating: no answer, a timeout, too many requests
// or a server error. Any other refusal (a wrong token, an unknown workflow) stays.
func retryable(code int) bool {
	return code == 0 || code == http.StatusRequestTimeout || code == http.StatusTooManyRequests || code >= 500
}

// send makes one attempt and returns the HTTP status (0 without an answer).
func (b *Bridge) send(ctx context.Context, h config.Agent, c store.AgentCall, body []byte) (int, error) {
	b.hooks.init()
	ctx, cancel := context.WithTimeout(ctx, wakeTimeout)
	defer cancel()
	target := h.URL
	if h.Kind == "github" {
		target = strings.TrimSuffix(h.API, "/") + "/repos/" + h.Repository + "/actions/workflows/" + url.PathEscape(h.Workflow) + "/dispatches"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", version.UserAgent())
	if h.Kind == "github" {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("Authorization", "Bearer "+h.Secret)
	} else {
		for name, value := range h.Headers { // the receiver's own secret, when it checks one
			req.Header.Set(name, value)
		}
		if h.Secret != "" {
			req.Header.Set("X-Beacon-Signature", notify.SignWebhook(h.Secret, body))
		}
		req.Header.Set("X-Beacon-Event", c.Event)
		req.Header.Set("X-Beacon-Delivery", c.Delivery)
	}
	resp, err := b.hooks.hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // without the address, which may carry a query string
		}
		return 0, fmt.Errorf("no answer: %s", cleanLine(err.Error()))
	}
	defer func() { _ = resp.Body.Close() }()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode/100 == 2 {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, fmt.Errorf("%s: %s", resp.Status, clean(answered(answer), 200, false))
}

// answered is what a refusal says for people: the message of its JSON, GitHub's and most receivers', or the
// whole of it.
func answered(body []byte) string {
	var v struct {
		Message string          `json:"message"`
		Error   json.RawMessage `json:"error"`
	}
	var text string
	var of struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &v)
	_ = json.Unmarshal(v.Error, &text) // {"error": "…"}, or {"error": {"message": "…"}}
	_ = json.Unmarshal(v.Error, &of)
	return cmp.Or(v.Message, text, of.Message, string(body))
}

// recordCall saves a call's progress on its group. When the call is done, it is also audited and
// echoed to the chat, and the card shows it.
func (b *Bridge) recordCall(ctx context.Context, groupID string, c store.AgentCall) {
	b.mu.Lock()
	defer b.release(ctx)
	g, ok := b.d.Store.Group(groupID)
	i := -1
	if ok {
		i = slices.IndexFunc(g.Agents, func(x store.AgentCall) bool { return x.Delivery == c.Delivery })
	}
	if i < 0 {
		b.recordArchivedCall(groupID, c, c.Status)
		return
	}
	// A runner can report before the webhook response is recorded, or during a transport retry.
	c.Run, c.RunStart = g.Agents[i].Run, g.Agents[i].RunStart
	g.Agents[i] = c
	if c.Status != "pending" && c.Event == "firing" && g.Firing() {
		b.showCard(&g)
	}
	if err := b.saveGroup(g); err != nil {
		b.d.Log.Error("save group", "err", err)
	}
	if c.Status != "pending" {
		b.called(ctx, &g, c, true)
	}
}

// recordArchivedCall stores a late transport outcome on the originating incident. Only the
// existing worker for that delivery calls this, under the same bridge lock as the live update.
func (b *Bridge) recordArchivedCall(group string, call store.AgentCall, detail string) {
	err := b.d.Store.UpdateOutcomeDelivery(group, call.Delivery, b.outcomeCutoff(b.now()),
		func(o store.IncidentOutcome, d *store.OutcomeAgentDelivery, _ string) (bool, *store.AuditEntry, error) {
			if d.Status != "pending" || call.Attempts < d.Attempts ||
				call.Status == "pending" && call.Attempts == d.Attempts {
				return false, nil, nil
			}
			d.Status, d.Attempts, d.DoneAt = call.Status, call.Attempts, call.Done
			if call.Status == "pending" {
				return true, nil, nil
			}
			entry := store.AuditEntry{Time: b.now(), Actor: "beacon", Via: "hook", Action: "wake_agent", Target: o.ID,
				Detail: fmt.Sprintf("%s (%s, %s): %s, %d attempts (delivery %s)", d.Called(), call.Kind, d.Event, detail, d.Attempts, d.ID)}
			return true, &entry, nil
		})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		b.d.Log.Error("record archived hook delivery", "group", group, "delivery", call.Delivery, "err", err)
	}
}

// called audits a finished call and, when its group is still known, tells the chat.
func (b *Bridge) called(ctx context.Context, g *store.Group, c store.AgentCall, echo bool) {
	outcome := "ok"
	if c.Status != "ok" {
		outcome = "failed: " + c.Error
	}
	_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: "beacon", Via: "hook", Action: "wake_agent", Target: g.ID,
		Detail: fmt.Sprintf("%s (%s, %s): %s, %d attempts", c.Called(), c.Kind, c.Event, outcome, c.Attempts)})
	if !echo {
		return
	}
	title := chatSafe(b.title(g))
	switch {
	case c.Status != "ok":
		b.echo(ctx, b.t("Delivery to callback %s for \"%s\" failed: %s", chatSafe(c.Called()), title, chatSafe(runReason(b.rt().Lang, c.Reason, c.Error))))
	case c.Event == "resolved":
		b.echo(ctx, b.t("Delivered recovery notice for \"%s\" to callback %s", title, chatSafe(c.Called())))
	default:
		b.echo(ctx, b.t("Delivered alert to callback %s for \"%s\"", chatSafe(c.Called()), title))
	}
}

// ruleName is what a rule's records keep of its name beside its ID: nothing when both are alike.
func ruleName(h config.Agent) string {
	if h.Name == h.Key() {
		return ""
	}
	return h.Name
}

// hook is the healing rule with this ID.
func (b *Bridge) hook(id string) (config.Agent, bool) {
	agents := b.rt().Config.Agents
	i := slices.IndexFunc(agents, func(h config.Agent) bool { return h.Key() == id })
	if i < 0 {
		return config.Agent{}, false
	}
	return agents[i], true
}

// ruleCalled is the healing rule a caller of the API names: by its ID, or by its name, which no other rule
// has for its ID (config.Config).
func (b *Bridge) ruleCalled(name string) (config.Agent, bool) {
	if h, ok := b.hook(name); ok {
		return h, true
	}
	agents := b.rt().Config.Agents
	if i := slices.IndexFunc(agents, func(h config.Agent) bool { return h.Name == name }); i >= 0 {
		return agents[i], true
	}
	return config.Agent{}, false
}

// resumeWakes takes up the calls a restart interrupted: one still pending is tried again when it was
// made in the last ten minutes, and given up otherwise.
func (b *Bridge) resumeWakes(ctx context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, g := range b.d.Store.Groups() {
		changed := b.resumeHealing(ctx, &g)
		for i, c := range g.Agents {
			if c.Status != "pending" || c.Kind == store.KindJob {
				continue
			}
			h, ok := b.hook(c.Hook)
			if ok && c.Event == "firing" && !h.External && !fromRuleEngine(&g) {
				c = b.unrun(c, store.CallRefused, reasonExternal, reasonText(reasonExternal))
				g.Agents[i], changed = c, true
				b.notRun(ctx, &g, c)
				continue
			}
			if ok && b.now().Sub(c.At) < wakeResume {
				var body []byte // a call that waits waits on, and is made when due
				if c.Due.IsZero() {
					body = b.hookBody(&g, h, c)
				}
				b.startCall(h, g.ID, c, body)
				continue
			}
			c.Status, c.Done, c.Error = "failed", b.now(), "interrupted by a restart of Beacon"
			if !ok {
				c.Error = "the hook is no longer configured"
			}
			g.Agents[i], changed = c, true
			b.called(ctx, &g, c, true)
		}
		if changed {
			if err := b.saveGroup(g); err != nil {
				b.d.Log.Error("save group", "err", err)
			}
		}
	}
}
