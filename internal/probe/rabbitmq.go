package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ---- rabbitmq

// RabbitMQ, as Uptime Kuma checks it: the management plugin's health checks over HTTP, which a node
// answers 200 with {"status":"ok"} when it is well and 503 with {"status":"failed","reason":…} when a
// resource alarm (memory or disk) is in effect. The probe asks /api/health/checks/alarms (an alarm
// anywhere in the cluster) and then /api/health/checks/local-alarms (on the node itself) of each node
// in turn, the target first, as Username with the password from PasswordFile, and is up on the first
// node that answers ok to both. Each node has an equal share of the time left, so that one that hangs
// leaves the others time. When none does, the last node's failure is the result: dns, connect, timeout
// and tls as for any request; auth when the API refuses the credentials (401) or the user may not see
// the health checks (403, a user without the monitoring tag); alarm when an alarm is in effect;
// http_status for another status (404 before RabbitMQ 3.8.10, which has no health checks); protocol for
// an answer that is not the health check's JSON.

// rabbitmqChecks are the health checks asked of each node, in turn.
var rabbitmqChecks = []string{"/api/health/checks/alarms", "/api/health/checks/local-alarms"}

// maxRabbitMQNodes bounds the further nodes a module names.
const maxRabbitMQNodes = 20

func (r *RabbitMQModule) check() error {
	if len(r.Nodes) > maxRabbitMQNodes {
		return fmt.Errorf("rabbitmq.nodes: at most %d", maxRabbitMQNodes)
	}
	for _, n := range r.Nodes {
		if err := RabbitMQNode(n); err != nil {
			return fmt.Errorf("rabbitmq.nodes: %w", err)
		}
	}
	if !oneLine(r.Username, 1024) || strings.Contains(r.Username, ":") {
		return errors.New("rabbitmq.username: at most 1024 bytes on one line, without a colon")
	}
	if r.PasswordFile != "" && r.Username == "" {
		return errors.New("rabbitmq: a password file needs a username")
	}
	return nil
}

// RabbitMQNode checks a node's management URL: http:// or https://, without credentials, a query or a
// fragment.
func RabbitMQNode(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" ||
		u.Fragment != "" || len(s) > 2048 || strings.ContainsFunc(s, isControl) || strings.Contains(s, " ") {
		return fmt.Errorf("%q is not a management URL such as https://rabbit.example.com:15672", s)
	}
	return nil
}

func (p *Prober) rabbitmq(ctx context.Context, m RabbitMQModule, target string) Result {
	password, err := p.secret("rabbitmq.password_file", m.PasswordFile)
	if err != nil {
		return fail(ReasonConfig, err)
	}
	if err := RabbitMQNode(target); err != nil {
		return fail(ReasonConfig, err)
	}
	insecure := m.TLSConfig != nil && m.TLSConfig.InsecureSkipVerify
	c := p.clientWith(m.IPConfig, true, 0, insecure)
	nodes := append([]string{target}, m.Nodes...)
	var r Result
	for i, node := range nodes {
		nctx, cancel := shareOf(ctx, len(nodes)-i)
		r = p.rabbitmqNode(nctx, c, node, m.Username, password)
		cancel()
		if r.Success || ctx.Err() != nil {
			break
		}
	}
	return r
}

// shareOf is ctx with an equal share of the time it has left, for one of n tries still to make.
func shareOf(ctx context.Context, n int) (context.Context, context.CancelFunc) {
	dl, ok := ctx.Deadline()
	if !ok || n <= 1 {
		return context.WithCancel(ctx)
	}
	return context.WithDeadline(ctx, time.Now().Add(time.Until(dl)/time.Duration(n)))
}

// rabbitmqNode asks one node both health checks.
func (p *Prober) rabbitmqNode(ctx context.Context, c *http.Client, node, user, password string) Result {
	var r Result
	for _, path := range rabbitmqChecks {
		req, err := p.request(ctx, http.MethodGet, strings.TrimSuffix(node, "/")+path, map[string]string{"Accept": "application/json"})
		if err != nil {
			return fail(ReasonConfig, err)
		}
		req.SetBasicAuth(user, password)
		resp, err := c.Do(req) //nolint:gosec,bodyclose // G704: requesting the configured node is what a probe is for; drain closes the body
		if err != nil {
			return fail(classify(ctx, err), err)
		}
		body := drain(resp.Body, 64<<10)
		r = Result{Samples: []Sample{statusSample(resp.StatusCode)}}
		if exp, ok := certExpiry(resp.TLS); ok {
			r.Samples = append(r.Samples, Sample{Name: "probe_ssl_earliest_cert_expiry", Value: exp})
		}
		var health struct {
			Status string `json:"status"`
			Reason string `json:"reason"`
		}
		jsonErr := json.Unmarshal(body, &health)
		switch {
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			r.Reason, r.Detail = ReasonAuth, node+path+": "+resp.Status
		case resp.StatusCode == http.StatusOK && jsonErr == nil && health.Status == "ok":
			continue
		case (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusServiceUnavailable) && jsonErr == nil && health.Status == "failed":
			r.Reason, r.Detail = ReasonAlarm, fmt.Sprintf("%s%s: %.200s", node, path, health.Reason)
		case resp.StatusCode != http.StatusOK:
			r.Reason, r.Detail = ReasonHTTPStatus, node+path+": "+resp.Status
		default:
			r.Reason, r.Detail = ReasonProtocol, node+path+": not a health check's answer"
		}
		return r
	}
	r.Success = true
	return r
}
