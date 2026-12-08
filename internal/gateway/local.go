package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strconv"

	"github.com/openlinkos/beacon/internal/store"
)

// Beacon's own probe location runs the probe agent in Beacon's process (cmd/beacon). Its requests come
// to the gateway through Local rather than over the network: a transport that hands them to the
// gateway's routes in process, with a probe:write token of the location's own in their context, where
// nothing that arrives over the network can put one. No secret of it exists to be stored or leaked; the
// routes then check and label what it writes as any probe's: the location must be in the catalogue
// and its machine not expired, its samples carry the location's labels and pass the same filters, and
// its results are judged with every other location's.

// localToken is the context key of the token a Local request carries.
type localToken struct{}

// Local is a transport to the gateway for the probe of location that runs in this process.
func (rt *Runtime) Local(location string) http.RoundTripper {
	sum := sha256.Sum256([]byte("beacon/local-probe/" + location))
	return local{mux: rt.mux, token: store.Token{Name: "probe-" + location, Subject: location, Scopes: []string{"probe:write"},
		Hash: hex.EncodeToString(sum[:])}}
}

type local struct {
	mux   http.Handler
	token store.Token
}

// RoundTrip serves the request with the gateway's routes and answers what they wrote.
func (l local) RoundTrip(r *http.Request) (*http.Response, error) {
	in := r.Clone(context.WithValue(r.Context(), localToken{}, l.token))
	if in.Body == nil {
		in.Body = http.NoBody
	}
	defer func() { _ = in.Body.Close() }()
	in.RequestURI, in.RemoteAddr = r.URL.RequestURI(), "127.0.0.1:0"
	w := &answer{header: http.Header{}}
	l.mux.ServeHTTP(w, in)
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return &http.Response{Status: strconv.Itoa(w.code) + " " + http.StatusText(w.code), StatusCode: w.code,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: w.header, Body: io.NopCloser(&w.body),
		ContentLength: int64(w.body.Len()), Request: r}, nil
}

// answer is what a route wrote for a Local request.
type answer struct {
	header http.Header
	body   bytes.Buffer
	code   int
}

func (w *answer) Header() http.Header { return w.header }

func (w *answer) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}

func (w *answer) Write(b []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.body.Write(b)
}
