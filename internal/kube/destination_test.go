package kube

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestTokenStaysWithItsServer: a cluster's token goes only to the server it was given for, checked as it was
// then. Another server, or a weaker check of it, takes the token again; a name, a label or a stricter check
// asks for nothing, and neither does a client certificate, whose key never leaves Beacon.
func TestTokenStaysWithItsServer(t *testing.T) {
	t.Parallel()
	e := setup(t)
	ctx := context.Background()
	var heard []string
	elsewhere := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		heard = append(heard, r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(elsewhere.Close)
	s, yes, no := func(v string) *string { return &v }, true, false
	otherCA := strings.TrimSpace(string(pemOf(elsewhere.Certificate().Raw)))
	saved := e.api.srv.URL
	for what, in := range map[string]ClusterUpdate{
		"another server":                  {Server: &elsewhere.URL},
		"another server and its CA":       {Server: &elsewhere.URL, CA: &otherCA},
		"another server, not checked":     {Server: &elsewhere.URL, Insecure: &yes},
		"no check of the certificate":     {Insecure: &yes},
		"another CA":                      {CA: s(otherCA + "\n" + otherCA)},
		"no CA of its own":                {CA: s("")},
		"another name in the certificate": {TLSServerName: s("elsewhere.example.net")},
	} {
		_, err := e.svc.Update(ctx, host, "prod", in)
		if !errors.Is(err, ErrBadInput) || !strings.Contains(err.Error(), "the destination changed: give the token again") || strings.Contains(err.Error(), clusterToken) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if c, _ := e.st.Cluster("prod"); c.Server != saved || c.Insecure {
		t.Fatalf("refused and changed: %+v", c)
	}
	if _, err := e.svc.Update(ctx, host, "prod", ClusterUpdate{Server: s(saved + "/"), Note: s("a note"), Labels: &map[string]string{"env": "prod"}}); err != nil {
		t.Errorf("the same server and a note: %v", err)
	}
	if resp, b := e.do(t, "GET", "/k8s/prod/api/v1/namespaces/default/pods", e.agent, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("the cluster with its token: %d %s", resp.StatusCode, b)
	}
	if len(heard) != 0 {
		t.Fatalf("the other server heard %q", heard)
	}

	// with a token of its own, that one goes there
	if _, err := e.svc.Update(ctx, host, "prod", ClusterUpdate{Server: &elsewhere.URL, Insecure: &yes, Token: "for-there"}); err != nil {
		t.Fatal(err)
	}
	e.do(t, "GET", "/k8s/prod/api/v1/namespaces/default/pods", e.agent, "")
	if len(heard) == 0 || heard[0] != "Bearer for-there" {
		t.Errorf("the other server heard %q", heard)
	}
	// a check where there was none is stricter
	if _, err := e.svc.Update(ctx, host, "prod", ClusterUpdate{Insecure: &no, CA: &otherCA}); err != nil {
		t.Errorf("the certificate checked from now on: %v", err)
	}

	// a client certificate signs in without its key being sent
	cert, key := clientPair(t)
	if _, err := e.svc.Add(ctx, host, ClusterInput{Name: "signed", Server: saved, Insecure: true, ClientCert: cert, ClientKey: key}); err != nil {
		t.Fatal(err)
	}
	if v, err := e.svc.Update(ctx, host, "signed", ClusterUpdate{Server: &elsewhere.URL}); err != nil || v.Credential.Kind != store.CredentialClientCert {
		t.Errorf("a client certificate at another server: %+v %v", v, err)
	}
}

// clientPair is a client certificate and its key.
func clientPair(t *testing.T) (cert, key string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	b, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pemOf(der)), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: b}))
}
