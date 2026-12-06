package vm

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query" || r.URL.Query().Get("query") != `probe_success{service="git"}` {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[
			{"metric":{"location":"us-los-angeles"},"value":[1793080000,"1"]},
			{"metric":{"location":"cn-shanghai-bgp"},"value":[1793080000,"0"]},
			{"metric":{"location":"x"},"value":[1793080000,"NaNx"]}]}}`))
	}))
	defer srv.Close()
	got, err := New(srv.URL, nil).Query(context.Background(), `probe_success{service="git"}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Labels["location"] != "us-los-angeles" || got[0].Value != 1 || got[1].Value != 0 {
		t.Fatalf("%+v", got)
	}
	if _, err := New(srv.URL, nil).Query(context.Background(), "up"); err == nil {
		t.Error("a 400 should be an error")
	}
	var c *Client
	if s, err := c.Query(context.Background(), "up"); s != nil || err != nil {
		t.Error("a nil client queries nothing")
	}
}

func TestImport(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/import/prometheus" {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	text := "beacon_monitor_up{monitor=\"backup\"} 1 1793080000000\n"
	if err := New(srv.URL, nil).Import(context.Background(), []byte(text)); err != nil || got != text {
		t.Fatalf("import: %q %v", got, err)
	}
	if err := New(srv.URL+"/nowhere", nil).Import(context.Background(), []byte(text)); err == nil {
		t.Error("a 400 should be an error")
	}
	var c *Client
	if err := c.Import(context.Background(), []byte(text)); err != nil {
		t.Error("a nil client writes nothing")
	}
}
