package probe

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ---- grpc

// gRPC health: one call of grpc.health.v1.Health/Check over net/http's own HTTP/2, the request and
// the answer encoded by hand (a string field out, a varint field back), so that no gRPC library is
// linked into the probe. Failures: dns, connect, timeout and tls as for any connection; protocol when
// what answers is not gRPC (not HTTP/2, another content type, a bad frame or message, no grpc-status);
// grpc_ and the status's name when the call fails (GRPCReason: grpc_unimplemented for a server without
// the health service, grpc_not_found for a service it does not know); not_serving when the answer is
// other than SERVING.

// grpcHealthPath is the standard health service's Check method.
const grpcHealthPath = "/grpc.health.v1.Health/Check"

// maxGRPCMessage bounds the answer the probe reads: a health check's is two bytes.
const maxGRPCMessage = 64 << 10

// grpcCodes are gRPC's status codes by number.
var grpcCodes = []string{"OK", "CANCELLED", "UNKNOWN", "INVALID_ARGUMENT", "DEADLINE_EXCEEDED", "NOT_FOUND", "ALREADY_EXISTS",
	"PERMISSION_DENIED", "RESOURCE_EXHAUSTED", "FAILED_PRECONDITION", "ABORTED", "OUT_OF_RANGE", "UNIMPLEMENTED", "INTERNAL",
	"UNAVAILABLE", "DATA_LOSS", "UNAUTHENTICATED"}

// grpcServing are the health service's answers by number.
var grpcServing = []string{"UNKNOWN", "SERVING", "NOT_SERVING", "SERVICE_UNKNOWN"}

// GRPCReason is the failure reason of a gRPC status code other than OK: grpc_ and its name in lower
// case, such as grpc_unavailable; a code gRPC does not define is grpc_unknown.
func GRPCReason(code int) string {
	if code <= 0 || code >= len(grpcCodes) {
		code = 2
	}
	return "grpc_" + strings.ToLower(grpcCodes[code])
}

func grpcReasons() []string {
	out := make([]string, 0, len(grpcCodes)-1)
	for c := 1; c < len(grpcCodes); c++ {
		out = append(out, GRPCReason(c))
	}
	return out
}

// grpcCodeName is a status code's name, with its number when gRPC does not define it.
func grpcCodeName(code int) string {
	if code >= 0 && code < len(grpcCodes) {
		return grpcCodes[code]
	}
	return "code " + strconv.Itoa(code)
}

// grpcHTTPStatus is the status code a gRPC client takes from an HTTP status other than 200 when the
// server sent none of its own, as the gRPC specification maps them.
func grpcHTTPStatus(code int) int {
	switch code {
	case http.StatusBadRequest:
		return 13 // INTERNAL
	case http.StatusUnauthorized:
		return 16 // UNAUTHENTICATED
	case http.StatusForbidden:
		return 7 // PERMISSION_DENIED
	case http.StatusNotFound:
		return 12 // UNIMPLEMENTED
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return 14 // UNAVAILABLE
	}
	return 2 // UNKNOWN
}

// metadataKey reports whether k may be a metadata key: gRPC's are lower-case letters, digits, dots,
// dashes and underscores (checked by hand: a bounded regular expression costs memory to compile).
func metadataKey(k string) bool {
	if k == "" || len(k) > 128 {
		return false
	}
	for i := 0; i < len(k); i++ {
		if c := k[i]; (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

// reservedMetadata are headers gRPC or HTTP/2 set themselves.
var reservedMetadata = []string{"content-type", "te", "user-agent", "host", "connection", "keep-alive", "proxy-connection",
	"transfer-encoding", "upgrade", "content-length"}

func (g *GRPCModule) check() error {
	if len(g.Service) > 1024 || strings.ContainsFunc(g.Service, unicode.IsControl) {
		return errors.New("grpc.service: at most 1024 bytes, on one line")
	}
	if len(g.Metadata) > 30 {
		return errors.New("grpc.metadata: at most 30")
	}
	for k, v := range g.Metadata {
		if !metadataKey(k) || strings.HasPrefix(k, "grpc-") || slices.Contains(reservedMetadata, k) {
			return fmt.Errorf("grpc.metadata: %q is not a key of one's own: lower-case letters, digits, dots, dashes and underscores, not grpc-… nor a header HTTP sets", k)
		}
		if len(v) > 4096 || strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r > 0x7e }) {
			return fmt.Errorf("grpc.metadata: %q needs a value of printable ASCII, at most 4096 bytes", k)
		}
	}
	return nil
}

func (p *Prober) grpc(ctx context.Context, m GRPCModule, target string) Result {
	host, port, err := net.SplitHostPort(target)
	if err != nil || host == "" || port == "" {
		return fail(ReasonConfig, fmt.Errorf("%q is not host:port", target))
	}
	protocols := new(http.Protocols)
	scheme := "http"
	tr := &http.Transport{DialContext: p.dial(m.IPConfig), DisableKeepAlives: true, Protocols: protocols}
	if m.TLS {
		scheme = "https"
		protocols.SetHTTP2(true)
		insecure := m.TLSConfig != nil && m.TLSConfig.InsecureSkipVerify
		tr.TLSClientConfig = &tls.Config{RootCAs: p.RootCAs, MinVersion: tls.VersionTLS12, InsecureSkipVerify: insecure} //nolint:gosec // G402: only when the module asks for it
	} else {
		protocols.SetUnencryptedHTTP2(true)
	}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, scheme+"://"+net.JoinHostPort(host, port)+grpcHealthPath, //nolint:gosec // G704: requesting the configured target is what a probe is for
		io.NopCloser(bytes.NewReader(grpcFrame(grpcHealthRequest(m.Service))))) // of no stated length, as gRPC clients send it
	if err != nil {
		return fail(ReasonConfig, err)
	}
	for k, v := range m.Metadata {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("TE", "trailers")
	if p.UserAgent != "" {
		req.Header.Set("User-Agent", p.UserAgent)
	}
	if dl, ok := ctx.Deadline(); ok {
		req.Header.Set("Grpc-Timeout", strconv.FormatInt(max(time.Until(dl).Milliseconds(), 1), 10)+"m")
	}
	resp, err := (&http.Client{Transport: tr}).Do(req) //nolint:gosec // G704: requesting the configured target is what a probe is for
	if err != nil {
		return fail(grpcFailure(ctx, err), err)
	}
	defer func() { _ = resp.Body.Close() }()
	var r Result
	if exp, ok := certExpiry(resp.TLS); ok {
		r.Samples = append(r.Samples, Sample{Name: "probe_ssl_earliest_cert_expiry", Value: exp})
	}
	if resp.ProtoMajor != 2 {
		r.Reason, r.Detail = ReasonProtocol, "an answer over "+resp.Proto+", where gRPC needs HTTP/2"
		return r
	}
	if resp.StatusCode != http.StatusOK {
		code := grpcHTTPStatus(resp.StatusCode)
		r.Samples = append(r.Samples, statusSample(resp.StatusCode), grpcStatusSample(code))
		r.Reason, r.Detail = GRPCReason(code), "HTTP "+resp.Status
		return r
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/grpc") {
		r.Reason, r.Detail = ReasonProtocol, "content type "+strconv.Quote(ct)
		return r
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxGRPCMessage+6))
	if err != nil {
		return failed(ctx, r, grpcReadError(ctx, err))
	}
	status, message := resp.Trailer.Get("Grpc-Status"), resp.Trailer.Get("Grpc-Message")
	if status == "" { // a trailers-only answer: the status is in the headers
		status, message = resp.Header.Get("Grpc-Status"), resp.Header.Get("Grpc-Message")
	}
	code, err := strconv.Atoi(status)
	if err != nil || code < 0 {
		r.Reason, r.Detail = ReasonProtocol, "no grpc-status in the answer"
		if len(body) > maxGRPCMessage+5 {
			r.Detail = "an answer longer than " + strconv.Itoa(maxGRPCMessage) + " bytes"
		}
		return r
	}
	r.Samples = append(r.Samples, grpcStatusSample(code))
	if code != 0 {
		if unescaped, err := url.PathUnescape(message); err == nil {
			message = unescaped
		}
		r.Reason, r.Detail = GRPCReason(code), grpcCodeName(code)
		if message != "" {
			r.Detail += ": " + message
		}
		return r
	}
	msg, err := grpcUnframe(body)
	if err != nil {
		return failed(ctx, r, err)
	}
	serving, err := grpcHealthStatus(msg)
	if err != nil {
		return failed(ctx, r, err)
	}
	for i, name := range grpcServing {
		v := 0.0
		if i == serving {
			v = 1
		}
		r.Samples = append(r.Samples, Sample{Name: "probe_grpc_healthcheck_response", Labels: `serving_status="` + name + `"`, Value: v})
	}
	if serving != 1 {
		name := "status " + strconv.Itoa(serving)
		if serving >= 0 && serving < len(grpcServing) {
			name = grpcServing[serving]
		}
		r.Reason, r.Detail = ReasonNotServing, "the health service says "+name
		return r
	}
	r.Success = true
	return r
}

func grpcStatusSample(code int) Sample {
	return Sample{Name: "probe_grpc_status_code", Value: float64(code)}
}

// grpcFailure is the reason of a failed call: what classify says of the connection, and protocol for
// anything else, a server that does not speak HTTP/2 as gRPC needs (one that refuses HTTP/2 over TLS
// with an alert included, or one that hangs up on the HTTP/2 preface after taking the connection, so
// that writing or reading fails); tls for a plain server asked for TLS.
func grpcFailure(ctx context.Context, err error) string {
	reason := classify(ctx, err)
	var se *stepError
	var op *net.OpError
	switch msg := err.Error(); {
	case strings.Contains(msg, "no application protocol"):
		return ReasonProtocol
	case strings.Contains(msg, "HTTP response to HTTPS client"):
		return ReasonTLS
	case reason != ReasonConnect || errors.As(err, &se) || errors.As(err, &op) && op.Op == "dial":
		return reason
	}
	return ReasonProtocol
}

// grpcReadError is a failed read of the answer: a timeout, or the stream ended wrongly.
func grpcReadError(ctx context.Context, err error) error {
	if classify(ctx, err) == ReasonTimeout {
		return err
	}
	return protocolError("reading the answer: %v", err)
}

// grpcFrame puts a message in gRPC's length-prefixed frame, uncompressed.
func grpcFrame(msg []byte) []byte {
	b := make([]byte, 5, 5+len(msg))
	binary.BigEndian.PutUint32(b[1:], uint32(len(msg)))
	return append(b, msg...)
}

// grpcUnframe is the one message of an answer: an uncompressed frame, nothing after it.
func grpcUnframe(b []byte) ([]byte, error) {
	if len(b) < 5 {
		return nil, protocolError("an answer of %d bytes, shorter than a frame", len(b))
	}
	if b[0] != 0 {
		return nil, protocolError("a compressed or unknown frame (flag %d), which the probe did not ask for", b[0])
	}
	n := binary.BigEndian.Uint32(b[1:5])
	if n > maxGRPCMessage || int(n) != len(b)-5 {
		return nil, protocolError("a frame of %d bytes in an answer of %d", n, len(b)-5)
	}
	return b[5:], nil
}

// grpcHealthRequest is HealthCheckRequest{service}: field 1, a string, left out when empty.
func grpcHealthRequest(service string) []byte {
	if service == "" {
		return nil
	}
	b := []byte{1<<3 | 2}
	b = binary.AppendUvarint(b, uint64(len(service)))
	return append(b, service...)
}

// grpcHealthStatus reads HealthCheckResponse{status}: field 1, a varint (0, UNKNOWN, when absent),
// skipping fields it does not know, as protobuf readers do.
func grpcHealthStatus(b []byte) (int, error) {
	status := 0
	for len(b) > 0 {
		key, n := binary.Uvarint(b)
		if n <= 0 {
			return 0, protocolError("a bad field key in the health answer")
		}
		b = b[n:]
		field, wire := key>>3, key&7
		switch wire {
		case 0:
			v, n := binary.Uvarint(b)
			if n <= 0 {
				return 0, protocolError("a bad varint in the health answer")
			}
			b = b[n:]
			if field == 1 {
				status = int(min(v, 1<<16))
			}
		case 1, 5:
			size := 8
			if wire == 5 {
				size = 4
			}
			if len(b) < size {
				return 0, protocolError("a short fixed field in the health answer")
			}
			b = b[size:]
		case 2:
			l, n := binary.Uvarint(b)
			if n <= 0 || l > uint64(len(b)-n) {
				return 0, protocolError("a bad length in the health answer")
			}
			b = b[n+int(l):]
		default:
			return 0, protocolError("wire type %d in the health answer", wire)
		}
		if field == 1 && wire != 0 {
			return 0, protocolError("the health answer's status is not a varint")
		}
	}
	return status, nil
}
