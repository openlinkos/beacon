package api

import "testing"

// A monitor made without them warns before its certificate or its domain expires, and tells of a job's first
// missed push; one kept from before, a change to it and a copy of it go on as they did.
func TestMonitorDefaults(t *testing.T) {
	t.Parallel()
	e, c, _ := setupMonitors(t)
	write := e.Token(t, "claude-code", "status:read", "config:write")
	saved := func(code, want int, out map[string]any) map[string]any {
		t.Helper()
		if code != want {
			t.Fatalf("%d %v", code, out)
		}
		return out["monitor"].(map[string]any)
	}
	for body, want := range map[string]any{
		`{"name": "Domain", "type": "rdap", "target": "example.com", "interval": 3600}`:                                    30.0,
		`{"name": "Domain off", "type": "rdap", "target": "example.com", "interval": 3600, "cert_expiry_days": 0}`:         0.0,
		`{"name": "Site", "type": "http", "target": "https://example.com/"}`:                                               14.0,
		`{"name": "Site off", "type": "http", "target": "https://example.com/", "cert_expiry_days": 0}`:                    0.0,
		`{"name": "Site early", "type": "http", "target": "https://example.com/", "cert_expiry_days": 40}`:                 40.0,
		`{"name": "Plain", "type": "http", "target": "http://example.com/"}`:                                               nil,
		`{"name": "Database", "type": "postgres", "target": "db.example.com", "postgres": {"tls": true}}`:                  14.0,
		`{"name": "Host", "type": "ping", "target": "example.com"}`:                                                        nil,
		`{"name": "Backup", "type": "push", "interval": 86400}`:                                                            nil,
		`{"name": "Backup with patience", "type": "push", "interval": 86400, "retries": 2, "description": "Two may miss"}`: nil,
	} {
		code, out := c.do("POST", "/api/v1/monitors", write, body)
		m := saved(code, 201, out)
		if m["cert_expiry_days"] != want {
			t.Errorf("%s: warns %v days ahead, want %v", body, m["cert_expiry_days"], want)
		}
		if m["type"] == "push" && m["retries"] != map[bool]any{true: 2.0, false: 0.0}[m["description"] != nil] {
			t.Errorf("%s: %v retries", body, m["retries"])
		}
	}

	code, out := c.do("POST", "/api/v1/monitors", write, `{"id": "kept", "type": "http", "target": "https://example.com/"}`)
	saved(code, 201, out)
	code, out = c.do("PATCH", "/api/v1/monitors/kept", write, `{"cert_expiry_days": null}`) // as an earlier version left it
	saved(code, 200, out)
	code, out = c.do("PATCH", "/api/v1/monitors/kept", write, `{"name": "Renamed"}`)
	if m := saved(code, 200, out); m["cert_expiry_days"] != nil {
		t.Errorf("a new name turned the warning on: %v", m["cert_expiry_days"])
	}
	code, out = c.do("POST", "/api/v1/monitors/kept/clone", write, `{"id": "copy"}`)
	if m := saved(code, 201, out); m["cert_expiry_days"] != nil {
		t.Errorf("a copy warns where the original does not: %v", m["cert_expiry_days"])
	}
	code, out = c.do("PATCH", "/api/v1/monitors/site", write, `{"cert_expiry_days": 0}`)
	if m := saved(code, 200, out); m["cert_expiry_days"] != 0.0 {
		t.Errorf("turned off: %v", m["cert_expiry_days"])
	}
}
