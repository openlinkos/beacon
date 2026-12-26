package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/version"
)

// Trying a hook from the settings: one call, now, about no alert, so that whoever sets a hook up sees
// that its address and its secret work before an outage depends on them.

// ErrNoHook is a hook that is not in the settings in force.
var ErrNoHook = errors.New("no healing rule with this id in the settings")

// hintTest is a test payload's hint.
const hintTest = "This is a test call from Beacon's settings, to check this hook's address and signature. There is no alert: " +
	"answer with a 2xx status and do not start an agent."

// HookTest is how a test call of a hook went. Status is the receiver's HTTP status (0 without an
// answer); Error says why it failed, without an address or a secret.
type HookTest struct {
	Hook       string `json:"hook"`
	Kind       string `json:"kind"`
	OK         bool   `json:"ok"`
	Status     int    `json:"status,omitempty"`
	Error      string `json:"error,omitempty"`
	Delivery   string `json:"delivery,omitempty"` // a webhook's test delivery
	DurationMS int64  `json:"duration_ms"`
}

// TestHook calls the hook with this ID once, at once, and says how it went. A webhook gets a signed payload
// whose event is test, about no alert, which a receiver answers without waking anyone (beacon-oncall
// answers 200 and runs nothing). A GitHub hook's token is checked by reading its workflow, which starts
// no run. The call is not retried, and the audit log records it.
func (b *Bridge) TestHook(ctx context.Context, who Actor, id string) (HookTest, error) {
	h, ok := b.ruleCalled(id)
	if !ok {
		return HookTest{}, fmt.Errorf("%w: %s", ErrNoHook, id)
	}
	if h.Kind == config.RuleJob {
		return HookTest{}, fmt.Errorf("%w: %s runs a saved job; run the job from the machines or from an alert", ErrBadInput, id)
	}
	out := HookTest{Hook: h.Key(), Kind: h.Kind}
	start := time.Now()
	var err error
	if h.Kind == "github" {
		out.Status, err = b.readWorkflow(ctx, h)
	} else {
		out.Delivery = newDelivery()
		out.Status, err = b.send(ctx, h, store.AgentCall{Event: "test", Delivery: out.Delivery}, b.testBody(h, out.Delivery))
	}
	out.DurationMS = time.Since(start).Milliseconds()
	out.OK = err == nil
	result := fmt.Sprintf("ok %d", out.Status)
	if err != nil {
		out.Error, result = err.Error(), "failed: "+err.Error()
	}
	_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "agent_hook_test", Target: h.Name, Detail: result})
	return out, nil
}

// testBody is a webhook's test payload: shaped as a firing one, about no alert.
func (b *Bridge) testBody(h config.Agent, delivery string) []byte {
	now := b.now()
	p := HookPayload{Delivery: delivery, Event: "test", At: now, Hook: h.Key(),
		Alert: AlertBrief{ID: "test", Status: "test", Severity: "info", Title: "Test from Beacon", Labels: map[string]string{}, StartsAt: now},
		Links: AlertLinks{MCP: b.apiURL("/mcp")}, Hint: hintTest, Untrusted: untrusted()}
	body, _ := json.Marshal(p)
	return body
}

// readWorkflow reads a GitHub hook's workflow with its token: GitHub answers 200 when the token may see
// it, which dispatching it also needs.
func (b *Bridge) readWorkflow(ctx context.Context, h config.Agent) (int, error) {
	b.hooks.init()
	ctx, cancel := context.WithTimeout(ctx, wakeTimeout)
	defer cancel()
	target := strings.TrimSuffix(h.API, "/") + "/repos/" + h.Repository + "/actions/workflows/" + url.PathEscape(h.Workflow)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", "Bearer "+h.Secret)
	req.Header.Set("User-Agent", version.UserAgent())
	resp, err := b.hooks.hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, fmt.Errorf("no answer: %s", cleanLine(err.Error()))
	}
	defer func() { _ = resp.Body.Close() }()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode == http.StatusOK {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, fmt.Errorf("%s: %s", resp.Status, clean(string(answer), 200, false))
}
