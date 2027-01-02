package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/rules"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vm"
)

// The metric queries: the five read endpoints of the Prometheus API, answered from VictoriaMetrics in
// Prometheus' own format, for who holds metrics:read or reads the monitors (status:read).
//
// What a caller reads is narrowed to its machines, and the narrowing is a boundary: VictoriaMetrics
// applies the selectors given as extra_filters[] to every selector of the query, so that no spelling of
// it (a subquery, an or, label_replace, a regular expression over __name__) reads another machine's
// series. The query's text is never rewritten, and no parameter of the request reaches VictoriaMetrics
// but the ones named in metricParams: a caller's own extra_filters[] would widen what it reads, since
// several are alternatives. Who has no machine, and does not read the monitors, reads nothing.

var metricRoutes = []string{
	"GET /api/v1/metrics/query", "GET /api/v1/metrics/query_range", "GET /api/v1/metrics/series", "GET /api/v1/metrics/labels",
	"GET /api/v1/metrics/label/{name}/values",
}

func init() { Routes = append(Routes, metricRoutes...) }

// metricsRead admits who may query metrics: the scope the design names, or reading the monitors.
const metricsRead = "metrics:read|status:read"

// The kinds of metric query, which are the paths of the Prometheus API.
const (
	MetricsQuery      = "query"
	MetricsQueryRange = "query_range"
	MetricsSeries     = "series"
	MetricsLabels     = "labels"
	MetricsValues     = "values"
)

// metricParams are the parameters of each kind that go on to VictoriaMetrics; required names the ones
// a request must have.
var metricParams = map[string]struct{ allowed, required []string }{
	MetricsQuery:      {[]string{"query", "time", "step"}, []string{"query"}},
	MetricsQueryRange: {[]string{"query", "start", "end", "step"}, []string{"query", "start", "end", "step"}},
	MetricsSeries:     {[]string{"match[]", "start", "end", "limit"}, []string{"match[]"}},
	MetricsLabels:     {[]string{"match[]", "start", "end", "limit"}, nil},
	MetricsValues:     {[]string{"match[]", "start", "end", "limit"}, nil},
}

var labelName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,127}$`)

// MetricsError is a metric query that was not answered: Code is the API's error code, Status its HTTP
// status and Type Prometheus' errorType.
type MetricsError struct {
	Status  int
	Code    string
	Type    string
	Message string
}

func (e *MetricsError) Error() string { return e.Message }

func (s *Server) registerMetrics(mux *http.ServeMux) {
	for kind, path := range map[string]string{MetricsQuery: "query", MetricsQueryRange: "query_range", MetricsSeries: "series",
		MetricsLabels: "labels", MetricsValues: "label/{name}/values"} {
		mux.Handle("GET /api/v1/metrics/"+path, s.withPrincipal(metricsRead, func(w http.ResponseWriter, r *http.Request, p store.Principal) {
			body, err := s.QueryMetrics(r.Context(), p, kind, r.PathValue("name"), r.URL.Query())
			if err != nil {
				writeMetricsError(w, err)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, _ = w.Write(body) //nolint:gosec // G705: VictoriaMetrics' answer, checked to be JSON and served as JSON, never HTML (nosniff)
		}))
	}
}

// writeMetricsError answers an error as the API does and as Prometheus' clients read it.
func writeMetricsError(w http.ResponseWriter, err error) {
	var e *MetricsError
	if !errors.As(err, &e) {
		e = &MetricsError{Status: http.StatusBadGateway, Code: "metrics.unavailable", Type: "unavailable", Message: "the metrics could not be queried"}
	}
	writeJSON(w, e.Status, map[string]string{"error": e.Message, "code": e.Code, "status": "error", "errorType": e.Type})
}

// MetricFilters are the selectors that hold p's queries to what it may read, for extra_filters[]: a
// series is read when one of them matches it. none says that p reads nothing, and a nil list with none
// false that it reads everything.
//
// A machine's series carry its name as host, which the gateway sets on what the machine's token writes.
// Who reaches every machine reads every series of a host. Who reads the monitors (status:read) reads
// what is no machine's as well: the series without a host, which are Beacon's own verdicts, and what
// the probe locations measured of the monitors, which carries the location as host and so is told
// apart by its job and by not being a host metric.
func MetricFilters(p store.Principal) (filters []string, none bool) {
	status := p.Has("status:read")
	switch {
	case p.IsAll() && status:
		return nil, false
	case p.IsAll():
		return []string{`{host!=""}`}, false
	}
	var hosts []string
	for _, m := range p.Machines {
		if m != "" && p.Covers(m) {
			hosts = append(hosts, m)
		}
	}
	slices.Sort(hosts)
	if hosts = slices.Compact(hosts); len(hosts) > 0 {
		filters = append(filters, rules.HostFilter(hosts))
	}
	if status {
		filters = append(filters, `{host=""}`, `{job="probe",__name__!~"node_.+|namedprocess_.+"}`)
	}
	return filters, len(filters) == 0
}

// emptyMetrics is the answer of each kind when there is nothing to read.
func emptyMetrics(kind string) []byte {
	switch kind {
	case MetricsQuery:
		return []byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`)
	case MetricsQueryRange:
		return []byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`)
	}
	return []byte(`{"status":"success","data":[]}`)
}

// QueryMetrics answers a metric query of kind for p with the parameters q (name is the label of
// MetricsValues), as VictoriaMetrics answers it: Prometheus' JSON. REST and MCP's query_metrics both
// come through here, so both are narrowed alike.
func (s *Server) QueryMetrics(ctx context.Context, p store.Principal, kind, name string, q url.Values) ([]byte, error) {
	spec, ok := metricParams[kind]
	if !ok {
		return nil, &MetricsError{Status: http.StatusBadRequest, Code: "bad_input", Type: "bad_data", Message: "no such kind of metric query"}
	}
	if !hasScope(p, metricsRead) {
		return nil, &MetricsError{Status: http.StatusForbidden, Code: "auth.scope", Type: "forbidden", Message: ScopeProblem(p, metricsRead)}
	}
	for k := range q {
		if !slices.Contains(spec.allowed, k) {
			return nil, &MetricsError{Status: http.StatusBadRequest, Code: "bad_input", Type: "bad_data",
				Message: "the parameter " + store.CleanText(k, 60, false) + " is not known here; this query takes " + strings.Join(spec.allowed, ", ")}
		}
	}
	up := url.Values{}
	for _, k := range spec.allowed {
		for _, v := range q[k] {
			if len(v) > 16<<10 {
				return nil, &MetricsError{Status: http.StatusBadRequest, Code: "bad_input", Type: "bad_data", Message: k + " is longer than 16 KiB"}
			}
			if v != "" {
				up.Add(k, v)
			}
		}
	}
	for _, k := range spec.required {
		if !up.Has(k) {
			return nil, &MetricsError{Status: http.StatusBadRequest, Code: "bad_input", Type: "bad_data", Message: k + " is required"}
		}
	}
	path := "/api/v1/" + kind
	if kind == MetricsValues {
		if !labelName.MatchString(name) {
			return nil, &MetricsError{Status: http.StatusBadRequest, Code: "bad_input", Type: "bad_data", Message: "not a label's name"}
		}
		path = "/api/v1/label/" + name + "/values"
	}
	filters, none := MetricFilters(p)
	if none {
		return emptyMetrics(kind), nil
	}
	var client *vm.Client
	if s.Metrics != nil {
		client = s.Metrics()
	}
	body, err := client.Raw(ctx, path, up, vm.Opts{Filters: filters})
	var refused *vm.Error
	switch {
	case err == nil:
		if !json.Valid(body) {
			return nil, &MetricsError{Status: http.StatusBadGateway, Code: "metrics.unavailable", Type: "unavailable", Message: "the metrics store answered what is no JSON"}
		}
		return body, nil
	case errors.Is(err, vm.ErrNotConfigured):
		return nil, &MetricsError{Status: http.StatusServiceUnavailable, Code: "metrics.unavailable", Type: "unavailable", Message: err.Error()}
	case errors.Is(err, vm.ErrTooLarge):
		return nil, &MetricsError{Status: http.StatusUnprocessableEntity, Code: "metrics.too_large", Type: "execution", Message: err.Error()}
	case vm.Refused(err) && errors.As(err, &refused):
		return nil, &MetricsError{Status: http.StatusUnprocessableEntity, Code: "metrics.bad_query", Type: "bad_data", Message: store.CleanText(refused.Message, 1000, false)}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return nil, &MetricsError{Status: http.StatusGatewayTimeout, Code: "metrics.unavailable", Type: "timeout", Message: "the query took too long"}
	}
	if s.Log != nil {
		s.Log.Warn("a metric query failed", "kind", kind, "err", err)
	}
	return nil, &MetricsError{Status: http.StatusBadGateway, Code: "metrics.unavailable", Type: "unavailable", Message: "the metrics store could not be reached or failed"}
}

// MetricsStep is the step of a range query that names none: a 60th of the range, and no less than 15
// seconds. start and end are as the Prometheus API takes them; what it cannot read of them gives a minute.
func MetricsStep(start, end string) string {
	at := func(v string) (time.Time, bool) {
		if v == "" || v == "now" {
			return time.Now(), true
		}
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return time.Unix(0, int64(f*float64(time.Second))), true
		}
		t, err := time.Parse(time.RFC3339, v)
		return t, err == nil
	}
	from, ok1 := at(start)
	to, ok2 := at(end)
	if !ok1 || !ok2 || !to.After(from) {
		return "60s"
	}
	return strconv.Itoa(max(int(to.Sub(from).Seconds())/60, 15)) + "s"
}
