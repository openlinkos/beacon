package ctl

import (
	"context"
	"errors"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

func TestHandler(t *testing.T) {
	st, _ := quick.Store(t)
	srv := httptest.NewServer(Handler(st, nil, nil))
	defer srv.Close()
	c := newClient(func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(srv.URL, "http://"))
	})
	ctx := context.Background()

	out, err := c.CreateToken(ctx, TokenRequest{Name: "claude-code", Scopes: []string{"status:read"}, TTL: "30d"})
	if err != nil || !strings.HasPrefix(out.Secret, store.TokenPrefix) || time.Until(out.Token.Expires) < 29*24*time.Hour {
		t.Fatalf("CreateToken: %+v %v", out, err)
	}
	if _, err := c.CreateToken(ctx, TokenRequest{Name: "x", Scopes: []string{"root"}, TTL: "1h"}); err == nil || !strings.Contains(err.Error(), "unknown scope") {
		t.Errorf("bad scope: %v", err)
	}
	if _, err := c.CreateToken(ctx, TokenRequest{Name: "x", Scopes: []string{"status:read"}, TTL: "soon"}); err == nil {
		t.Error("bad ttl accepted")
	}
	list, err := c.Tokens(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "claude-code" || !strings.HasPrefix(list[0].CreatedBy, "cli:") {
		t.Fatalf("Tokens: %+v %v", list, err)
	}
	if err := c.RevokeToken(ctx, "claude-code"); err != nil {
		t.Fatal(err)
	}
	if err := c.RevokeToken(ctx, "claude-code"); err == nil {
		t.Error("revoking twice should fail")
	}

	if n := len(st.AuditLog(10)); n != 2 {
		t.Errorf("audit entries: %d", n)
	}
}

func TestParseTTL(t *testing.T) {
	if d, err := ParseTTL("365d"); err != nil || d != 365*24*time.Hour {
		t.Errorf("365d: %v %v", d, err)
	}
	if d, err := ParseTTL("90m"); err != nil || d != 90*time.Minute {
		t.Errorf("90m: %v %v", d, err)
	}
	if d, err := ParseTTL("never"); err != nil || d != store.NoEnd {
		t.Errorf("never: %v %v", d, err)
	}
	for _, bad := range []string{"d", "-1d", "x", "-1ns", "-1h"} { // -1ns is what NoEnd is
		if _, err := ParseTTL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestEnroll(t *testing.T) {
	st, _ := quick.Store(t)
	active := func(loc string) error {
		if loc != "edge-a-us1" {
			return errors.New("location " + loc + " is not active")
		}
		return nil
	}
	srv := httptest.NewServer(Handler(st, active, nil))
	defer srv.Close()
	c := newClient(func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(srv.URL, "http://"))
	})
	ctx := context.Background()

	out, err := c.Enroll(ctx, EnrollRequest{Kind: "probe", Subject: "edge-a-us1"})
	if err != nil || out.Token.Name != "probe-edge-a-us1" || out.Token.Subject != "edge-a-us1" || !out.Token.Has("probe:write") {
		t.Fatalf("Enroll: %+v %v", out, err)
	}
	if _, err := c.Enroll(ctx, EnrollRequest{Kind: "probe", Subject: "edge-a-us1"}); err == nil || !strings.Contains(err.Error(), "-rotate") {
		t.Fatalf("enrolling twice must ask for -rotate: %v", err)
	}
	again, err := c.Enroll(ctx, EnrollRequest{Kind: "probe", Subject: "edge-a-us1", Rotate: true})
	if err != nil || again.Secret == out.Secret {
		t.Fatalf("rotate: %+v %v", again, err)
	}
	if _, ok := st.VerifyToken(out.Secret); ok {
		t.Error("the old token must stop working after a rotation")
	}
	if !st.Issued(out.Secret) { // retired: a machine still sending it is not guessing (store.Issued)
		t.Error("the rotated-out token no longer counts as one Beacon issued")
	}
	if _, err := c.Enroll(ctx, EnrollRequest{Kind: "probe", Subject: "cdn-gone"}); err == nil || !strings.Contains(err.Error(), "not active") {
		t.Errorf("an unknown or expired location: %v", err)
	}
	if _, err := c.Enroll(ctx, EnrollRequest{Kind: "robot", Subject: "x"}); err == nil {
		t.Error("unknown kind accepted")
	}
	h, err := c.Enroll(ctx, EnrollRequest{Kind: "host", Subject: "worker-us"})
	if err != nil || !h.Token.Has("host:write") {
		t.Fatalf("host: %+v %v", h, err)
	}
	list, _ := c.Tokens(ctx)
	if len(list) != 2 || list[0].Subject == "" {
		t.Fatalf("tokens %+v", list)
	}
}
