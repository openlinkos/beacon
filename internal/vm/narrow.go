package vm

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

	"github.com/openlinkos/beacon/internal/version"
)

// Opts narrow a query and say how fresh its answer must be.
type Opts struct {
	// Filters are series selectors, such as {host=~"a|b"}, that VictoriaMetrics applies to every selector of
	// the query (extra_filters[]): a series is read when one of them matches it. They are how a query is
	// held to what its caller may read, whatever its text says.
	Filters []string
	// Fresh answers from the samples VictoriaMetrics has now. Without it a query near now is answered as
	// of 30 seconds ago (-search.latencyOffset), which a rule evaluated every few seconds cannot wait for.
	Fresh bool
	// NoCache answers past VictoriaMetrics' cache of results, as a rule's evaluation must.
	NoCache bool
}

// freshOffset is the latency_offset of a fresh query: zero means the server's default, so the least there is.
const freshOffset = "1ms"

func (o Opts) add(q url.Values) {
	for _, f := range o.Filters {
		q.Add("extra_filters[]", f)
	}
	if o.Fresh {
		q.Set("latency_offset", freshOffset)
	}
	if o.NoCache {
		q.Set("nocache", "1")
	}
}

// Error is an error VictoriaMetrics answered: it was reached, and refused the query.
type Error struct {
	Status  int    // the HTTP status
	Type    string // errorType, as the Prometheus API has it
	Message string
}

func (e *Error) Error() string { return "VictoriaMetrics: " + e.Message }

// Refused reports whether err is VictoriaMetrics refusing a query as wrong (a status of 4xx), rather
// than failing or not being reached: the same query will be refused again.
func Refused(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status >= 400 && e.Status < 500 && e.Status != http.StatusTooManyRequests
}

// MaxRaw is the largest answer Raw reads.
const MaxRaw = 32 << 20

// ErrTooLarge is an answer larger than MaxRaw.
var ErrTooLarge = errors.New("the answer is larger than 32 MiB; ask for less")

// ErrNotConfigured is a client without a server.
var ErrNotConfigured = errors.New("no metrics store is configured")

// Raw asks a query endpoint of the Prometheus API (path such as /api/v1/query) with the parameters q and
// o, and returns the answer's body as it is when the server answered 200. A refusal is an *Error.
func (c *Client) Raw(ctx context.Context, path string, q url.Values, o Opts) ([]byte, error) {
	if c == nil || c.base == "" {
		return nil, ErrNotConfigured
	}
	if q == nil {
		q = url.Values{}
	}
	o.add(q)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, strings.NewReader(q.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", version.UserAgent())
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxRaw+1))
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		e := &Error{Status: resp.StatusCode, Message: strings.TrimSpace(string(b[:min(len(b), 2000)]))}
		var said struct {
			ErrorType string `json:"errorType"`
			Error     string `json:"error"`
		}
		if json.Unmarshal(b, &said) == nil && said.Error != "" {
			e.Type, e.Message = said.ErrorType, said.Error
		}
		if e.Message == "" {
			e.Message = resp.Status
		}
		return nil, e
	}
	if len(b) > MaxRaw {
		return nil, ErrTooLarge
	}
	return b, nil
}

// QueryOpts evaluates an instant query at t (the zero t is the server's now) with o.
func (c *Client) QueryOpts(ctx context.Context, query string, t time.Time, o Opts) ([]Sample, error) {
	q := url.Values{"query": {query}}
	if !t.IsZero() {
		q.Set("time", unix(t))
	}
	b, err := c.Raw(ctx, "/api/v1/query", q, o)
	if err != nil {
		return nil, err
	}
	var out struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Metric map[string]string `json:"metric"`
				Value  [2]any            `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	switch {
	case out.Status != "success":
		return nil, fmt.Errorf("query: status %q", out.Status)
	case out.Data.ResultType != "vector":
		// a rule's expression gives a set of series at one time, as Prometheus asks of an alerting rule
		return nil, &Error{Status: http.StatusUnprocessableEntity, Type: "bad_data",
			Message: "the expression gives a " + out.Data.ResultType + ", not an instant vector: a set of series at one time"}
	}
	samples := make([]Sample, 0, len(out.Data.Result))
	for _, r := range out.Data.Result {
		if p, ok := point(r.Value); ok {
			samples = append(samples, Sample{Labels: r.Metric, Value: p.V})
		}
	}
	return samples, nil
}
