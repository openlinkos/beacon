package api

import (
	"net/http"
	"testing"

	"github.com/openlinkos/beacon/internal/testutil"
)

// Several alerts at once through REST: what came of each, who has the ones left out, and nothing for a
// reader or for an action there is not.
func TestSeveralAlertsByREST(t *testing.T) {
	t.Parallel()
	e, c, _, _ := signInEnv(t)
	write, read := e.Token(t, "ci", "status:read", "alerts:write"), e.Token(t, "reader", "status:read")
	id := testutil.GroupID()
	const path = "/api/v1/alerts/bulk"
	first := func(out map[string]any) map[string]any {
		t.Helper()
		rs, _ := out["results"].([]any)
		if len(rs) == 0 {
			t.Fatalf("no results: %v", out)
		}
		r, _ := rs[0].(map[string]any)
		return r
	}
	if code, _ := c.do(http.MethodPost, path, read, `{"action": "ack", "ids": ["`+id+`"]}`); code != 403 {
		t.Fatalf("a reader: %d", code)
	}
	code, out := c.do(http.MethodPost, path, write, `{"action": "ack", "ids": ["`+id+`", "0123456789ab"], "note": "on it"}`)
	if r := first(out); code != 200 || r["ok"] != true || r["title"] == "" || len(out["results"].([]any)) != 2 || out["results"].([]any)[1].(map[string]any)["code"] != "alert.not_found" {
		t.Fatalf("acknowledging: %d %v", code, out)
	}
	code, out = c.do(http.MethodPost, path, write, `{"action": "ack", "ids": ["`+id+`"]}`)
	if r := first(out); code != 200 || r["ok"] != false || r["code"] != "alert.acknowledged" || r["by"] != "ci" {
		t.Fatalf("acknowledging again: %d %v", code, out)
	}
	code, out = c.do(http.MethodPost, path, write, `{"action": "silence", "ids": ["`+id+`"], "duration": "1h", "comment": "deploying"}`)
	if r := first(out); code != 200 || r["ok"] != true {
		t.Fatalf("silencing: %d %v", code, out)
	}
	code, out = c.do(http.MethodPost, "/api/v1/alerts/"+id+"/silence", write, `{"duration": "resolved", "comment": "deploying"}`)
	if s, _ := out["silence"].(map[string]any); code != 201 || s["until_resolved"] != true {
		t.Fatalf("silencing until resolved: %d %v", code, out)
	}
	code, out = c.do(http.MethodPost, path, write, `{"action": "silence", "ids": ["`+id+`"], "duration": "resolved", "comment": "deploying"}`)
	if r := first(out); code != 200 || r["ok"] != true {
		t.Fatalf("silencing several until resolved: %d %v", code, out)
	}
	for _, body := range []string{`{"action": "silence", "ids": ["` + id + `"], "comment": "why"}`, `{"action": "silence", "ids": ["` + id + `"], "duration": "1h"}`,
		`{"action": "note", "ids": ["` + id + `"]}`, `{"action": "ack", "ids": []}`, `{"action": "ack"}`} {
		if code, out := c.do(http.MethodPost, path, write, body); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
	if code, out := c.do(http.MethodGet, "/api/v1/alerts?machine=nowhere", read, ""); code != 200 || len(out["alerts"].([]any)) != 0 {
		t.Errorf("alerts of a machine that is not there: %d %v", code, out)
	}
}
