package api

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/vault"
)

func vaultRaw(t *testing.T, srv string, who, method, path string, body io.Reader, header http.Header) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, srv+path, body)
	for k, v := range header {
		req.Header[k] = v
	}
	if strings.HasPrefix(who, "lbt_") {
		req.Header.Set("Authorization", "Bearer "+who)
	} else if who != "" {
		req.Header.Set("X-Test-Person", who)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	return res, raw
}

func TestVaultAttachmentsREST(t *testing.T) {
	t.Parallel()
	srv, _, agent, v := vaultServerWith(t)
	code, item := vaultDo(t, srv, "alice", "POST", "/api/v1/vault/items", `{"type":"note","name":"Runbook","notes":"see the files"}`)
	if code != http.StatusCreated {
		t.Fatal(code, item)
	}
	base := "/api/v1/vault/items/" + item["id"].(string) + "/attachments"
	data := bytes.Repeat([]byte("beacon "), 20000) // 140 KB, three chunks
	name := "\u8fd0\u7ef4 \u624b\u518c.pdf"        // a name outside ASCII
	res, raw := vaultRaw(t, srv.URL, "alice", "POST", base+"?name="+url.QueryEscape(name), bytes.NewReader(data),
		http.Header{"Content-Type": {"application/octet-stream"}})
	if res.StatusCode != http.StatusCreated || !strings.Contains(string(raw), `"size": 140000`) {
		t.Fatalf("upload: %d %s", res.StatusCode, raw)
	}
	_, list := vaultDo(t, srv, "alice", "GET", base, "")
	as, _ := list["attachments"].([]any)
	if len(as) != 1 {
		t.Fatalf("list: %v", list)
	}
	id := as[0].(map[string]any)["id"].(string)
	res, raw = vaultRaw(t, srv.URL, "alice", "POST", base+"/"+id+"/download", nil, nil)
	if res.StatusCode != http.StatusOK || !bytes.Equal(raw, data) || res.Header.Get("Cache-Control") != "no-store" ||
		!strings.Contains(res.Header.Get("Content-Disposition"), "attachment; filename*=utf-8''%E8%BF%90%E7%BB%B4%20%E6%89%8B%E5%86%8C.pdf") {
		t.Fatalf("download: %d %v %d bytes", res.StatusCode, res.Header, len(raw))
	}

	// No name, too large, someone else's item, an agent.
	if code, out := vaultDo(t, srv, "alice", "POST", base, ""); code != http.StatusBadRequest || out["code"] != "bad_input" {
		t.Fatal(code, out)
	}
	v.SetAttachmentLimits(1000, 0)
	res, raw = vaultRaw(t, srv.URL, "alice", "POST", base+"?name=big.bin", bytes.NewReader(make([]byte, 1001)), nil)
	if res.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(string(raw), "vault.attachment_too_large") {
		t.Fatalf("too large: %d %s", res.StatusCode, raw)
	}
	v.SetAttachmentLimits(0, 0)
	if code, out := vaultDo(t, srv, "bob", "GET", base, ""); code != http.StatusNotFound || out["code"] != "vault.not_found" {
		t.Fatal(code, out)
	}
	if code, out := vaultDo(t, srv, agent, "POST", base+"/"+id+"/download", ""); code != http.StatusNotFound || out["code"] != "vault.not_found" {
		t.Fatal(code, out)
	}
	if code, out := vaultDo(t, srv, "alice", "DELETE", base+"/"+id, ""); code != http.StatusNoContent {
		t.Fatal(code, out)
	}
	if code, out := vaultDo(t, srv, "alice", "POST", base+"/"+id+"/download", ""); code != http.StatusNotFound {
		t.Fatal(code, out)
	}
}

func TestVaultEmergencyAccessREST(t *testing.T) {
	t.Parallel()
	srv, _, agent := vaultServer(t)
	code, item := vaultDo(t, srv, "alice", "POST", "/api/v1/vault/items", `{"type":"login","name":"Registrar","login":{"username":"alice","password":"Domain-Pass-77"}}`)
	if code != http.StatusCreated {
		t.Fatal(code, item)
	}
	code, r := vaultDo(t, srv, "alice", "POST", "/api/v1/vault/emergency-access", `{"grantee":"bob","level":"takeover","wait_days":1}`)
	if code != http.StatusCreated || r["status"] != "invited" || r["valid"] != true {
		t.Fatal(code, r)
	}
	base := "/api/v1/vault/emergency-access/" + r["id"].(string)
	_, lists := vaultDo(t, srv, "bob", "GET", "/api/v1/vault/emergency-access", "")
	if d, _ := lists["designated"].([]any); len(d) != 1 || lists["all"] != nil {
		t.Fatalf("bob's lists: %v", lists)
	}
	_, lists = vaultDo(t, srv, "alice", "GET", "/api/v1/vault/emergency-access", "")
	if a, _ := lists["all"].([]any); len(a) != 1 {
		t.Fatalf("an owner sees all: %v", lists)
	}
	if code, out := vaultDo(t, srv, "bob", "POST", base+"/request", ""); code != http.StatusConflict || out["code"] != "vault.emergency_state" {
		t.Fatal(code, out)
	}
	for _, step := range []struct{ who, path, status string }{
		{"bob", "/accept", "accepted"}, {"bob", "/request", "requested"}, {"alice", "/approve", "approved"},
	} {
		if code, out := vaultDo(t, srv, step.who, "POST", base+step.path, ""); code != http.StatusOK || out["status"] != step.status {
			t.Fatalf("%s: %d %v", step.path, code, out)
		}
	}
	_, items := vaultDo(t, srv, "bob", "GET", base+"/items", "")
	if l, _ := items["items"].([]any); len(l) != 1 || l[0].(map[string]any)["permission"] != "view" {
		t.Fatalf("items: %v", items)
	}
	if code, out := vaultDo(t, srv, "bob", "POST", base+"/takeover", `{"password":"password-of-bob"}`); code != http.StatusOK || out["items"] != float64(1) {
		t.Fatal(code, out)
	}
	if code, got := vaultDo(t, srv, "bob", "GET", "/api/v1/vault/items/"+item["id"].(string), ""); code != http.StatusOK || got["owner"] != "bob" {
		t.Fatal(code, got)
	}
	if code, out := vaultDo(t, srv, "alice", "POST", base+"/reject", ""); code != http.StatusOK || out["status"] != "accepted" {
		t.Fatal(code, out)
	}
	if code, out := vaultDo(t, srv, agent, "GET", "/api/v1/vault/emergency-access", ""); code != http.StatusForbidden || out["code"] != "auth.person_required" {
		t.Fatal(code, out)
	}
	if code, _ := vaultDo(t, srv, "bob", "DELETE", base, ""); code != http.StatusNoContent {
		t.Fatal(code)
	}
}

func TestVaultForwardedAliasREST(t *testing.T) {
	t.Parallel()
	srv, _, agent, _ := vaultServerWith(t)
	alias := `{"type": "username", "username_type": "forwarded", "forwarder": "simplelogin", "website": "https://shop.example.com"}`
	if code, out := vaultDo(t, srv, "alice", "POST", "/api/v1/vault/generate", alias); code != http.StatusBadRequest || out["code"] != "bad_input" {
		t.Fatalf("without a token: %d %v", code, out)
	}
	if code, out := vaultDo(t, srv, agent, "POST", "/api/v1/vault/generate", alias); code != http.StatusForbidden || out["code"] != "auth.person_required" {
		t.Fatalf("an agent: %d %v", code, out)
	}
	const token = "sl-token-0123456789"
	code, out := vaultDo(t, srv, "alice", "PATCH", "/api/v1/vault/preferences", `{"forwarders": {"simplelogin": {"token": "`+token+`"}}}`)
	if code != http.StatusOK {
		t.Fatal(code, out)
	}
	res, raw := vaultRaw(t, srv.URL, "alice", "GET", "/api/v1/vault/preferences", nil, nil)
	if res.StatusCode != http.StatusOK || strings.Contains(string(raw), token) || !strings.Contains(string(raw), `"service": "simplelogin"`) ||
		!strings.Contains(string(raw), `"token_set": true`) {
		t.Fatalf("preferences: %d %s", res.StatusCode, raw)
	}
	if code, out := vaultDo(t, srv, "alice", "PATCH", "/api/v1/vault/preferences", `{"forwarders": {"simplelogin": null}}`); code != http.StatusOK ||
		strings.Contains(fmt.Sprint(out), "token_set:true") {
		t.Fatalf("removed: %d %v", code, out)
	}
	// a service's refusal is a bad gateway, saying what it said
	rec := httptest.NewRecorder()
	vaultError(rec, fmt.Errorf("SimpleLogin refused the API token: %w", vault.ErrForwarder))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), `"vault.forwarder"`) {
		t.Fatalf("refusal: %d %s", rec.Code, rec.Body)
	}
}
