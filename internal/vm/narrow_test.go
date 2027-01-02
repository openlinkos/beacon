package vm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestQueryOpts(t *testing.T) {
	var form url.Values
	status, body := 200, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"host":"a"},"value":[1,"2.5"]},{"metric":{"host":"b"},"value":[1,"NaN"]}]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form = r.Form
		if r.Method != http.MethodPost || r.URL.RawQuery != "" {
			t.Errorf("%s %s: a query goes in the body, where its length has no limit", r.Method, r.URL)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := New(srv.URL, nil)
	at := time.Unix(1700000000, 0)
	got, err := c.QueryOpts(context.Background(), "up", at, Opts{Filters: []string{`{host=~"a|b"}`, `{host=""}`}, Fresh: true, NoCache: true})
	if err != nil || len(got) != 2 || got[0].Value != 2.5 || got[0].Labels["host"] != "a" {
		t.Fatalf("%v %v", got, err)
	}
	if form.Get("query") != "up" || form.Get("time") != "1700000000.000" || !slices.Equal(form["extra_filters[]"], []string{`{host=~"a|b"}`, `{host=""}`}) ||
		form.Get("latency_offset") != "1ms" || form.Get("nocache") != "1" {
		t.Errorf("asked %v", form)
	}
	if _, err = c.QueryOpts(context.Background(), "up", time.Time{}, Opts{}); err != nil || form.Has("time") || form.Has("latency_offset") || form.Has("nocache") || form.Has("extra_filters[]") {
		t.Errorf("a plain query asked %v, %v", form, err)
	}

	status, body = 422, `{"status":"error","errorType":"422","error":"cannot parse"}`
	_, err = c.QueryOpts(context.Background(), "sum((", at, Opts{})
	var e *Error
	if !errors.As(err, &e) || e.Status != 422 || e.Message != "cannot parse" || !Refused(err) {
		t.Errorf("a refusal: %v", err)
	}
	status, body = 503, "overloaded"
	if _, err = c.QueryOpts(context.Background(), "up", at, Opts{}); err == nil || Refused(err) || !strings.Contains(err.Error(), "overloaded") {
		t.Errorf("a failure: %v", err)
	}
	status, body = 429, "too many"
	if _, err = c.QueryOpts(context.Background(), "up", at, Opts{}); err == nil || Refused(err) {
		t.Errorf("too many requests is no refusal of the query: %v", err)
	}
	status, body = 200, `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	if _, err = c.QueryOpts(context.Background(), "up[5m]", at, Opts{}); !Refused(err) || !strings.Contains(err.Error(), "instant vector") {
		t.Errorf("a range vector: %v", err)
	}
	var none *Client
	if _, err = none.Raw(context.Background(), "/api/v1/query", nil, Opts{}); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("no client: %v", err)
	}
	srv.Close()
	if _, err = c.QueryOpts(context.Background(), "up", at, Opts{}); err == nil || Refused(err) {
		t.Errorf("a store that is not reached: %v", err)
	}
}
