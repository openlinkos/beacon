package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vm"
)

// upstream stands for VictoriaMetrics: it keeps what it was asked and answers a fixed result.
type upstream struct {
	mu     sync.Mutex
	asked  []url.Values
	paths  []string
	status int
	body   string
}

func (u *upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	u.mu.Lock()
	u.asked, u.paths = append(u.asked, r.Form), append(u.paths, r.Method+" "+r.URL.Path)
	status, body := u.status, u.body
	u.mu.Unlock()
	if status == 0 {
		status, body = 200, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"__name__":"node_load1","host":"web-1"},"value":[1,"2"]}]}}`
	}
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

func (u *upstream) last() (string, url.Values) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.asked) == 0 {
		return "", nil
	}
	return u.paths[len(u.paths)-1], u.asked[len(u.asked)-1]
}

func (u *upstream) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.asked)
}

// setupMetrics is the API over a stand-in for VictoriaMetrics, with tokens of each reach: everything
// (status:read, every machine), every machine or web-1 alone without status:read, two machines with it,
// and none: a token of machines' scopes alone (metrics:read) reaches no machine, whatever it is given.
func setupMetrics(t *testing.T) (*testutil.Env, client, *upstream, map[string]string) {
	t.Helper()
	e := testutil.New(t)
	for _, name := range []string{"web-1", "web-2", "db-3"} {
		if err := e.Store.PutMachine(store.Machine{Name: name, Address: "192.0.2.1:22", User: "root"}); err != nil {
			t.Fatal(err)
		}
	}
	up := &upstream{}
	vmSrv := httptest.NewServer(up)
	t.Cleanup(vmSrv.Close)
	c := vm.New(vmSrv.URL, nil)
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Metrics: func() *vm.Client { return c }}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	tokens := map[string]string{
		"all":     e.Token(t, "all", "status:read"),
		"none":    e.Token(t, "none", "metrics:read"),
		"other":   e.Token(t, "other", "alerts:write"),
		"web1":    e.Token(t, "web1", "metrics:read", "machines:ssh"),
		"web1+":   e.Token(t, "web1plus", "status:read"),
		"every":   e.Token(t, "every", "metrics:read", "machines:ssh"),
		"nothing": e.Token(t, "nothing", "status:read"),
	}
	for name, access := range map[string]store.MachineAccess{"web1": store.NamedAccess("web-1"), "web1plus": store.NamedAccess("web-1", "db-3"),
		"every": store.AllMachines(), "nothing": store.NamedAccess()} {
		if _, err := e.Store.UpdateToken(name, func(tok *store.Token) error { tok.MachineAccess = access; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	return e, client{t, srv}, up, tokens
}

// What each caller's queries are narrowed to, as VictoriaMetrics receives it.
func TestMetricsNarrowed(t *testing.T) {
	t.Parallel()
	_, c, up, tokens := setupMetrics(t)
	for who, want := range map[string][]string{
		"all":     nil, // every machine, and the monitors
		"every":   {`{host!=""}`},
		"web1":    {`{host=~"web-1"}`},
		"web1+":   {`{host=~"db-3|web-1"}`, `{host=""}`, `{job="probe",__name__!~"node_.+|namedprocess_.+"}`},
		"nothing": {`{host=""}`, `{job="probe",__name__!~"node_.+|namedprocess_.+"}`},
	} {
		code, out := c.do("GET", "/api/v1/metrics/query?query="+url.QueryEscape(`node_load1{host="web-2"}`), tokens[who], "")
		if code != 200 || out["status"] != "success" {
			t.Fatalf("%s: %d %v", who, code, out)
		}
		path, form := up.last()
		if path != "POST /api/v1/query" || form.Get("query") != `node_load1{host="web-2"}` || !slices.Equal(form["extra_filters[]"], want) {
			t.Errorf("%s: VictoriaMetrics was asked %s %v, want the query as it is and the filters %q", who, path, form, want)
		}
	}
}

// Who has no machine reads nothing, not everything: VictoriaMetrics is not even asked.
func TestMetricsWithoutMachines(t *testing.T) {
	t.Parallel()
	_, c, up, tokens := setupMetrics(t)
	for path, want := range map[string]string{
		"query?query=up": `{"status":"success","data":{"resultType":"vector","result":[]}}`,
		"query_range?query=up&start=1&end=2&step=1": `{"status":"success","data":{"resultType":"matrix","result":[]}}`,
		"series?match[]=up":                         `{"status":"success","data":[]}`,
		"labels":                                    `{"status":"success","data":[]}`,
		"label/host/values":                         `{"status":"success","data":[]}`,
	} {
		if code, body := c.raw("GET", "/api/v1/metrics/"+path, tokens["none"]); code != 200 || body != want {
			t.Errorf("%s: %d %s", path, code, body)
		}
	}
	if n := up.count(); n != 0 {
		t.Errorf("VictoriaMetrics was asked %d times for a caller without a machine", n)
	}
	if code, out := c.do("GET", "/api/v1/metrics/query?query=up", tokens["other"], ""); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("without the scope: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/metrics/query?query=up", "", ""); code != 401 {
		t.Errorf("without a credential: %d %v", code, out)
	}
}

// Nothing of a request reaches VictoriaMetrics but the parameters each query has: a filter, a tenant or
// a switch of the caller's own would widen what it reads.
func TestMetricsParameters(t *testing.T) {
	t.Parallel()
	_, c, up, tokens := setupMetrics(t)
	for _, smuggled := range []string{"extra_filters[]=" + url.QueryEscape(`{host="web-2"}`), "extra_filters=" + url.QueryEscape(`{host="web-2"}`),
		"extra_label=host%3Dweb-2", "latency_offset=1ms", "nocache=1", "timeout=1h", "trace=1", "match[]=up", "round_digits=1", "Query=up", "max_lookback=1d"} {
		code, out := c.do("GET", "/api/v1/metrics/query?query=up&"+smuggled, tokens["web1"], "")
		if code != 400 || out["code"] != "bad_input" || out["status"] != "error" {
			t.Errorf("%s: %d %v", smuggled, code, out)
		}
	}
	if n := up.count(); n != 0 {
		t.Fatalf("VictoriaMetrics was asked %d times", n)
	}
	for path, want := range map[string]string{
		"query?query=up&time=2027-01-01T00:00:00Z&step=5m":           "POST /api/v1/query",
		"query_range?query=up&start=1&end=2&step=15s":                "POST /api/v1/query_range",
		"series?match[]=up&match[]=node_load1&start=1&end=2&limit=5": "POST /api/v1/series",
		"labels?match[]=up":              "POST /api/v1/labels",
		"label/__name__/values?limit=10": "POST /api/v1/label/__name__/values",
	} {
		if code, body := c.raw("GET", "/api/v1/metrics/"+path, tokens["web1"]); code != 200 {
			t.Errorf("%s: %d %s", path, code, body)
		}
		got, form := up.last()
		if got != want || !slices.Equal(form["extra_filters[]"], []string{`{host=~"web-1"}`}) {
			t.Errorf("%s: VictoriaMetrics was asked %s %v", path, got, form)
		}
		for k := range form {
			if !slices.Contains([]string{"query", "time", "step", "start", "end", "match[]", "limit", "extra_filters[]"}, k) {
				t.Errorf("%s: %s went on to VictoriaMetrics", path, k)
			}
		}
	}
	if c.raw("GET", "/api/v1/metrics/label/__name__/values?limit=10", tokens["web1"]); true {
		if _, form := up.last(); form.Get("limit") != "10" {
			t.Errorf("the limit did not go on: %v", form)
		}
	}
	for _, bad := range []string{"query", "query?query=", "query_range?query=up", "series", "label/a%20b/values", "label/..%2f..%2fadmin/values", "query?query=" + strings.Repeat("a", 17<<10)} {
		if code, out := c.do("GET", "/api/v1/metrics/"+bad, tokens["web1"], ""); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s: %d %v", bad[:min(len(bad), 40)], code, out["code"])
		}
	}
}

func TestMetricsErrors(t *testing.T) {
	t.Parallel()
	e, c, up, tokens := setupMetrics(t)
	up.mu.Lock()
	up.status, up.body = 400, `{"status":"error","errorType":"400","error":"cannot parse \"sum((\": unexpected end \u001b[31m"}`
	up.mu.Unlock()
	code, out := c.do("GET", "/api/v1/metrics/query?query=sum((", tokens["all"], "")
	msg, _ := out["error"].(string)
	if code != 422 || out["code"] != "metrics.bad_query" || out["status"] != "error" || out["errorType"] != "bad_data" || !strings.Contains(msg, "cannot parse") || strings.ContainsRune(msg, 0x1b) {
		t.Errorf("a refused query: %d %v", code, out)
	}
	up.mu.Lock()
	up.status, up.body = 503, "the storage at http://vm.internal.example.com:8428 is read-only"
	up.mu.Unlock()
	code, out = c.do("GET", "/api/v1/metrics/query?query=up", tokens["all"], "")
	if msg, _ := out["error"].(string); code != 502 || out["code"] != "metrics.unavailable" || strings.Contains(msg, "vm.internal") {
		t.Errorf("a failing store: %d %v", code, out)
	}
	up.mu.Lock()
	up.status, up.body = 200, "<html>not JSON</html>"
	up.mu.Unlock()
	if code, out = c.do("GET", "/api/v1/metrics/query?query=up", tokens["all"], ""); code != 502 || out["code"] != "metrics.unavailable" {
		t.Errorf("an answer that is no JSON: %d %v", code, out)
	}
	// without a metrics store
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default()}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	if code, out = (client{t, srv}).do("GET", "/api/v1/metrics/query?query=up", tokens["all"], ""); code != 503 || out["code"] != "metrics.unavailable" {
		t.Errorf("without a metrics store: %d %v", code, out)
	}
}

func TestMetricsStep(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ start, end, want string }{
		{"0", "3600", "60s"}, {"0", "86400", "1440s"}, {"0", "60", "15s"}, {"2027-01-01T00:00:00Z", "2027-01-01T06:00:00Z", "360s"},
		{"nonsense", "1", "60s"}, {"10", "5", "60s"},
	} {
		if got := MetricsStep(c.start, c.end); got != c.want {
			t.Errorf("MetricsStep(%s, %s) = %s, want %s", c.start, c.end, got, c.want)
		}
	}
}

// TestMetricsHostile is the boundary against a real VictoriaMetrics (BEACON_TEST_VM, as package rules'
// tests): a caller of one machine asks for another's series in every spelling there is, and is answered
// its own machine's alone.
func TestMetricsHostile(t *testing.T) {
	base := os.Getenv("BEACON_TEST_VM")
	if base == "" {
		t.Skip("BEACON_TEST_VM names no VictoriaMetrics")
	}
	c := vm.New(base, nil)
	n := fmt.Sprintf("hostile_%d", time.Now().UnixNano())
	now := time.Now().Add(-2 * time.Minute).UnixMilli() // older than what VictoriaMetrics holds back from a query near now
	text := fmt.Sprintf(`%[1]s_load{host="mine",job="host"} 1 %[2]d
%[1]s_load{host="theirs",job="host",secret="s3cr3t-of-theirs"} 2 %[2]d
%[1]s_load{host="mine-2",job="host",secret="s3cr3t-of-mine-2"} 3 %[2]d
%[1]s_verdict{job="beacon",monitor="theirs-site",secret="s3cr3t-of-beacon"} 1 %[2]d
%[1]s_probe{host="edge-1",job="probe",secret="s3cr3t-of-probe"} 1 %[2]d
node_%[1]s{host="edge-1",job="probe",secret="s3cr3t-of-location"} 1 %[2]d
`, n, now)
	if err := c.Import(context.Background(), []byte(text)); err != nil {
		t.Fatal(err)
	}
	s := &Server{Log: slog.Default(), Metrics: func() *vm.Client { return c }}
	all := store.Principal{Scopes: []string{"status:read"}, MachineAccess: store.AllMachines()}
	for range 150 { // until VictoriaMetrics answers with what was written
		body, err := s.QueryMetrics(context.Background(), all, MetricsSeries, "", url.Values{"match[]": {`{__name__=~".*` + n + `.*"}`}})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(body), n) == 6 {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	// the control: who may read everything reads every secret with such a query, at one moment and over a range
	for kind, params := range map[string]url.Values{
		MetricsQuery:      {"query": {`{secret=~".+"}`}},
		MetricsQueryRange: {"query": {`{secret=~".+"}`}, "start": {fmt.Sprint(now/1000 - 600)}, "end": {fmt.Sprint(now/1000 + 60)}, "step": {"15s"}},
	} {
		var body []byte
		var err error
		for range 150 {
			if body, err = s.QueryMetrics(context.Background(), all, kind, "", params); err != nil || strings.Count(string(body), "s3cr3t-of-") >= 5 {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		for _, secret := range []string{"theirs", "mine-2", "beacon", "probe", "location"} {
			if !strings.Contains(string(body), "s3cr3t-of-"+secret) {
				t.Fatalf("%s: who reads everything did not read %s's series: %s %v", kind, secret, body, err)
			}
		}
	}
	mine := store.Principal{Scopes: []string{"metrics:read"}, MachineAccess: store.NamedAccess("mine")}
	queries := []string{
		n + `_load`,
		n + `_load{host="theirs"}`,
		n + `_load{host=~".*"}`,
		n + `_load{host!="mine"}`,
		n + `_load{host=~"theirs|mine-2"}`,
		`{__name__=~".*` + n + `.*"}`,
		`{__name__=~".+", host="theirs"}`,
		`{secret=~".+"}`,
		n + `_load or ` + n + `_load{host="theirs"}`,
		n + `_load{host="mine"} or on() ` + n + `_verdict`,
		`label_replace(` + n + `_load{host="theirs"}, "host", "mine", "host", ".*")`,
		`label_replace(` + n + `_load, "host", "mine", "secret", ".*")`,
		`max_over_time(` + n + `_load{host="theirs"}[1h:10s])`,
		`sum(` + n + `_load) by (secret)`,
		`count by (host, secret) ({__name__=~"` + n + `.*"})`,
		`group by (secret) (` + n + `_load{host!~"mine"})`,
		`label_join(` + n + `_verdict, "host", "", "job")`,
		`absent(` + n + `_load{host="mine"}) or ` + n + `_probe`,
		`(` + n + `_load{host="theirs"} unless ` + n + `_load{host="mine"})`,
		n + `_load{host="theirs"} # {host="mine"}`,
		`union(` + n + `_load{host="theirs"}, ` + n + `_verdict)`,
		`label_set(` + n + `_load{host="theirs"}, "host", "mine")`,
		`topk(10, {__name__!=""})`,
		`with (f(x) = x{host="theirs"}) f(` + n + `_load)`,
		n + `_load{host="mine" or host="theirs"}`,
		n + `_load{host="mine"}) or (` + n + `_load{host="theirs"}`,
		`node_` + n,
		n + `_load{host="mine-2"}`,
	}
	for _, q := range queries {
		for kind, params := range map[string]url.Values{
			MetricsQuery:      {"query": {q}},
			MetricsQueryRange: {"query": {q}, "start": {fmt.Sprint(now/1000 - 600)}, "end": {fmt.Sprint(now/1000 + 60)}, "step": {"15s"}},
		} {
			body, err := s.QueryMetrics(context.Background(), mine, kind, "", params)
			if err != nil {
				var me *MetricsError
				if !errors.As(err, &me) || me.Code != "metrics.bad_query" {
					t.Errorf("%s %s: %v", kind, q, err)
				}
				continue // a query VictoriaMetrics does not take reads nothing
			}
			if strings.Contains(string(body), "s3cr3t") {
				t.Errorf("%s %s read another's series: %s", kind, q, body)
			}
		}
	}
	for _, m := range []string{`{__name__=~".+"}`, `{host="theirs"}`, `{secret=~".+"}`, n + `_load`, n + `_verdict`} {
		for kind, name := range map[string]string{MetricsSeries: "", MetricsLabels: "", MetricsValues: "secret"} {
			body, err := s.QueryMetrics(context.Background(), mine, kind, name, url.Values{"match[]": {m}})
			if err != nil {
				t.Fatalf("%s %s: %v", kind, m, err)
			}
			if strings.Contains(string(body), "s3cr3t") || strings.Contains(string(body), `"secret"`) {
				t.Errorf("%s %s read another's series: %s", kind, m, body)
			}
		}
	}
	// the values of a label, without any selector of the caller's
	for label, want := range map[string][]string{"host": {"mine"}, "secret": {}, "monitor": {}} {
		body, err := s.QueryMetrics(context.Background(), mine, MetricsValues, label, url.Values{"match[]": {`{__name__=~"(node_)?` + n + `.*"}`}})
		var out struct{ Data []string }
		if err != nil || json.Unmarshal(body, &out) != nil || !slices.Equal(out.Data, want) {
			t.Errorf("the values of %s: %s %v, want %v", label, body, err, want)
		}
	}
	// and what the caller may read, it reads
	body, err := s.QueryMetrics(context.Background(), mine, MetricsQuery, "", url.Values{"query": {n + `_load`}})
	if err != nil || strings.Count(string(body), `"host":"mine"`) != 1 || strings.Contains(string(body), "theirs") {
		t.Errorf("its own series: %s %v", body, err)
	}

	// who reads the monitors reads Beacon's verdicts and the probes' results besides its machines, and not
	// the host metrics of a location's machine, nor another machine's
	reader := store.Principal{Scopes: []string{"status:read"}, MachineAccess: store.NamedAccess("mine")}
	body, err = s.QueryMetrics(context.Background(), reader, MetricsSeries, "", url.Values{"match[]": {`{__name__=~"(node_)?` + n + `.*"}`}})
	got := string(body)
	if err != nil || !strings.Contains(got, "s3cr3t-of-beacon") || !strings.Contains(got, "s3cr3t-of-probe") || !strings.Contains(got, `"host":"mine"`) ||
		strings.Contains(got, "s3cr3t-of-theirs") || strings.Contains(got, "s3cr3t-of-mine-2") || strings.Contains(got, "s3cr3t-of-location") {
		t.Errorf("who reads the monitors and one machine: %s %v", got, err)
	}
	// who reaches every machine without reading the monitors reads the machines' series and no verdict
	machines := store.Principal{Scopes: []string{"metrics:read"}, MachineAccess: store.AllMachines()}
	body, err = s.QueryMetrics(context.Background(), machines, MetricsSeries, "", url.Values{"match[]": {`{__name__=~"(node_)?` + n + `.*"}`}})
	if got = string(body); err != nil || !strings.Contains(got, "s3cr3t-of-theirs") || strings.Contains(got, "s3cr3t-of-beacon") {
		t.Errorf("who reaches every machine: %s %v", got, err)
	}
	// and who has nothing, nothing
	nobody := store.Principal{Scopes: []string{"metrics:read"}, MachineAccess: store.NamedAccess()}
	if body, err = s.QueryMetrics(context.Background(), nobody, MetricsQuery, "", url.Values{"query": {`{__name__=~".+"}`}}); err != nil || strings.Contains(string(body), "metric") {
		t.Errorf("who has no machine: %s %v", body, err)
	}
}
