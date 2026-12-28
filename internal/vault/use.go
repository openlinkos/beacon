package vault

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/store"
)

func httpClient(roots *x509.CertPool) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext:         (&net.Dialer{Timeout: 4 * time.Second}).DialContext,
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
			TLSHandshakeTimeout: 4 * time.Second,
			IdleConnTimeout:     30 * time.Second,
			MaxIdleConns:        8,
		},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       15 * time.Second,
	}
}

func parseAllowedHosts(hosts []string) (map[string]bool, error) {
	allowed := map[string]bool{}
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSpace(host))
		if host == "" {
			continue
		}
		u, err := url.Parse("https://" + host)
		if err != nil || u.Host != host || u.Hostname() == "" || u.User != nil || strings.ContainsAny(host, "/?#*%") {
			return nil, ErrInput
		}
		allowed[host] = true
	}
	return allowed, nil
}

// allowedTarget reports whether an API item may have endpoint: a fixed https:// address on an allowed
// host (any public host when the list is empty, never a loopback, private or link-local one; what a name
// resolves to is checked as it is connected to, useClient).
func (s *Service) allowedTarget(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || strings.Contains(endpoint, "#") || len(endpoint) > 2000 {
		return false
	}
	s.smu.RLock()
	allowed := s.allowed
	s.smu.RUnlock()
	if len(allowed) > 0 {
		return allowed[strings.ToLower(u.Host)]
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return err != nil || publicAddress(ip)
}

// useClient is the client Use sends an item's secret with. Without a list of allowed hosts it connects to
// public addresses only, whatever a name resolves to, so each request asks for the address afresh and
// checks the one it connects to: allowedTarget sees only the name.
func (s *Service) useClient(roots *x509.CertPool) *http.Client {
	c := httpClient(roots)
	t := c.Transport.(*http.Transport)
	t.DisableKeepAlives = true
	t.DialContext = (&net.Dialer{Timeout: 4 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		s.smu.RLock()
		listed := len(s.allowed) > 0
		s.smu.RUnlock()
		if ap, err := netip.ParseAddrPort(address); !listed && (err != nil || !publicAddress(ap.Addr())) {
			return errPrivateAddress
		}
		return nil
	}}).DialContext
	return c
}

var errPrivateAddress = inputErr("the address resolves to a private one, where a secret goes only when an owner lists the host " +
	"in the vault's settings (the hosts secrets may be sent to)")

// notPublic are the ranges that are no host's on the Internet besides those netip knows: this network, the
// addresses carriers share, protocol assignments, benchmarks, the reserved ones, the site's own of IPv6, and
// the tunnels in whose addresses an IPv4 one is.
var notPublic = func() (out []netip.Prefix) {
	for _, p := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4", "::/96", "64:ff9b:1::/48", "2001::/32", "2002::/16", "fec0::/10"} {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}()

// nat64 is where a network without IPv4 has the Internet's IPv4 addresses, in the last four bytes.
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

// publicAddress reports whether ip may be a host's on the Internet.
func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	if b := ip.As16(); nat64.Contains(ip) {
		ip = netip.AddrFrom4([4]byte(b[12:]))
	}
	return ip.IsGlobalUnicast() && !ip.IsPrivate() &&
		!slices.ContainsFunc(notPublic, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// UseInput adds to the request an item is used in: a method of those the item allows, a path under its
// address, a query, headers and a body. URI chooses among a login's own addresses. The secret goes in its usual
// place, a header, or where the body marks it (useBody) and there alone. WithoutSecret keeps it out: the request
// before a sign-in, for the form, or after it, with the session the sign-in answered.
type UseInput struct {
	Method        string            `json:"method,omitempty"`
	URI           string            `json:"uri,omitempty"`
	Path          string            `json:"path,omitempty"`
	Query         string            `json:"query,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	Body          any               `json:"body,omitempty"` // text, or JSON with the places of secrets marked
	ContentType   string            `json:"content_type,omitempty"`
	WithoutSecret bool              `json:"without_secret,omitempty"`
}

// UseResult is what the service answered: the status, the headers a caller goes on from (answerHeaders), the
// cookies as they came, which are the session and not the secret, and the body. An answer that holds a secret of
// the request is its status alone, and one whose text could not be read is without its body; Note says so.
type UseResult struct {
	Status      int               `json:"status"`
	ContentType string            `json:"content_type,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	SetCookie   []string          `json:"set_cookie,omitempty"`
	Body        string            `json:"body,omitempty"`
	Truncated   bool              `json:"truncated,omitempty"`
	Note        string            `json:"note,omitempty"`
}

const (
	maxUseBody    = 64 << 10
	maxUseHeaders = 20
	// shortestUse is the fewest characters a secret has that is sent for someone who may not see it. Whoever
	// writes what a service gives back can try values against its answers, and all the shorter ones are tried soon.
	shortestUse = 8
	// maxUseNoted is how much of a request's address a record of it has.
	maxUseNoted = 3000
	// maxCookies and maxCookie are how many cookies of an answer are given back, and how long one is.
	maxCookies, maxCookie = 50, 8192
)

const (
	noteReflected = "the answer held the secret, so only its status is given. It is recorded, and the recipients of alerts are told. " +
		"Whoever may use the item but not read it cannot use it in requests now, until a person or an agent who may manage it resumes its use"
	noteUnread = "the body is left out: it is not UTF-8 text, so the secret could not be looked for in it"
)

var (
	// ErrReflected refuses an item whose secret a service gave back to who may not read it (itemRow.UseSuspended).
	ErrReflected = errors.New("a service gave this item's secret back in an answer, so nobody who may not read it can use it in requests; " +
		"a person or an agent who may manage the item can resume its use")
	// ErrTooShort refuses a secret of fewer characters than shortestUse to who may not see it.
	ErrTooShort = errors.New("the secret is shorter than 8 characters, so it could be guessed from what a service answers; " +
		"an agent or a token cannot use it until whoever may edit the item gives it a longer one")
	// ErrTooWeak refuses a secret that is easily guessed (weakPassword) to who may not read it.
	ErrTooWeak = errors.New("the secret is easily guessed, so it could be found by what a service answers: it is rated 2 or less of 4, under about 2^45 guesses. " +
		"Whoever may use the item but not read it cannot use it in requests until whoever may edit it gives it a generated one")
)

// refusedHeaders are the headers a caller may not add to a request with a secret, as headerKey writes them:
// those that say where it goes or how it is framed or compressed, those that have a server take it for another
// method or address than the item allows, and those that have the answer come in a form or in pieces the secret
// would not be found in.
var refusedHeaders = []string{"host", "content-length", "content-encoding", "transfer-encoding", "connection", "keep-alive", "te", "trailer", "upgrade", "expect",
	"x-http-method", "x-http-method-override", "x-method-override", "x-original-method", "x-original-url", "x-rewrite-url", "x-original-host", "x-host",
	"x-http-host-override", "forwarded", "accept-encoding", "accept-charset", "a-im", "range", "if-range"}

// headerKey is a header's name as the servers read it that tell no difference between -, _ and other signs
// (CGI, and what came after it).
func headerKey(name string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, strings.ToLower(name))
}

// otherCharset reports whether an Accept header asks for text in another encoding than UTF-8.
func otherCharset(accept string) bool {
	for part := range strings.FieldsFuncSeq(accept, func(r rune) bool { return r == ',' || r == ';' }) {
		name, value, _ := strings.Cut(part, "=")
		if strings.EqualFold(strings.TrimSpace(name), "charset") && !readable(strings.Trim(value, " \t\"'")) {
			return true
		}
	}
	return false
}

// check refuses what no request with a secret has, and reads the body.
func (in UseInput) check() (body useBody, err error) {
	if body, err = bodyOf(in.Body, in.contentType()); err != nil {
		return body, err
	}
	text, err := body.with(nil)
	if err != nil {
		return body, err
	}
	return body, in.checkParts(text, body.marks())
}

// checkParts is check of all but the body's form. placed says that the body has the secret's place.
func (in UseInput) checkParts(body string, placed bool) error {
	switch {
	case in.Path != "" && (!strings.HasPrefix(in.Path, "/") || len(in.Path) > 1000 || strings.ContainsAny(in.Path, "?#\\") || climbs(in.Path) || !lineOK(in.Path, 1000)):
		return inputErr("path starts with / and stays under the item's address, without ?, #, .. or anything percent-encoded twice")
	case strings.Contains(in.Query, "#") || !lineOK(in.Query, 2000):
		return inputErr("query is at most 2000 characters, without #")
	case placed && in.WithoutSecret:
		return inputErr("a request without the secret has no place for it in the body: leave out without_secret, or the marker")
	case len(body) > maxUseBody:
		return inputErr("body is at most 64 KiB")
	case !lineOK(in.ContentType, 200):
		return inputErr("content_type is a media type")
	case len(in.Headers) > maxUseHeaders:
		return inputErr("a request takes at most 20 headers")
	case in.namesMethod(body):
		return inputErr("a query or body that names another method (_method) cannot be sent with a secret: give the method itself")
	}
	for name, value := range in.Headers {
		key := headerKey(name)
		if !headerRE.MatchString(name) || len(value) > 2000 || !lineOK(value, 2000) {
			return inputErr("a header has a name and a value of one line, at most 2000 characters")
		}
		if slices.Contains(refusedHeaders, key) || strings.HasPrefix(key, "proxy-") || strings.HasPrefix(key, "x-forwarded-") {
			return inputErr("the header " + http.CanonicalHeaderKey(name) + " cannot be added to a request with a secret")
		}
		if key == "accept" && otherCharset(value) {
			return inputErr("an answer to a request with a secret comes in UTF-8: leave the charset out of Accept")
		}
		if key == "authorization" && !placed && !in.WithoutSecret {
			return inputErr("the item's secret goes in its own header: leave Authorization out, or say without_secret to send your own, such as the token a sign-in answered")
		}
	}
	return nil
}

// methodFields are the fields of a query or a body in which web frameworks take another method than the
// request's own, as fieldKey writes them.
var methodFields = []string{"_method", "x_http_method_override", "x_http_method", "x_method_override"}

// fieldKey is the name of a form's field as a framework may read it: PHP takes "_method[]" and "%5fmethod" for
// _method too.
func fieldKey(name string) string {
	if plain, err := url.QueryUnescape(name); err == nil {
		name = plain
	}
	name, _, _ = strings.Cut(name, "\x00")
	name, _, _ = strings.Cut(strings.TrimSpace(name), "[")
	return strings.NewReplacer(".", "_", " ", "_", "-", "_").Replace(strings.ToLower(name))
}

var partName = regexp.MustCompile(`(?i)\bname\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s;]+))`)

// namesMethod reports whether the query or the body has a field that some frameworks take for the method.
func (in UseInput) namesMethod(body string) bool {
	named := func(form string) bool {
		for field := range strings.FieldsFuncSeq(form, func(r rune) bool { return r == '&' || r == ';' }) {
			if name, _, _ := strings.Cut(field, "="); slices.Contains(methodFields, fieldKey(name)) {
				return true
			}
		}
		return false
	}
	if named(in.Query) {
		return true
	}
	var object map[string]json.RawMessage
	if json.Unmarshal([]byte(body), &object) == nil {
		for name := range object {
			if slices.Contains(methodFields, fieldKey(name)) {
				return true
			}
		}
		return false
	}
	for _, m := range partName.FindAllStringSubmatch(body, -1) { // of a multipart form
		if slices.Contains(methodFields, fieldKey(m[1]+m[2]+m[3])) {
			return true
		}
	}
	return named(body)
}

var percent = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)

// climbs reports whether a server might read path as leaving the address it is put under: a segment that is
// . or .., written plainly or escaped, also with parameters after it (..;x). What is still escaped once it is
// read may say anything to a server behind the first, and what is no UTF-8 to one that takes it for some.
func climbs(path string) bool {
	plain, err := url.PathUnescape(path)
	if err != nil || percent.MatchString(plain) || !utf8.ValidString(plain) {
		return true
	}
	for _, seg := range strings.FieldsFunc(plain, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg, _, _ = strings.Cut(seg, ";"); seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

// useOf is the request in asks for with an item: its method, its address and its query, within what the item
// allows. A login's goes to one of its own https addresses, as that address is matched (loginAddress).
func (in UseInput) useOf(it *itemRow, body useBody) (method, address, query string, err error) {
	query = in.Query
	if !it.usable() && (!it.addressed() || !body.marks() && !in.WithoutSecret) {
		return "", "", "", inputErr("only an API credential with an endpoint and a login with a password and an https:// address can be used in a request; " +
			"run_command and write_file put other secrets into a command or a file")
	}
	method = strings.ToUpper(strings.TrimSpace(in.Method))
	if it.Type == TypeLogin {
		if method == "" {
			method = http.MethodGet
			if !body.empty() {
				method = http.MethodPost
			}
		}
		if !slices.Contains(methods, method) {
			return "", "", "", inputErr("the method is GET, HEAD, POST, PUT, PATCH or DELETE")
		}
		if address, query, err = in.loginAddress(it); err != nil {
			return "", "", "", err
		}
	} else {
		if in.URI != "" {
			return "", "", "", inputErr("uri chooses among a login's addresses; an API credential has its endpoint")
		}
		if method == "" {
			method = methodOf(it)
		}
		if method != methodOf(it) && !slices.Contains(it.Summary.Methods, method) {
			return "", "", "", inputErr("this item is used with " + strings.Join(methodsOf(it), ", ") + " only; whoever may edit it can allow other methods")
		}
		address = it.Summary.Endpoint
		if in.Path != "" {
			address = strings.TrimSuffix(address, "/") + in.Path
		}
	}
	if !body.empty() && (method == http.MethodGet || method == http.MethodHead) {
		return "", "", "", inputErr("the method " + method + " takes no body")
	}
	return method, address, query, nil
}

// loginAddress is where a login is used: under the first of its https addresses, or the one uri names, and only
// where that address is matched. One that is matched exactly or by its beginning (exact, starts_with) says more
// than its origin; it is also where a request without a path goes.
func (in UseInput) loginAddress(it *itemRow) (address, query string, err error) {
	origins := originsOf(it)
	origin := origins[0]
	if in.URI != "" {
		if origin = originOf(in.URI); origin == "" || !slices.Contains(origins, origin) {
			return "", "", inputErr("uri is one of the login's own https:// addresses: " + strings.Join(origins, ", "))
		}
	}
	var only []string
	for _, u := range it.Summary.URIs {
		if originOf(u.URI) != origin || u.Match == "never" || u.Match == "regex" {
			continue
		}
		if u.Match != "exact" && u.Match != "starts_with" {
			return origin + in.Path, in.Query, nil
		}
		own, ownQuery := pathOf(u.URI)
		path, query := in.Path, in.Query
		if path == "" {
			if path = own; query == "" {
				query = ownQuery
			}
		}
		asked, matched := withQuery(path, query), withQuery(own, ownQuery)
		if asked == matched || u.Match == "starts_with" && strings.HasPrefix(asked, matched) {
			return origin + path, query, nil
		}
		only = append(only, map[string]string{"exact": "", "starts_with": "what begins with "}[u.Match]+origin+matched)
	}
	return "", "", inputErr("the login is for " + strings.Join(only, " and ") + " only")
}

// pathOf is an address's path, at least /, and its query.
func pathOf(address string) (path, query string) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return "/", ""
	}
	return cmp.Or(u.EscapedPath(), "/"), u.RawQuery
}

func withQuery(path, query string) string {
	if query != "" {
		return path + "?" + query
	}
	return path
}

// usable reports whether an item can be used in a request without being seen.
func (it *itemRow) usable() bool {
	return it.addressed() && (it.Type == TypeAPI || it.Summary.HasPassword)
}

// addressed reports whether an item says where a request with it goes.
func (it *itemRow) addressed() bool {
	return it.Type == TypeAPI && it.Summary.Endpoint != "" || it.Type == TypeLogin && len(originsOf(it)) > 0
}

// originsOf are the origins of a login's https addresses, in its order, without those it never fills on.
func originsOf(it *itemRow) []string {
	var out []string
	for _, u := range it.Summary.URIs {
		if o := originOf(u.URI); o != "" && u.Match != "never" && u.Match != "regex" && !slices.Contains(out, o) {
			out = append(out, o)
		}
	}
	return out
}

// originOf is https://HOST[:PORT] of an https address; "" for any other.
func originOf(address string) string {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" || u.User != nil {
		return ""
	}
	return "https://" + strings.ToLower(u.Host)
}

// Use sends a request with an item's secret and returns the answer, unless the secret is in it: an API
// credential's in its header, to its endpoint; a login's username and password as HTTP Basic, to one of its
// own addresses; or either where the body marks it, to the same places. A person needs to see the item; an agent a
// live grant, in any mode. The audit record is committed before the secret is unsealed, and the status in another
// once there is an answer. A request without the secret (UseInput.WithoutSecret) is on record as such.
//
// A service may give back what a caller wrote, and so say which of the values they tried is the secret; and each answer
// that comes back says of thousands that they are not. So the first answer that holds it is withheld whole, recorded as
// such, which alerts (package watch), and locks the item, as failed sign-ins lock an account: nobody who may not read
// it uses it in a request, whoever's answer it was, until whoever may manage it resumes that (ResumeUse).
//
// The secret is looked for in what the service sent alone. What is looked for is the item's own secret, which an earlier
// request may have brought there when this one has none, and what the body marks. An answer withheld for another hidden
// field or an earlier password would say of a caller's guess at those that it is right, where nobody asked how easily
// they are guessed (ErrTooWeak).
// What the caller sent is recorded as they wrote it: they know it, and a record that hid the secret there would say which
// of their guesses it is.
func (s *Service) Use(ctx context.Context, p store.Principal, via, id string, in UseInput) (UseResult, error) {
	if err := s.limits.take("use:"+p.Key(), 120, time.Minute); err != nil {
		return UseResult{}, err
	}
	body, err := in.check()
	if err != nil {
		return UseResult{}, err
	}
	var row itemRow
	var asker who
	var method, address, query string
	var sees bool // who asks may read the secret
	err = s.write(ctx, &p, func(st *state, w who) error {
		it := st.item(id)
		if it == nil || !st.visible(w, it) || !it.Deleted.IsZero() {
			return w.notFound()
		}
		if it.Reprompt && w.agent == nil { // as for a command: their password again, which a request has no place for
			return inputErr("this item asks for your password each time, so it cannot be used in a request")
		}
		var err error
		if method, address, query, err = in.useOf(it, body); err != nil {
			return err
		}
		if !s.allowedTarget(address) {
			return inputErr("the address's host is not allowed in the settings now")
		}
		if sees = st.itemAccess(w, it).canSecrets(); !sees && !it.UseSuspended.IsZero() {
			return st.suspended(w, it)
		}
		st.uses = true
		action, said := "vault.item.use", method+" "+cut(address, maxUseNoted)
		switch {
		case in.WithoutSecret: // the chat heard of the use that began the session
			action = "vault.item.request"
		case body.marks():
			said = method + " " + cut(address, maxUseNoted) + " with " + placedNames(it.Type, body.fields) + " in the body"
		}
		st.record(w.innerEvent(via, action, it, said))
		if w.agent != nil && !in.WithoutSecret {
			st.echo(w, action, it, via)
		}
		row, asker = *it, w
		return nil
	})
	if err != nil {
		return UseResult{}, err
	}
	in.Query = query
	out, found, err := s.request(ctx, &row, method, address, in, body, func(secret string) error {
		switch {
		case (!sees || p.Agent != "" || p.Cred() != "") && tooShort(secret):
			return ErrTooShort
		case !sees && weakPassword(&row, secret):
			return ErrTooWeak
		}
		return nil
	})
	outcome := "no answer"
	switch {
	case err == nil:
		outcome = strconv.Itoa(out.Status)
	case !errors.Is(err, ErrUpstream):
		outcome = "not sent"
	}
	var refused error
	// Beacon's own, of a request that is made: whoever ended their credential meanwhile hides no answer with it
	werr := s.write(context.WithoutCancel(ctx), nil, func(st *state, _ who) error {
		it := st.item(id)
		if it == nil {
			return nil
		}
		address := cut(address, maxUseNoted)
		st.record(asker.innerEvent(via, "vault.item.use_result", it, method+" "+address+": "+outcome))
		// requests sent at once may all have begun before the first answer that held the secret
		if !it.UseSuspended.IsZero() && !st.itemAccess(asker, it).canSecrets() {
			refused = st.suspended(asker, it)
		}
		if !found {
			return nil
		}
		st.record(asker.innerEvent(via, "vault.item.use_reflected", it, method+" "+address))
		if !it.UseSuspended.IsZero() {
			return nil
		}
		next := *it
		next.UseSuspended = st.now
		return st.saveItem(&next)
	})
	switch {
	case refused != nil && err == nil:
		return UseResult{}, refused
	case werr != nil && found: // nobody would hear of it
		return UseResult{}, werr
	case werr != nil:
		// the record of the use is kept already: that its outcome could not be is for the log alone
		s.d.Log.WarnContext(ctx, "could not record what a use of a secret was answered", "err", werr)
	}
	return out, err
}

// suspended refuses it to w, who may use it and not read it, since an answer held its secret. An agent hears who can
// resume it.
func (st *state) suspended(w who, it *itemRow) error {
	if w.agent == nil {
		return ErrReflected
	}
	by := "a person or an agent who may manage it, in one of its collections,"
	if it.Owner != "" {
		by = "your owner, " + w.user + ", or an agent of theirs that may manage it"
	}
	return Refusal{Kind: ErrReflected, Text: "a service gave this item's secret back in an answer, so nobody who may not read it can use it in requests since " +
		it.UseSuspended.Format(time.RFC3339) + ": " + by + " can resume it, with Resume use on the item's page or POST /api/v1/vault/items/" + it.ID + "/use/resume"}
}

// ResumeUse ends the lock an answer that held the item's secret put on it (Use): those who may use the item and not
// read it do so again. It takes manage.
func (s *Service) ResumeUse(ctx context.Context, p store.Principal, via, id string) (Item, error) {
	var out Item
	err := s.write(ctx, &p, func(st *state, w who) error {
		it, err := st.seen(w, id)
		if err != nil {
			return err
		}
		if !st.itemAccess(w, it).canManage() {
			return w.lacks(PermManage)
		}
		if out = st.view(w, it); it.UseSuspended.IsZero() {
			return nil
		}
		next := *it
		next.UseSuspended = time.Time{}
		if err := st.saveItem(&next); err != nil {
			return err
		}
		st.record(w.innerEvent(via, "vault.item.use_resumed", it, ""))
		st.echo(w, "vault.item.use_resumed", it, via)
		out = st.view(w, &next)
		return nil
	})
	return out, err
}

// request sends the request with row's secret, once fit has nothing against it, and reads its answer. found: the
// answer held a secret.
func (s *Service) request(ctx context.Context, row *itemRow, method, address string, in UseInput, body useBody, fit func(secret string) error) (out UseResult, found bool, err error) {
	no := func(err error) (UseResult, bool, error) { return UseResult{}, false, err }
	c, err := s.unseal(row)
	if err != nil {
		return no(err)
	}
	takes, err := s.carry(row, &c, body, fit)
	if err != nil {
		return no(err)
	}
	if in.Query != "" {
		address += "?" + in.Query
	}
	filled, err := body.with(takes.values)
	if err != nil {
		return no(err)
	}
	var sent io.Reader
	if filled != "" {
		sent = strings.NewReader(filled)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, sent)
	if err != nil {
		return no(inputErr("the request address is not valid"))
	}
	usual := !body.marks() && !in.WithoutSecret // the secret goes in the item's own header
	for name, value := range in.Headers {
		if usual && headerKey(name) == headerKey(row.Summary.HeaderName) {
			return no(inputErr("the item's secret goes in the header " + row.Summary.HeaderName + ": leave it out"))
		}
		req.Header.Set(name, value)
	}
	if in.ContentType != "" {
		req.Header.Set("Content-Type", in.ContentType)
	} else if t := body.typeOf(); t != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", t)
	}
	switch h := row.Summary.HeaderName; {
	case !usual:
	case row.Type == TypeLogin:
		if strings.Contains(str(c.Login.Username), ":") {
			return no(inputErr("HTTP Basic takes no username with a colon; mark the place of the password in the body where the service takes it there"))
		}
		req.SetBasicAuth(str(c.Login.Username), str(c.Login.Password))
	case c.API == nil || str(c.API.Secret) == "":
		return no(inputErr("the item has no secret to send"))
	default:
		secret := str(c.API.Secret)
		if h == "" || strings.EqualFold(h, "Authorization") {
			h, secret = "Authorization", "Bearer "+secret
		}
		req.Header.Set(h, secret)
	}
	var secrets, codes []mask.Secret
	for _, v := range takes.secrets {
		if !tooShort(v) {
			secrets = append(secrets, mask.Secret{Value: v, Label: labelOf(row)})
		}
	}
	for _, v := range takes.codes {
		codes = append(codes, mask.Secret{Value: v, Label: labelOf(row)})
	}
	masks, spent := mask.New(secrets...), mask.New(codes...)
	res, err := s.http.Do(req)
	if errors.Is(err, errPrivateAddress) {
		return no(errPrivateAddress)
	}
	if err != nil {
		return no(ErrUpstream)
	}
	defer func() { _ = res.Body.Close() }()
	out = UseResult{Status: res.StatusCode}
	if out.Headers, found = answerHeaders(res.Header, masks, spent); !found {
		out.SetCookie, found = answerCookies(res.Header, masks)
	}
	if found {
		return UseResult{Status: res.StatusCode, Note: noteReflected}, true, nil
	}
	out.ContentType = store.CleanText(res.Header.Get("Content-Type"), 200, false)
	// so much more than is given back that a secret which begins before the cut is found whole
	most := maxUseBody + masks.Span()
	raw, rerr := io.ReadAll(io.LimitReader(res.Body, int64(most)+1))
	switch {
	case !textual(res.Header.Get("Content-Type")):
		out.Truncated = len(raw) > 0
		return out, false, nil
	case !readText(res.Header, raw):
		out.Truncated, out.Note = true, noteUnread
		return out, false, nil
	}
	ended := rerr == nil && len(raw) <= most
	text, found := masks.Answer(raw[:min(len(raw), most)], ended)
	if found {
		return UseResult{Status: res.StatusCode, Note: noteReflected}, true, nil
	}
	text = spent.Bytes(text)
	if out.Truncated = !ended || len(text) > maxUseBody; out.Truncated {
		text = text[:min(len(text), maxUseBody)]
	}
	out.Body = string(whole(text))
	return out, false, nil
}

// tooShort reports whether a secret has fewer characters than one that may be looked for in answers.
func tooShort(secret string) bool {
	return utf8.RuneCountInString(strings.TrimSpace(secret)) < shortestUse
}

// readText reports whether an answer's body is text a secret can be looked for in: UTF-8, by what its header
// says and by its bytes, and not compressed.
func readText(h http.Header, body []byte) bool {
	if enc := h.Get("Content-Encoding"); enc != "" && !strings.EqualFold(enc, "identity") {
		return false
	}
	for _, ct := range h.Values("Content-Type") {
		if _, params, err := mime.ParseMediaType(ct); err != nil && strings.Contains(strings.ToLower(ct), "charset") || !readable(params["charset"]) {
			return false
		}
	}
	return utf8.Valid(whole(body)) && !bytes.ContainsRune(body, 0)
}

// readable reports whether text in charset that is also UTF-8 is read as it was written: UTF-8 itself, and what
// has ASCII's characters in ASCII's places.
func readable(charset string) bool {
	switch strings.ToLower(charset) {
	case "", "utf-8", "utf8", "us-ascii", "ascii", "iso-8859-1", "latin1", "iso-8859-15", "windows-1252":
		return true
	}
	return false
}

// whole is b without the beginning of a character its end may have cut.
func whole(b []byte) []byte {
	for n := 1; n < utf8.UTFMax && n <= len(b); n++ {
		if c := b[len(b)-n]; utf8.RuneStart(c) {
			if !utf8.FullRune(b[len(b)-n:]) {
				return b[:len(b)-n]
			}
			break
		}
	}
	return b
}

// goneOnFrom are the headers of an answer a caller goes on from: what it holds, where the next page is, how much may
// still be asked (as the rate limits' names begin), and the session a sign-in answers in a header.
var goneOnFrom = []string{"link", "content-type", "location", "etag", "last-modified", "retry-after", "x-total-count", "x-request-id",
	"authorization", "x-auth-token", "x-subject-token", "x-csrf-token"}

// answerHeaders are the headers of an answer a caller goes on from, without the codes that were sent. The rest stay
// out. found: one of them holds a secret.
func answerHeaders(h http.Header, masks, codes *mask.Masker) (out map[string]string, found bool) {
	out = map[string]string{}
	for name, values := range h {
		lower := strings.ToLower(name)
		if !slices.Contains(goneOnFrom, lower) &&
			!strings.HasPrefix(lower, "ratelimit") && !strings.HasPrefix(lower, "x-ratelimit") && !strings.HasPrefix(lower, "x-rate-limit") {
			continue
		}
		value := strings.Join(values, ", ")
		if _, found := masks.Answer([]byte(value), true); found {
			return nil, true
		}
		out[name] = store.CleanText(codes.String(value), maxCookie, false)
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, false
}

// answerCookies are the cookies of an answer, each as the service set it. One that is longer than a browser would keep
// stays out. found: one of them holds a secret.
func answerCookies(h http.Header, masks *mask.Masker) (out []string, found bool) {
	for _, value := range h.Values("Set-Cookie") {
		if _, found := masks.Answer([]byte(value), true); found {
			return nil, true
		}
		if len(value) <= maxCookie && len(out) < maxCookies {
			out = append(out, store.CleanText(value, maxCookie, false))
		}
	}
	return out, false
}

func methodOf(it *itemRow) string {
	if it.Summary.Method == "" {
		return http.MethodGet
	}
	return it.Summary.Method
}

// methodsOf are the methods an API credential may be used with, its own first.
func methodsOf(it *itemRow) []string {
	out := []string{methodOf(it)}
	for _, m := range it.Summary.Methods {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

func textual(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return ct == ""
	}
	return strings.HasPrefix(mt, "text/") || strings.HasSuffix(mt, "json") || strings.HasSuffix(mt, "xml") ||
		mt == "application/x-www-form-urlencoded" || mt == "application/javascript"
}
