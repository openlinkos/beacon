package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestVaultFileSendREST(t *testing.T) {
	t.Parallel()
	srv, _, agent, v := vaultServerWith(t)
	v.SetSendFileMax(1 << 10)
	blob := bytes.Repeat([]byte{9}, 600)
	meta := `"ciphertext":"` + strings.Repeat("A", 40) + `","iv":"AAAAAAAAAAAAAAAA"`
	code, out := vaultDo(t, srv, "bob", "POST", "/api/v1/vault/sends", `{"type":"file","file_size":`+strconv.Itoa(len(blob))+`,`+meta+`,"password":"pw-1"}`)
	if code != http.StatusCreated || out["type"] != "file" || out["available"] != false {
		t.Fatalf("a file Send: %d %v", code, out)
	}
	id := out["id"].(string)
	code, out = vaultDo(t, srv, "bob", "POST", "/api/v1/vault/sends", `{"type":"file","file_size":2000,`+meta+`}`)
	if code != http.StatusRequestEntityTooLarge || out["code"] != "send.file_too_large" {
		t.Fatalf("too large: %d %v", code, out)
	}
	put := func(who string, body []byte) (int, map[string]any) {
		req, _ := http.NewRequest("PUT", srv.URL+"/api/v1/vault/sends/"+id+"/file", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/octet-stream")
		if strings.HasPrefix(who, "lbt_") {
			req.Header.Set("Authorization", "Bearer "+who)
		} else {
			req.Header.Set("X-Test-Person", who)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		m := map[string]any{}
		_ = json.NewDecoder(res.Body).Decode(&m)
		return res.StatusCode, m
	}
	if code, out := put("bob", bytes.Repeat([]byte{1}, 2000)); code != http.StatusRequestEntityTooLarge || out["code"] != "send.file_too_large" {
		t.Fatalf("an upload above the limit: %d %v", code, out)
	}
	if code, out := put(agent, blob); code != http.StatusForbidden || out["code"] != "auth.person_required" {
		t.Fatalf("an agent's upload: %d %v", code, out)
	}
	if code, out := put("alice", blob); code != http.StatusNotFound {
		t.Fatalf("alice's upload: %d %v", code, out)
	}
	if code, out := put("bob", blob); code != http.StatusOK || out["file_uploaded"] != true || out["available"] != true {
		t.Fatalf("the upload: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "", "POST", "/api/v1/vault/sends/"+id+"/access", `{"password":"pw-1"}`)
	if code != http.StatusOK || out["type"] != "file" || out["file_size"] != float64(len(blob)) || out["views_left"] != nil {
		t.Fatalf("access: %d %v", code, out)
	}
	download := func(body string) (*http.Response, []byte) {
		res, err := http.Post(srv.URL+"/api/v1/vault/sends/"+id+"/access/file", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		b, _ := io.ReadAll(res.Body)
		return res, b
	}
	if res, b := download(`{"password":"nope"}`); res.StatusCode != http.StatusForbidden || !strings.Contains(string(b), "send.password_wrong") {
		t.Fatalf("a wrong password: %d %s", res.StatusCode, b)
	}
	res, b := download(`{"password":"pw-1"}`)
	if res.StatusCode != http.StatusOK || !bytes.Equal(b, blob) || res.Header.Get("Content-Type") != "application/octet-stream" ||
		res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("the download: %d %v", res.StatusCode, res.Header)
	}
	code, out = vaultDo(t, srv, "bob", "GET", "/api/v1/vault/sends", "")
	if list, _ := out["sends"].([]any); code != http.StatusOK || len(list) != 1 || list[0].(map[string]any)["views"] != float64(1) {
		t.Fatalf("the list: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "bob", "GET", "/api/v1/vault", "")
	if code != http.StatusOK || out["send_file_max_bytes"] != float64(1<<10) {
		t.Fatalf("status: %d %v", code, out)
	}
}
