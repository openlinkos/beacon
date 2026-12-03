package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The grpc prober against a fake health service on net/http's HTTP/2, over TLS and in clear text
// (h2c): it succeeds, and fails with the reason it should for each way a server can fail.

// fakeHealth answers Health/Check by the service asked about.
func fakeHealth(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 || r.Method != http.MethodPost || r.URL.Path != grpcHealthPath ||
			r.Header.Get("Content-Type") != "application/grpc" || r.Header.Get("Te") != "trailers" || r.Header.Get("Grpc-Timeout") == "" {
			t.Errorf("not a gRPC call: %s %s %s %v", r.Proto, r.Method, r.URL.Path, r.Header)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		b, _ := io.ReadAll(r.Body)
		msg, err := grpcUnframe(b)
		if err != nil {
			t.Errorf("the request's frame: %v", err)
			return
		}
		service := ""
		if len(msg) > 0 {
			if msg[0] != 1<<3|2 || int(msg[1]) != len(msg)-2 {
				t.Errorf("the request's message: %x", msg)
			}
			service = string(msg[2:])
		}
		answer := func(status byte, extra ...byte) {
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status, Grpc-Message")
			// an unknown field before the status, which a reader skips
			_, _ = w.Write(grpcFrame(append([]byte{2<<3 | 2, 2, 'h', 'i', 1 << 3, status}, extra...)))
			w.Header().Set("Grpc-Status", "0")
		}
		failWith := func(code, message string) { // a trailers-only answer
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Grpc-Status", code)
			w.Header().Set("Grpc-Message", message)
			w.WriteHeader(http.StatusOK)
		}
		switch service {
		case "", "shop.Orders":
			answer(1)
		case "down":
			answer(2)
		case "unknown-status":
			answer(3)
		case "missing":
			failWith("5", "unknown%20service%20missing")
		case "nohealth":
			failWith("12", "")
		case "meta":
			if r.Header.Get("X-Tenant") != "blue" {
				failWith("16", "who are you")
				return
			}
			answer(1)
		case "slow":
			<-r.Context().Done()
		case "badframe":
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status")
			_, _ = w.Write([]byte{0, 0, 0, 0, 9, 1 << 3, 1})
			w.Header().Set("Grpc-Status", "0")
		case "compressed":
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status")
			f := grpcFrame([]byte{1 << 3, 1})
			f[0] = 1
			_, _ = w.Write(f)
			w.Header().Set("Grpc-Status", "0")
		case "nostatus":
			w.Header().Set("Content-Type", "application/grpc")
			_, _ = w.Write(grpcFrame([]byte{1 << 3, 1}))
		case "badmessage":
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Set("Trailer", "Grpc-Status")
			_, _ = w.Write(grpcFrame([]byte{1 << 3}))
			w.Header().Set("Grpc-Status", "0")
		case "html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<html></html>")
		case "proxy":
			w.WriteHeader(http.StatusBadGateway)
		default:
			t.Errorf("unexpected service %q", service)
		}
	}
}

// grpcTLS is the fake over TLS with HTTP/2, and a prober that trusts it.
func grpcTLS(t *testing.T) (string, *Prober) {
	t.Helper()
	srv := httptest.NewUnstartedServer(fakeHealth(t))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return srv.Listener.Addr().String(), &Prober{RootCAs: pool, UserAgent: "beacon-probe/test"}
}

// grpcH2C is the fake in clear text, HTTP/2 with prior knowledge.
func grpcH2C(t *testing.T, h http.Handler) string {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.Config.Protocols = new(http.Protocols)
	srv.Config.Protocols.SetHTTP1(true)
	srv.Config.Protocols.SetUnencryptedHTTP2(true)
	srv.Start()
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func grpcModule(tls bool, service string) Module {
	return Module{Prober: "grpc", GRPC: GRPCModule{ServiceTLS: ServiceTLS{TLS: tls}, Service: service}}
}

func TestGRPC(t *testing.T) {
	addr, p := grpcTLS(t)
	plain := grpcH2C(t, fakeHealth(t))

	r := runService(t, p, grpcModule(true, ""), addr)
	wantReason(t, "the server over TLS", r, "")
	if !hasCertExpiry(r) || !hasSample(r, "probe_grpc_healthcheck_response", `serving_status="SERVING"`, 1) || !hasSample(r, "probe_grpc_status_code", "", 0) {
		t.Errorf("samples: %+v", r.Samples)
	}
	wantReason(t, "a service in clear text", runService(t, p, grpcModule(false, "shop.Orders"), plain), "")
	meta := grpcModule(false, "meta")
	meta.GRPC.Metadata = map[string]string{"x-tenant": "blue"}
	wantReason(t, "metadata", runService(t, p, meta, plain), "")
	wantReason(t, "without the metadata", runService(t, p, grpcModule(false, "meta"), plain), "grpc_unauthenticated")

	for service, reason := range map[string]string{
		"down":           ReasonNotServing,
		"unknown-status": ReasonNotServing,
		"missing":        "grpc_not_found",
		"nohealth":       "grpc_unimplemented",
		"badframe":       ReasonProtocol,
		"compressed":     ReasonProtocol,
		"nostatus":       ReasonProtocol,
		"badmessage":     ReasonProtocol,
		"html":           ReasonProtocol,
		"proxy":          "grpc_unavailable",
	} {
		r := runService(t, p, grpcModule(false, service), plain)
		wantReason(t, service, r, reason)
		if service == "missing" && r.Detail != "NOT_FOUND: unknown service missing" {
			t.Errorf("the status and its message: %q", r.Detail)
		}
		if service == "proxy" && !hasSample(r, "probe_http_status_code", "", 502) {
			t.Errorf("an HTTP status: %+v", r.Samples)
		}
		if service == "down" && !hasSample(r, "probe_grpc_healthcheck_response", `serving_status="NOT_SERVING"`, 1) {
			t.Errorf("the serving status: %+v", r.Samples)
		}
	}

	slow := grpcModule(false, "slow")
	slow.Timeout = Duration(300 * time.Millisecond)
	wantReason(t, "a server that does not answer", runService(t, p, slow, plain), ReasonTimeout)

	// the certificate: untrusted fails, unless the module says any will do
	wantReason(t, "an untrusted certificate", runService(t, &Prober{}, grpcModule(true, ""), addr), ReasonTLS)
	anyCert := grpcModule(true, "")
	anyCert.GRPC.TLSConfig = &TLSConfig{InsecureSkipVerify: true}
	wantReason(t, "any certificate", runService(t, &Prober{}, anyCert, addr), "")

	// what is not gRPC over HTTP/2: TLS asked of a clear-text server, HTTP/1 only (refusing HTTP/2 in
	// TLS, or offering no protocol there), nothing listening
	wantReason(t, "TLS asked of h2c", runService(t, p, grpcModule(true, ""), plain), ReasonTLS)
	web := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "a web page") })
	h1 := httptest.NewTLSServer(web)
	t.Cleanup(h1.Close)
	pool := x509.NewCertPool()
	pool.AddCert(h1.Certificate())
	h1p := &Prober{RootCAs: pool}
	wantReason(t, "HTTP/1 over TLS", runService(t, h1p, grpcModule(true, ""), h1.Listener.Addr().String()), ReasonProtocol)
	noALPN, err := tls.Listen("tcp4", "127.0.0.1:0", &tls.Config{Certificates: h1.TLS.Certificates, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = noALPN.Close() })
	go func() { _ = http.Serve(noALPN, web) }()
	wantReason(t, "HTTP/1 over TLS without ALPN", runService(t, h1p, grpcModule(true, ""), noALPN.Addr().String()), ReasonProtocol)
	h1plain := httptest.NewServer(web)
	t.Cleanup(h1plain.Close)
	wantReason(t, "HTTP/1 in clear text", runService(t, p, grpcModule(false, ""), h1plain.Listener.Addr().String()), ReasonProtocol)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().String()
	_ = ln.Close()
	wantReason(t, "a closed port", runService(t, p, grpcModule(false, ""), closed), ReasonConnect)
	wantReason(t, "no port", runService(t, p, grpcModule(false, ""), "127.0.0.1"), ReasonConfig)
	silent := serveFake(t, func(c net.Conn) { _, _ = io.Copy(io.Discard, c) })
	wantReason(t, "a server that says nothing", runService(t, p, slow, silent), ReasonTimeout)
	garbage := serveFake(t, func(c net.Conn) {
		_, _ = io.WriteString(c, "220 mail.example.com ESMTP\r\n")
		_, _ = io.Copy(io.Discard, c)
	})
	wantReason(t, "another protocol", runService(t, p, grpcModule(false, ""), garbage), ReasonProtocol)
}

func TestGRPCModule(t *testing.T) {
	m := grpcModule(true, "shop.Orders")
	m.GRPC.Metadata = map[string]string{"x-tenant": "blue", "authorization-bin": "YWJj"}
	if err := m.check(); err != nil || m.Protocol() != 4 {
		t.Fatalf("a grpc module: %v, protocol %d", err, m.Protocol())
	}
	for key, value := range map[string]string{"X-Tenant": "a", "grpc-timeout": "1S", "content-type": "x", "te": "x", "x": "two\nlines", "y": "é"} {
		m.GRPC.Metadata = map[string]string{key: value}
		if err := m.check(); err == nil || !strings.Contains(err.Error(), "grpc.metadata") {
			t.Errorf("metadata %q: %q: %v", key, value, err)
		}
	}
	m.GRPC.Metadata = nil
	m.GRPC.Service = "a\nb"
	if err := m.check(); err == nil {
		t.Error("a service on two lines")
	}
	if GRPCReason(14) != "grpc_unavailable" || GRPCReason(99) != "grpc_unknown" || GRPCReason(0) != "grpc_unknown" {
		t.Error("GRPCReason")
	}
	for _, r := range []string{"grpc_unimplemented", "grpc_not_found", ReasonNotServing} {
		if !strings.Contains(strings.Join(Reasons, " "), r) {
			t.Errorf("Reasons lacks %s", r)
		}
	}
	// a long service name takes a varint length of two bytes
	long := strings.Repeat("s", 200)
	if b := grpcHealthRequest(long); b[0] != 0x0a || len(b) != 203 {
		t.Errorf("request %x…", b[:4])
	}
	if s, err := grpcHealthStatus(binary.AppendUvarint([]byte{5<<3 | 5, 1, 2, 3, 4, 1 << 3}, 2)); err != nil || s != 2 {
		t.Errorf("status %d: %v", s, err)
	}
	if _, err := grpcHealthStatus([]byte{1<<3 | 2, 1, 1}); err == nil {
		t.Error("a status of the wrong wire type")
	}
}

// hasSample reports whether r has the sample name{labels} with value v.
func hasSample(r Result, name, labels string, v float64) bool {
	for _, s := range r.Samples {
		if s.Name == name && s.Labels == labels && s.Value == v {
			return true
		}
	}
	return false
}

// TestGRPCFailureAfterConnecting: a refused connection is a connection failure, but a server that took
// the connection and then hung up on the HTTP/2 preface (a broken pipe or a reset while writing or
// reading, which an HTTP/1 server in clear text does as often as it answers 400) does not speak gRPC.
func TestGRPCFailureAfterConnecting(t *testing.T) {
	post := func(op string, errno error) error {
		return &url.Error{Op: "Post", URL: "http://127.0.0.1:1/grpc.health.v1.Health/Check", Err: &net.OpError{Op: op, Net: "tcp", Err: errno}}
	}
	for _, c := range []struct {
		err  error
		want string
	}{
		{post("dial", syscall.ECONNREFUSED), ReasonConnect},
		{post("write", syscall.EPIPE), ReasonProtocol},
		{post("read", syscall.ECONNRESET), ReasonProtocol},
	} {
		if got := grpcFailure(context.Background(), c.err); got != c.want {
			t.Errorf("%v: %s, want %s", c.err, got, c.want)
		}
	}
}
