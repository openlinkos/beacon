package mcpserver

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vm"
)

// query_metrics asks what GET /api/v1/metrics/query and query_range ask, narrowed for the caller alike.
func TestQueryMetrics(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	var mu sync.Mutex
	var asked []string
	var forms []url.Values
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		asked, forms = append(asked, r.URL.Path), append(forms, r.Form)
		mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "query_range") {
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"host":"web-1"},"values":[[1,"1"],[2,"2"]]}]}}`))
			return
		}
		if r.Form.Get("query") == "bad((" {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"status":"error","errorType":"400","error":"cannot parse"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"__name__":"node_load1","host":"web-1"},"value":[1,"2.5"]}]}}`))
	}))
	defer upstream.Close()
	c := vm.New(upstream.URL, nil)
	rest := &api.Server{Bridge: e.Bridge, Auth: &api.Auth{Store: e.Store}, Log: slog.Default(), Metrics: func() *vm.Client { return c }}
	srv := httptest.NewServer(Handler(e.Bridge, SSH{}, rest.Auth, slog.Default(), WithAPI(rest)))
	defer srv.Close()
	if err := e.Store.PutMachine(store.Machine{Name: "web-1", Address: "192.0.2.1:22", User: "root"}); err != nil {
		t.Fatal(err)
	}
	narrow := e.Token(t, "narrow", "metrics:read", "machines:ssh")
	if _, err := e.Store.UpdateToken("narrow", func(tok *store.Token) error { tok.MachineAccess = store.NamedAccess("web-1"); return nil }); err != nil {
		t.Fatal(err)
	}
	last := func() (string, url.Values) {
		mu.Lock()
		defer mu.Unlock()
		return asked[len(asked)-1], forms[len(forms)-1]
	}

	s := connect(t, srv.URL, narrow)
	res, text := call(t, s, "query_metrics", map[string]any{"query": `node_load1{host="web-2"}`})
	var out metricsOut
	if err := json.NewDecoder(strings.NewReader(text)).Decode(&out); err != nil || res.IsError {
		t.Fatalf("%v: %s", err, text)
	}
	if out.ResultType != "vector" || len(out.Series) != 1 || out.Series[0].Metric["host"] != "web-1" || out.Series[0].Value == nil || out.Total != 1 || out.Truncated || out.Untrusted == nil {
		t.Errorf("an instant query: %s", text)
	}
	if path, form := last(); path != "/api/v1/query" || !slices.Equal(form["extra_filters[]"], []string{`{host=~"web-1"}`}) || form.Get("query") != `node_load1{host="web-2"}` {
		t.Errorf("VictoriaMetrics was asked %s %v", path, form)
	}
	res, text = call(t, s, "query_metrics", map[string]any{"query": "node_load1", "start": "1000", "end": "4600"})
	if err := json.NewDecoder(strings.NewReader(text)).Decode(&out); err != nil || res.IsError || out.ResultType != "matrix" || len(out.Series[0].Values) != 2 {
		t.Fatalf("a range query: %v %s", err, text)
	}
	if path, form := last(); path != "/api/v1/query_range" || form.Get("step") != "60s" || form.Get("start") != "1000" || !slices.Equal(form["extra_filters[]"], []string{`{host=~"web-1"}`}) {
		t.Errorf("VictoriaMetrics was asked %s %v", path, form)
	}
	for _, c := range []struct {
		in   map[string]any
		want string
	}{
		{map[string]any{"query": ""}, "query is required"},
		{map[string]any{"query": "up", "end": "5"}, "a range needs its start"},
		{map[string]any{"query": "up", "start": "1", "time": "5"}, "not both"},
		{map[string]any{"query": "bad(("}, "cannot parse (metrics.bad_query)"},
	} {
		if res, text := call(t, s, "query_metrics", c.in); !res.IsError || !strings.Contains(text, c.want) {
			t.Errorf("%v: %s", c.in, text)
		}
	}

	// who has no machine reads nothing, and who lacks the scope is told so
	mu.Lock()
	before := len(asked)
	mu.Unlock()
	res, text = call(t, connect(t, srv.URL, e.Token(t, "gateway", "metrics:read")), "query_metrics", map[string]any{"query": "up"})
	if err := json.NewDecoder(strings.NewReader(text)).Decode(&out); err != nil || res.IsError || len(out.Series) != 0 || out.Total != 0 {
		t.Errorf("without machines: %s", text)
	}
	mu.Lock()
	after := len(asked)
	mu.Unlock()
	if after != before {
		t.Error("VictoriaMetrics was asked for a caller without a machine")
	}
	if res, text = call(t, connect(t, srv.URL, e.Token(t, "other", "alerts:write")), "query_metrics", map[string]any{"query": "up"}); !res.IsError || !strings.Contains(text, "auth.scope") {
		t.Errorf("without the scope: %s", text)
	}
}

// A long answer is cut to its first series and each one's latest points, and says so.
func TestCutMetrics(t *testing.T) {
	t.Parallel()
	var series []string
	for i := range 500 {
		series = append(series, fmt.Sprintf(`{"metric":{"host":"web-%d"},"value":[1,"%d"]}`, i, i))
	}
	out, err := cutMetrics([]byte(`{"status":"success","data":{"resultType":"vector","result":[` + strings.Join(series, ",") + `]}}`))
	if err != nil || out.Total != 500 || len(out.Series) != maxMetricSeries || !out.Truncated || !strings.Contains(out.More, "200 of 500 series") {
		t.Errorf("many series: %d of %d, %q, %v", len(out.Series), out.Total, out.More, err)
	}
	var points []string
	for i := range 5000 {
		points = append(points, fmt.Sprintf(`[%d,"1"]`, i))
	}
	out, err = cutMetrics([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"host":"a"},"values":[` + strings.Join(points, ",") + `]}]}}`))
	if err != nil || len(out.Series) != 1 || len(out.Series[0].Values) != maxMetricPoints || out.Series[0].Values[maxMetricPoints-1][0] != float64(4999) ||
		!out.Truncated || !strings.Contains(out.More, "latest points") {
		t.Errorf("many points: %d, %q, %v", len(out.Series[0].Values), out.More, err)
	}
	long := strings.Repeat("x", 2000)
	series = nil
	for i := range 100 {
		series = append(series, fmt.Sprintf(`{"metric":{"host":"web-%d","path":%q},"value":[1,"1"]}`, i, long))
	}
	out, err = cutMetrics([]byte(`{"status":"success","data":{"resultType":"vector","result":[` + strings.Join(series, ",") + `]}}`))
	b, _ := json.Marshal(out)
	if err != nil || len(b) > maxMetricBytes+2000 || !out.Truncated || len(out.Series) == 0 {
		t.Errorf("long label sets: %d bytes, %d series, %v", len(b), len(out.Series), err)
	}
	out, err = cutMetrics([]byte(`{"status":"success","data":{"resultType":"scalar","result":[1,"42"]}}`))
	if err != nil || out.Scalar == nil || out.Scalar[1] != "42" || out.Truncated {
		t.Errorf("a scalar: %+v %v", out, err)
	}
	if _, err = cutMetrics([]byte(`<html>`)); err == nil {
		t.Error("what is no JSON was read")
	}
}
