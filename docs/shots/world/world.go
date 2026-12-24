//go:build shots

// Command world is what the Beacon of the guide's pictures watches and signs in to: the machines, web sites,
// cluster and databases of example.com, all made up, on one port of this computer (world.mjs starts it).
//
//	world serve -dir DIR -map FILE -port N -beacon ADDR -ca FILE [-bare web-1]
//	world history DB VICTORIAMETRICS PLAN     weeks of checks before today, written while Beacon is stopped
package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	dir   = flag.String("dir", ".", "where the keys and the certificates are kept")
	table = flag.String("map", "", "the file shim.c shares: where each connection was meant to go")
	port  = flag.Int("port", 0, "the port everything listens on")
	home  = flag.String("beacon", "", "Beacon's own address, served as https://beacon.example.com")
	ca    = flag.String("ca", "", "the file with the certificate authority the machines trust")
	bare  = flag.String("bare", "", "a machine that has not been set up")
)

func main() {
	log.SetFlags(log.Ltime)
	what := os.Args[1]
	if what == "history" {
		history(os.Args[2], os.Args[3], os.Args[4])
		return
	}
	if err := flag.CommandLine.Parse(os.Args[2:]); err != nil {
		log.Fatal(err)
	}
	loadMachines()
	for name, s := range webSites {
		if b, err := os.ReadFile(filepath.Join(*dir, "site-"+name)); err == nil {
			s.set(string(b))
		}
	}
	f, err := os.OpenFile(*table, os.O_RDWR, 0)
	if err != nil {
		log.Fatal(err)
	}
	where, err := syscall.Mmap(int(f.Fd()), 0, 8+8<<16, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		log.Fatal(err)
	}
	l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		log.Fatal(err)
	}
	web := &http.Server{Handler: http.HandlerFunc(sites), ReadHeaderTimeout: 10 * time.Second, ConnContext: fromWhere, ErrorLog: log.New(io.Discard, "", 0)}
	https, plain, cluster := newDoor(l), newDoor(l), newDoor(l)
	go func() { log.Fatal(web.Serve(tls.NewListener(https, &tls.Config{GetCertificate: siteCert}))) }()
	go func() { log.Fatal(web.Serve(plain)) }()
	go func() { log.Fatal(kubernetes(cluster)) }()
	for {
		c, err := l.Accept()
		if err != nil {
			log.Fatal(err)
		}
		e := where[8+8*c.RemoteAddr().(*net.TCPAddr).Port:][:8]
		host, to, from := e[3], int(binary.NativeEndian.Uint16(e[4:])), int(binary.NativeEndian.Uint16(e[6:]))
		if from >= taken { // an earlier connection's, which came from the same port
			to, from = 0, 0
		}
		e[7] |= taken >> 8 // left for getpeername (shim.c)
		v := &visit{Conn: c, from: from, r: bufio.NewReader(c)}
		switch to {
		case 22:
			go machine(int(host), v)
		case 5432:
			go postgres(v)
		case 3306:
			go mysql(v)
		case 6379:
			go redis(v)
		case 6443:
			cluster.in <- v
		case 443:
			https.in <- v
		case 80:
			plain.in <- v
		case 0: // the browser and the scripts, which come without the shim
			go func() {
				if b, err := v.r.Peek(1); err != nil {
					_ = c.Close()
				} else if b[0] == 0x16 {
					https.in <- v
				} else {
					plain.in <- v
				}
			}()
		default:
			_ = c.Close()
		}
	}
}

const taken = 1 << 15

// visit is a connection and the place it comes from: 0 this computer, 1 and up the probe locations.
type visit struct {
	net.Conn
	r    *bufio.Reader
	from int
}

func (v *visit) Read(b []byte) (int, error) { return v.r.Read(b) }

// door is a listener that main hands connections to.
type door struct {
	net.Listener
	in chan net.Conn
}

func newDoor(l net.Listener) *door        { return &door{l, make(chan net.Conn)} }
func (d *door) Accept() (net.Conn, error) { return <-d.in, nil }

// ---- web sites

type fromKey struct{}

func fromWhere(ctx context.Context, c net.Conn) context.Context {
	if t, ok := c.(*tls.Conn); ok {
		c = t.NetConn()
	}
	return context.WithValue(ctx, fromKey{}, c.(*visit).from)
}

// site is a web site: how long it takes, and what is wrong with it now ("" nothing, "down", "slow", or the
// number of the only location that cannot reach it, or "down-" and the numbers of those it is down for).
type site struct {
	ms   float64
	mu   sync.Mutex
	ails string
}

var webSites = map[string]*site{
	"www": {ms: 84}, "shop": {ms: 34}, "pay": {ms: 61}, "api": {ms: 38}, "login": {ms: 47}, "search": {ms: 165},
	"img": {ms: 22}, "docs": {ms: 55}, "admin": {ms: 118}, "ci": {ms: 90},
}

// far is what each probe location adds, in milliseconds: Beacon itself, Tokyo, Frankfurt.
var far = []float64{0, 6, 86, 176}

func (s *site) set(ails string) { s.mu.Lock(); s.ails = ails; s.mu.Unlock() }

func setSite(name, ails string) {
	if s := webSites[name]; s != nil {
		s.set(ails)
		_ = os.WriteFile(filepath.Join(*dir, "site-"+name), []byte(ails), 0o600) // still so after a restart
		log.Printf("%s is now %q", name, ails)
	}
}

func sites(w http.ResponseWriter, r *http.Request) {
	name, _, _ := strings.Cut(r.Host, ".")
	from := r.Context().Value(fromKey{}).(int)
	switch s := webSites[name]; {
	case strings.HasPrefix(r.URL.Path, "/.world/"): // the scripts: /.world/shop/down, /.world/shop/up
		p := strings.Split(r.URL.Path, "/")
		setSite(p[2], strings.TrimPrefix(p[3], "up"))
	case name == "beacon":
		to, _ := url.Parse("http://" + *home)
		(&httputil.ReverseProxy{Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(to)
			p.Out.Host = p.In.Host
			p.Out.Header.Set("X-Forwarded-For", "198.51.100.24")
			p.Out.Header.Set("X-Forwarded-Proto", "https")
		}, ErrorLog: log.New(io.Discard, "", 0)}).ServeHTTP(w, r)
	case s == nil: // whatever takes a webhook: the chat, an agent
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"errcode":0}`)
	default:
		s.mu.Lock()
		ails := s.ails
		s.mu.Unlock()
		time.Sleep(time.Duration((s.ms*(0.9+0.25*mrand.Float64()) + far[from%len(far)]) * float64(time.Millisecond)))
		switch {
		case ails == "slow" || ails == fmt.Sprint(from):
			<-r.Context().Done()
			return
		case ails == "down", strings.HasPrefix(ails, "down-") && strings.Contains(ails, fmt.Sprint(from)):
			http.Error(w, "upstream connect error", http.StatusBadGateway)
			return
		}
		if name == "shop" && r.URL.Path == "/login" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, loginPage)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	}
}

const loginPage = `<!doctype html><meta charset="utf-8"><title>Example Shop</title><link rel="icon" href="data:,">
<style>body{margin:0;font:15px/1.5 system-ui,sans-serif;background:#f4f5f7;color:#1c2330;display:grid;place-items:center;height:100vh}
form{background:#fff;border:1px solid #dfe2e8;border-radius:10px;padding:28px 32px;width:300px}h1{font-size:19px;margin:0 0 18px}
label{display:block;margin:12px 0 4px;font-size:13px;color:#5a6474}input{box-sizing:border-box;width:100%;padding:9px 11px;border:1px solid #c9ced8;border-radius:7px;font:inherit}
button{margin-top:20px;width:100%;padding:10px;border:0;border-radius:7px;background:#1c2330;color:#fff;font:inherit}</style>
<form><h1>Example Shop</h1><label for="u">Email</label><input id="u" name="username" type="email" autocomplete="username">
<label for="p">Password</label><input id="p" name="password" type="password" autocomplete="current-password"><button>Sign in</button></form>`

// ---- certificates

var certs sync.Map

// siteCert is the certificate of a site, valid for as long after today as its name says (some are near their end).
func siteCert(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
	name := h.ServerName
	if name == "" {
		name = "beacon.example.com"
	}
	day := name + time.Now().Format(time.DateOnly) // renewed every day, so that no story runs into its end
	if c, ok := certs.Load(day); ok {
		return c.(*tls.Certificate), nil
	}
	days := map[string]int{"shop.example.com": 61, "pay.example.com": 74}[name]
	if days == 0 {
		days = 30 + len(name)*2
	}
	c := newCert(name, time.Now().AddDate(0, 0, days-90), time.Now().AddDate(0, 0, days).Add(7*time.Hour), false)
	certs.Store(day, c)
	return c, nil
}

func newCert(name string, from, to time.Time, authority bool) *tls.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		log.Fatal(err)
	}
	t := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name}, NotBefore: from, NotAfter: to,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
	if authority {
		t.IsCA = true
		t.KeyUsage |= x509.KeyUsageCertSign
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		log.Fatal(err)
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// ---- the cluster

// The cluster keeps its certificate: Beacon knows it by that.
func kubernetes(l net.Listener) error {
	certFile, keyFile := filepath.Join(*dir, "cluster.pem"), filepath.Join(*dir, "cluster.key")
	if _, err := os.Stat(keyFile); err != nil {
		c := newCert("k8s.example.com", time.Now().AddDate(0, -3, 0), time.Now().AddDate(5, 0, 0), true)
		key, _ := x509.MarshalPKCS8PrivateKey(c.PrivateKey)
		for f, b := range map[string]*pem.Block{certFile: {Type: "CERTIFICATE", Bytes: c.Certificate[0]}, keyFile: {Type: "PRIVATE KEY", Bytes: key}} {
			if err := os.WriteFile(f, pem.EncodeToMemory(b), 0o600); err != nil {
				return err
			}
		}
	}
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return err
	}
	return (&http.Server{Handler: http.HandlerFunc(cluster), ReadHeaderTimeout: 10 * time.Second}).Serve(tls.NewListener(l, &tls.Config{Certificates: []tls.Certificate{pair}}))
}

// kinds are the lists of the cluster: the columns kubectl prints, then namespace, name and cells of each object.
var kinds = map[string]struct {
	columns string
	rows    []string
}{
	"namespaces": {"Name Status Age", []string{"- shop|Active|87d", "- jobs|Active|87d", "- kube-system|Active|87d", "- default|Active|87d"}},
	"nodes": {"Name Status Roles Age Version Internal-IP", []string{"- node-1|Ready|control-plane|87d|v1.34.2|203.0.113.31", "- node-2|Ready|<none>|87d|v1.34.2|203.0.113.32",
		"- node-3|Ready|<none>|41d|v1.34.2|203.0.113.33"}},
	"pods": {"Name Ready Status Restarts Age Node", []string{"shop web-7d9c5b8f6d-4kq2z|1/1|Running|0|2d4h|node-2", "shop web-7d9c5b8f6d-x8m5t|1/1|Running|0|2d4h|node-3", "shop api-66f8b7c9d4-j2wnh|1/1|Running|0|6d|node-2",
		"shop api-66f8b7c9d4-q9ztc|1/1|Running|1 (3d ago)|6d|node-3", "shop worker-5c4d9f7b88-t6r9p|0/1|CrashLoopBackOff|14 (2m ago)|52m|node-3", "shop queue-0|1/1|Running|0|41d|node-2",
		"jobs report-29445120-8wd6l|0/1|Completed|0|9h|node-3", "kube-system coredns-6f6b679f8f-9vl4c|1/1|Running|0|87d|node-1", "kube-system metrics-server-7b9c8d5f4-lk2xp|1/1|Running|0|41d|node-2"}},
	"deployments":  {"Name Ready Up-to-date Available Age", []string{"shop web|2/2|2|2|87d", "shop api|2/2|2|2|87d", "shop worker|0/1|1|0|41d"}},
	"statefulsets": {"Name Ready Age", []string{"shop queue|1/1|87d"}},
	"services":     {"Name Type Cluster-IP Port(s) Age", []string{"shop web|ClusterIP|10.96.12.7|80/TCP|87d", "shop api|ClusterIP|10.96.40.21|8080/TCP|87d"}},
}

func cluster(w http.ResponseWriter, r *http.Request) {
	say := func(code int, v map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	last, ns := p[len(p)-1], ""
	for i, x := range p {
		if x == "namespaces" && i+2 < len(p) {
			ns = p[i+1]
		}
	}
	switch last {
	case "version":
		say(200, map[string]any{"gitVersion": "v1.34.2"})
		return
	case "selfsubjectreviews":
		say(201, map[string]any{"status": map[string]any{"userInfo": map[string]string{"username": "system:serviceaccount:kube-system:beacon"}}})
		return
	case "selfsubjectaccessreviews":
		say(201, map[string]any{"status": map[string]any{"allowed": true}})
		return
	}
	k, known := kinds[last]
	if !known && len(p) > 2 && kinds[p[len(p)-2]].rows == nil && p[0] != "api" && p[0] != "apis" {
		say(404, map[string]any{"kind": "Status", "status": "Failure", "reason": "NotFound", "code": 404, "message": "not found"})
		return
	}
	columns, rows, items := []map[string]any{}, []map[string]any{}, []map[string]any{}
	if !known {
		k.columns = "Name Age"
	}
	for _, c := range strings.Fields(k.columns) {
		columns = append(columns, map[string]any{"name": c, "type": "string", "priority": 0})
	}
	for _, x := range k.rows {
		in, rest, _ := strings.Cut(x, " ")
		cells := strings.Split(rest, "|")
		if in = strings.Trim(in, "-"); ns != "" && in != ns {
			continue
		}
		meta := map[string]any{"name": cells[0], "namespace": in, "creationTimestamp": time.Now().AddDate(0, 0, -87).UTC().Format(time.RFC3339)}
		rows = append(rows, map[string]any{"cells": cells, "object": map[string]any{"metadata": meta}})
		items = append(items, map[string]any{"metadata": meta})
	}
	if strings.Contains(r.Header.Get("Accept"), "as=Table") {
		say(200, map[string]any{"kind": "Table", "apiVersion": "meta.k8s.io/v1", "metadata": map[string]any{}, "columnDefinitions": columns, "rows": rows})
		return
	}
	say(200, map[string]any{"kind": "List", "apiVersion": "v1", "metadata": map[string]any{}, "items": items})
}

// ---- databases: whoever signs in is let in, and a statement is answered from machines.txt (@ sql)

func postgres(c *visit) {
	defer func() { _ = c.Close() }()
	send := func(t byte, body []byte) {
		_, _ = c.Write(append(binary.BigEndian.AppendUint32([]byte{t}, uint32(len(body)+4)), body...))
	}
	read := func(typed bool) (byte, []byte) {
		t := byte(1)
		if typed {
			t, _ = c.r.ReadByte()
		}
		var n [4]byte
		if _, err := io.ReadFull(c.r, n[:]); err != nil {
			return 0, nil
		}
		b := make([]byte, binary.BigEndian.Uint32(n[:])-4)
		_, _ = io.ReadFull(c.r, b)
		return t, b
	}
	if _, b := read(false); len(b) == 4 { // asks for TLS
		_, _ = c.Write([]byte("N"))
		read(false)
	}
	send('R', []byte{0, 0, 0, 0})
	for _, s := range []string{"server_version\x0017.6\x00", "client_encoding\x00UTF8\x00", "DateStyle\x00ISO, MDY\x00"} {
		send('S', []byte(s))
	}
	send('K', []byte{0, 0, 1, 2, 3, 4, 5, 6})
	send('Z', []byte("I"))
	for {
		t, b := read(true)
		if t != 'Q' {
			return
		}
		out, _ := say("sql", strings.Join(strings.Fields(strings.TrimRight(string(b), "\x00; \n")), " "))
		lines := strings.Split(strings.TrimSpace(out), "\n")
		names := strings.Split(lines[0], "|")
		d := binary.BigEndian.AppendUint16(nil, uint16(len(names)))
		for _, n := range names {
			d = append(append(d, strings.TrimPrefix(n, "#")...), 0, 0, 0, 0, 0, 0, 0)
			d = binary.BigEndian.AppendUint32(d, map[bool]uint32{true: 20, false: 25}[strings.HasPrefix(n, "#")]) // int8 or text
			d = append(d, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0, 0)
		}
		send('T', d)
		for _, l := range lines[1:] {
			d := binary.BigEndian.AppendUint16(nil, uint16(len(names)))
			for _, v := range strings.Split(l, "|") {
				d = append(binary.BigEndian.AppendUint32(d, uint32(len(v))), v...)
			}
			send('D', d)
		}
		send('C', fmt.Appendf(nil, "SELECT %d\x00", len(lines)-1))
		send('Z', []byte("I"))
	}
}

func mysql(c *visit) {
	defer func() { _ = c.Close() }()
	send := func(seq byte, b []byte) {
		_, _ = c.Write(append([]byte{byte(len(b)), byte(len(b) >> 8), 0, seq}, b...))
	}
	read := func() []byte {
		var h [4]byte
		if _, err := io.ReadFull(c.r, h[:]); err != nil {
			return nil
		}
		b := make([]byte, int(h[0])|int(h[1])<<8|int(h[2])<<16)
		_, _ = io.ReadFull(c.r, b)
		return b
	}
	hello := append([]byte("\x0a8.4.7\x00"), 7, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8, 0, 0xff, 0xf7, 0xff, 2, 0, 0x0f, 0x80, 21)
	hello = append(append(hello, make([]byte, 10)...), "9abcdefghijk\x00mysql_native_password\x00"...)
	send(0, hello)
	if read() == nil {
		return
	}
	okay := []byte{0, 0, 0, 2, 0, 0, 0}
	send(2, okay)
	for b := read(); len(b) > 0 && b[0] != 1; b = read() {
		send(1, okay)
	}
}

func redis(c *visit) {
	defer func() { _ = c.Close() }()
	for {
		var n, size int
		if _, err := fmt.Fscanf(c.r, "*%d\r\n", &n); err != nil {
			return
		}
		args := make([]string, n)
		for i := range args {
			if _, err := fmt.Fscanf(c.r, "$%d\r\n", &size); err != nil {
				return
			}
			b := make([]byte, size+2)
			_, _ = io.ReadFull(c.r, b)
			args[i] = string(b[:size])
		}
		out := "+OK\r\n"
		switch strings.ToUpper(args[0]) {
		case "PING":
			out = "+PONG\r\n"
		case "INFO":
			s := "# Server\r\nredis_version:8.2.1\r\nrole:master\r\n"
			out = fmt.Sprintf("$%d\r\n%s\r\n", len(s), s)
		case "HELLO":
			out = "-ERR unknown command\r\n"
		}
		_, _ = c.Write([]byte(out))
	}
}
