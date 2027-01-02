package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
)

// query_metrics: a Prometheus query over the metrics Beacon keeps, through api.Server.QueryMetrics, so
// that it is narrowed to the caller's machines as GET /api/v1/metrics/query is.

const (
	maxMetricSeries = 200      // series in one result
	maxMetricPoints = 2000     // points in one result, over all its series
	maxMetricBytes  = 48 << 10 // and its size
)

type metricsIn struct {
	Query string `json:"query" jsonschema:"a PromQL or MetricsQL expression, such as node_load1{host=\"web-1\"}"`
	Time  string `json:"time,omitempty" jsonschema:"for one moment: RFC 3339 or Unix seconds; default now"`
	Start string `json:"start,omitempty" jsonschema:"for a range: its start, RFC 3339 or Unix seconds"`
	End   string `json:"end,omitempty" jsonschema:"the range's end; default now"`
	Step  string `json:"step,omitempty" jsonschema:"the time between a range's points, such as 1m; default a 60th of the range"`
}

type metricSeries struct {
	Metric map[string]string `json:"metric"`
	Value  *[2]any           `json:"value,omitempty"`  // [Unix seconds, "value"], at one moment
	Values [][2]any          `json:"values,omitempty"` // and over a range
}

type metricsOut struct {
	ResultType string         `json:"result_type"` // vector, matrix or scalar
	Series     []metricSeries `json:"series"`
	Scalar     *[2]any        `json:"scalar,omitempty"`
	Total      int            `json:"total"` // the series the query gave
	Truncated  bool           `json:"truncated,omitempty"`
	More       string         `json:"more,omitempty"` // how to get the rest
	Untrusted  any            `json:"untrusted,omitempty"`
}

func addMetricsTool(s *mcp.Server, srv *api.Server) {
	registerTool(s, &mcp.Tool{Name: "query_metrics", Title: "Query metrics", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: t(false)},
		Description: "Evaluate a PromQL query over the metrics of your machines and of the monitors: at one moment, or with start over a range. " +
			"Machine metrics are node_exporter's names with the machine as host. Long answers are cut; aggregate or narrow the query for the rest."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in metricsIn) (*mcp.CallToolResult, metricsOut, error) {
			p, err := caller(ctx)
			if err != nil {
				return nil, metricsOut{}, err
			}
			kind, q := api.MetricsQuery, url.Values{"query": {in.Query}}
			switch {
			case in.Query == "":
				return nil, metricsOut{}, errors.New("query is required")
			case in.Start != "":
				if in.Time != "" {
					return nil, metricsOut{}, errors.New("give time for one moment, or start and end for a range, not both")
				}
				kind = api.MetricsQueryRange
				q.Set("start", in.Start)
				if q.Set("end", in.End); in.End == "" {
					q.Set("end", strconv.FormatInt(time.Now().Unix(), 10))
				}
				if in.Step != "" {
					q.Set("step", in.Step)
				}
			case in.End != "":
				return nil, metricsOut{}, errors.New("a range needs its start")
			default:
				if in.Time != "" {
					q.Set("time", in.Time)
				}
				if in.Step != "" {
					q.Set("step", in.Step)
				}
			}
			if kind == api.MetricsQueryRange && in.Step == "" {
				q.Set("step", api.MetricsStep(in.Start, q.Get("end")))
			}
			body, err := srv.QueryMetrics(ctx, p, kind, "", q)
			if err != nil {
				var e *api.MetricsError
				if errors.As(err, &e) {
					return nil, metricsOut{}, fmt.Errorf("%s (%s)", e.Message, e.Code)
				}
				return nil, metricsOut{}, err
			}
			out, err := cutMetrics(body)
			return nil, out, err
		})
}

// cutMetrics reads VictoriaMetrics' answer and cuts it to what a conversation holds: the first series,
// and of a range the latest points, with what was left out said.
func cutMetrics(body []byte) (metricsOut, error) {
	var said struct {
		Data struct {
			ResultType string          `json:"resultType"`
			Result     json.RawMessage `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &said); err != nil {
		return metricsOut{}, errors.New("the metrics store's answer could not be read")
	}
	out := metricsOut{ResultType: said.Data.ResultType, Series: []metricSeries{}}
	if out.ResultType == "scalar" || out.ResultType == "string" {
		var v [2]any
		if err := json.Unmarshal(said.Data.Result, &v); err != nil {
			return metricsOut{}, errors.New("the metrics store's answer could not be read")
		}
		out.Scalar = &v
		return out, nil
	}
	var series []metricSeries
	if err := json.Unmarshal(said.Data.Result, &series); err != nil {
		return metricsOut{}, errors.New("the metrics store's answer could not be read")
	}
	out.Total = len(series)
	if len(series) > maxMetricSeries {
		series, out.Truncated = series[:maxMetricSeries], true
	}
	points := 0
	for _, s := range series {
		points += len(s.Values)
	}
	pointsCut := false
	if points > maxMetricPoints && len(series) > 0 {
		keep := max(maxMetricPoints/len(series), 1)
		for i := range series {
			if n := len(series[i].Values); n > keep {
				series[i].Values, pointsCut = series[i].Values[n-keep:], true
			}
		}
	}
	out.Series = series
	for len(out.Series) > 1 { // and to its size, which long label sets decide
		b, _ := json.Marshal(out.Series)
		if len(b) <= maxMetricBytes {
			break
		}
		out.Series, out.Truncated = out.Series[:len(out.Series)*maxMetricBytes/len(b)], true
	}
	switch {
	case out.Truncated:
		out.More = fmt.Sprintf("%d of %d series are here: aggregate (sum by, topk) or add label matchers for the rest", len(out.Series), out.Total)
		if pointsCut {
			out.More += "; each has its latest points only: take a larger step or a shorter range"
		}
	case pointsCut:
		out.Truncated, out.More = true, "each series has its latest points only: take a larger step or a shorter range"
	}
	if len(out.Series) > 0 {
		out.Untrusted = bridge.UntrustedFields("series.metric")
	}
	return out, nil
}
