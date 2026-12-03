package vault

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

// Forwarded email aliases, as Bitwarden's username generator makes them: Beacon's server asks the
// person's email forwarding service for a new address with the API token they saved in their vault
// preferences, sealed like an item's secrets. The token never leaves Beacon but to that service, and no
// answer or error carries it. Only the services' own hosted addresses are asked, never one a person
// gives, so the server calls no address of anyone's choosing.

// UsernameForwarded is a username that is a new alias at the person's email forwarding service.
const UsernameForwarded = "forwarded"

// The forwarding services.
const (
	ForwardSimpleLogin  = "simplelogin"
	ForwardAddy         = "addy_io"
	ForwardFirefoxRelay = "firefox_relay"
	ForwardFastmail     = "fastmail"
	ForwardEmail        = "forward_email"
)

// forwarder is how Beacon asks a service for an alias.
type forwarder struct {
	name        string // as people know it
	base        string // its API's address
	needsDomain bool   // the person names the domain its addresses are made at
	create      func(ctx context.Context, s *Service, f forwarder, req aliasRequest) (string, error)
}

// aliasRequest is what an alias is made with: the token, the domain where the service needs one, the
// site it is for (a host name, or none) and the description, which says Beacon made it.
type aliasRequest struct {
	token, domain, site, description string
}

var forwarders = map[string]forwarder{
	ForwardSimpleLogin:  {name: "SimpleLogin", base: "https://app.simplelogin.io", create: simpleLogin},
	ForwardAddy:         {name: "addy.io", base: "https://app.addy.io", needsDomain: true, create: addy},
	ForwardFirefoxRelay: {name: "Firefox Relay", base: "https://relay.firefox.com/api", create: firefoxRelay},
	ForwardFastmail:     {name: "Fastmail", base: "https://api.fastmail.com", create: fastmail},
	ForwardEmail:        {name: "Forward Email", base: "https://api.forwardemail.net", needsDomain: true, create: forwardEmail},
}

// Forwarders lists the forwarding services, by name.
var Forwarders = []string{ForwardAddy, ForwardFastmail, ForwardFirefoxRelay, ForwardEmail, ForwardSimpleLogin}

// ErrForwarder is a forwarding service that would not make an alias.
var ErrForwarder = errors.New("the email forwarding service did not make an alias")

// forwarderErr is ErrForwarder, saying what the service said; never with the token.
type forwarderErr string

func (e forwarderErr) Error() string { return string(e) }
func (e forwarderErr) Unwrap() error { return ErrForwarder }

func forwarderContext(user, service string) string {
	return "beacon/vault/forwarder/v1\x00" + user + "\x00" + service
}

// forwarderRow is a person's account at a forwarding service: its API token, sealed and bound to the
// person and the service, and the domain addresses are made at where the service needs one.
type forwarderRow struct {
	Token  []byte `json:"token"`
	Domain string `json:"domain,omitempty"`
}

// ForwarderView is what the person's preferences say of a forwarding service: never the token.
type ForwarderView struct {
	Service     string `json:"service"`
	Name        string `json:"name"`
	TokenSet    bool   `json:"token_set"`
	Domain      string `json:"domain,omitempty"`
	NeedsDomain bool   `json:"needs_domain,omitempty"`
}

// ForwarderInput saves, replaces or removes a forwarding service's token and domain; what is left out
// stays, and an empty token removes the service (so does null in place of the whole input).
type ForwarderInput struct {
	Token  *string `json:"token,omitempty"`
	Domain *string `json:"domain,omitempty"`
}

func (r prefsRow) forwarders() []ForwarderView {
	out := make([]ForwarderView, 0, len(Forwarders))
	for _, name := range Forwarders {
		f := forwarders[name]
		row := r.Forwarders[name]
		out = append(out, ForwarderView{Service: name, Name: f.name, TokenSet: len(row.Token) > 0, Domain: row.Domain, NeedsDomain: f.needsDomain})
	}
	return out
}

// checkForwarders checks a change of forwarding services before anything is sealed.
func checkForwarders(in map[string]*ForwarderInput) error {
	for name, f := range in {
		if _, ok := forwarders[name]; !ok {
			return inputErr("forwarders are " + strings.Join(Forwarders, ", "))
		}
		if f == nil {
			continue
		}
		if f.Token != nil {
			t := strings.TrimSpace(*f.Token)
			if len(t) > 4096 || strings.ContainsFunc(t, func(r rune) bool { return r <= ' ' || r == 0x7f || r > unicode.MaxASCII }) {
				return inputErr("an API token is at most 4096 characters, without spaces or control characters")
			}
			f.Token = &t
		}
		if f.Domain != nil && strings.TrimSpace(*f.Domain) != "" {
			d, ok := emailDomain(*f.Domain)
			if !ok {
				return inputErr("domain is a domain such as example.com")
			}
			f.Domain = &d
		}
	}
	return nil
}

// setForwarders applies a checked change to r, sealing new tokens, and says what changed, without them.
func (s *Service) setForwarders(r *prefsRow, user string, in map[string]*ForwarderInput) ([]string, error) {
	var changed []string
	for _, name := range slices.Sorted(maps.Keys(in)) {
		f, svc := in[name], forwarders[name]
		old, had := r.Forwarders[name]
		if f == nil || f.Token != nil && *f.Token == "" {
			if had {
				delete(r.Forwarders, name)
				changed = append(changed, svc.name+": API token removed")
			}
			continue
		}
		next := old
		if f.Token != nil {
			box, err := secrets.SealValue(s.aead, []byte(*f.Token), forwarderContext(user, name))
			if err != nil {
				return nil, err
			}
			next.Token = box
			if had {
				changed = append(changed, svc.name+": API token replaced")
			} else {
				changed = append(changed, svc.name+": API token set")
			}
		}
		if f.Domain != nil && *f.Domain != old.Domain {
			next.Domain = strings.TrimSpace(*f.Domain)
			changed = append(changed, svc.name+": domain "+cmpOr(next.Domain, "none"))
		}
		switch {
		case len(next.Token) == 0:
			return nil, inputErr("give " + svc.name + "'s API token")
		case svc.needsDomain && next.Domain == "":
			return nil, inputErr(svc.name + " needs the domain to make addresses at")
		}
		if r.Forwarders == nil {
			r.Forwarders = map[string]forwarderRow{}
		}
		r.Forwarders[name] = next
	}
	return changed, nil
}

// GenerateFor makes a password, a passphrase or a username after the owners' policies, as Generate
// does; a forwarded email alias (username_type forwarded) is asked of the person's forwarding service.
func (s *Service) GenerateFor(ctx context.Context, p store.Principal, via string, in GeneratorInput) (Generated, error) {
	in = s.Policies().ApplyGenerator(in)
	if in.Type != "username" || in.UsernameType != UsernameForwarded {
		return Generate(in)
	}
	return s.forward(ctx, p, via, in.Forwarder, in.Website)
}

// forward asks the person's forwarding service for a new alias, recording it first. People only, with
// the vault unlocked in the console.
func (s *Service) forward(ctx context.Context, p store.Principal, via, service, website string) (Generated, error) {
	if !p.Person() || p.Device() {
		return Generated{}, ErrDenied
	}
	f, ok := forwarders[service]
	if !ok {
		return Generated{}, inputErr("forwarder is one of " + strings.Join(Forwarders, ", "))
	}
	site := ""
	if website = strings.TrimSpace(website); website != "" {
		if site, _ = hostOf(website); site == "" || !lineOK(website, 2000) {
			return Generated{}, inputErr("website is an address such as https://example.com")
		}
	}
	if Lockable(p) {
		if err := s.unlocked(p); err != nil {
			return Generated{}, err
		}
	}
	if err := s.limits.take("forward:"+p.Key(), 20, 10*time.Minute); err != nil {
		return Generated{}, err
	}
	var row forwarderRow
	var user string
	err := s.write(ctx, &p, func(st *state, w who) error {
		if !w.person() {
			return ErrDenied
		}
		row, user = st.prefsOf(w.user).Forwarders[service], w.user
		if len(row.Token) == 0 {
			return inputErr(f.name + " has no API token: save yours with the generator first")
		}
		detail := f.name
		if site != "" {
			detail += " for " + site
		}
		st.record(w.event(via, "vault.generate.alias", w.user, detail))
		return nil
	})
	if err != nil {
		return Generated{}, err
	}
	token, err := secrets.UnsealValue(s.aead, row.Token, forwarderContext(user, service))
	if err != nil {
		return Generated{}, ErrState
	}
	defer clear(token)
	description := "Generated by Beacon"
	if site != "" {
		description += " for " + site
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	f.base = s.forwarderBase(service, f.base)
	address, err := f.create(ctx, s, f, aliasRequest{token: string(token), domain: row.Domain, site: site, description: description})
	if err != nil {
		var fe forwarderErr
		if errors.As(err, &fe) {
			return Generated{}, forwarderErr(strings.ReplaceAll(string(fe), string(token), "…"))
		}
		return Generated{}, forwarderErr(f.name + " could not be reached")
	}
	address = strings.TrimSpace(address)
	if at := strings.LastIndexByte(address, '@'); at < 1 || !lineOK(address, 320) || strings.ContainsAny(address, " <>\"") || strings.Contains(address, string(token)) {
		return Generated{}, forwarderErr(f.name + " answered without an address")
	} else if _, ok := emailDomain(address[at+1:]); !ok {
		return Generated{}, forwarderErr(f.name + " answered without an address")
	}
	return Generated{Value: address}, nil
}

// forwarderBase is a service's address: base, unless tests set another.
func (s *Service) forwarderBase(service, base string) string {
	if b := s.d.ForwarderBase[service]; b != "" {
		return strings.TrimSuffix(b, "/")
	}
	return base
}

// call sends body (JSON, or none) to a service with the headers given and decodes a JSON answer into out.
// A refusal says what the service said, cut short and without control characters.
func (s *Service) call(ctx context.Context, f forwarder, method, address string, headers map[string]string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Beacon")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return forwarderErr(f.name + " refused the API token: save a new one with the generator")
	case res.StatusCode == http.StatusTooManyRequests:
		return forwarderErr(f.name + " is limiting how many aliases are made; try again later")
	case res.StatusCode >= 300:
		msg := fmt.Sprintf("%s refused to make an alias (HTTP %d)", f.name, res.StatusCode)
		if said := serviceSaid(raw); said != "" {
			msg += ": " + said
		}
		return forwarderErr(msg)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return forwarderErr(f.name + " answered without an address")
	}
	return nil
}

// serviceSaid is the message in a service's refusal, as the services write them ({"error"}, {"message"},
// {"detail"}, a JSON string or plain text), at most 200 characters of one line.
func serviceSaid(raw []byte) string {
	var said string
	var obj struct {
		Error     any    `json:"error"`
		Message   string `json:"message"`
		Detail    string `json:"detail"`
		ErrorCode string `json:"error_code"`
	}
	switch {
	case json.Unmarshal(raw, &obj) == nil:
		e, _ := obj.Error.(string)
		said = strings.Join(slices.DeleteFunc([]string{e, obj.Message, obj.Detail, obj.ErrorCode}, func(x string) bool { return x == "" }), ": ")
	case json.Unmarshal(raw, &said) == nil:
	case !bytes.Contains(raw, []byte("<")):
		said = string(raw)
	}
	return oneLine(said)
}

// oneLine is text from a service as one line of at most 200 characters, without control characters.
func oneLine(text string) string {
	if !utf8.ValidString(text) {
		return ""
	}
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }), " ")
	if r := []rune(text); len(r) > 200 {
		text = string(r[:200]) + "…"
	}
	return text
}

// cut is s at most n characters long.
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// SimpleLogin: POST /api/alias/random/new?hostname=..., the key in "Authentication", a note.
func simpleLogin(ctx context.Context, s *Service, f forwarder, req aliasRequest) (string, error) {
	address := f.base + "/api/alias/random/new"
	if req.site != "" {
		address += "?" + url.Values{"hostname": {req.site}}.Encode()
	}
	var out struct {
		Alias string `json:"alias"`
		Email string `json:"email"`
	}
	err := s.call(ctx, f, http.MethodPost, address, map[string]string{"Authentication": req.token}, map[string]string{"note": req.description}, &out)
	return cmpOr(out.Alias, out.Email), err
}

// addy.io: POST /api/v1/aliases with a bearer token, at the person's domain.
func addy(ctx context.Context, s *Service, f forwarder, req aliasRequest) (string, error) {
	var out struct {
		Data struct {
			Email string `json:"email"`
		} `json:"data"`
	}
	err := s.call(ctx, f, http.MethodPost, f.base+"/api/v1/aliases", map[string]string{"Authorization": "Bearer " + req.token},
		map[string]string{"domain": req.domain, "description": cut(req.description, 200)}, &out)
	return out.Data.Email, err
}

// Firefox Relay: POST /v1/relayaddresses/ with "Token" authorisation.
func firefoxRelay(ctx context.Context, s *Service, f forwarder, req aliasRequest) (string, error) {
	var out struct {
		FullAddress string `json:"full_address"`
	}
	body := map[string]any{"enabled": true, "description": cut(req.description, 64), "generated_for": cut(req.site, 255)}
	err := s.call(ctx, f, http.MethodPost, f.base+"/v1/relayaddresses/", map[string]string{"Authorization": "Token " + req.token}, body, &out)
	return out.FullAddress, err
}

// fastmailMasked is Fastmail's masked email capability in JMAP.
const fastmailMasked = "https://www.fastmail.com/dev/maskedemail"

// Fastmail: the JMAP session names the account, then MaskedEmail/set makes an enabled masked address.
func fastmail(ctx context.Context, s *Service, f forwarder, req aliasRequest) (string, error) {
	auth := map[string]string{"Authorization": "Bearer " + req.token}
	var session struct {
		PrimaryAccounts map[string]string `json:"primaryAccounts"`
	}
	if err := s.call(ctx, f, http.MethodGet, f.base+"/jmap/session", auth, nil, &session); err != nil {
		return "", err
	}
	account := session.PrimaryAccounts[fastmailMasked]
	if account == "" {
		return "", forwarderErr("Fastmail's API token does not allow masked email: make one with Masked Email switched on")
	}
	create := map[string]any{"state": "enabled", "description": req.description}
	if req.site != "" {
		create["forDomain"] = "https://" + req.site
	}
	body := map[string]any{
		"using":       []string{"urn:ietf:params:jmap:core", fastmailMasked},
		"methodCalls": []any{[]any{"MaskedEmail/set", map[string]any{"accountId": account, "create": map[string]any{"new-masked-email": create}}, "0"}},
	}
	var out struct {
		MethodResponses []json.RawMessage `json:"methodResponses"`
	}
	if err := s.call(ctx, f, http.MethodPost, f.base+"/jmap/api/", auth, body, &out); err != nil {
		return "", err
	}
	var first []json.RawMessage
	if len(out.MethodResponses) == 0 || json.Unmarshal(out.MethodResponses[0], &first) != nil || len(first) < 2 {
		return "", forwarderErr("Fastmail answered without an address")
	}
	var name string
	var result struct {
		Type        string `json:"type"`
		Description string `json:"description"`
		Created     map[string]struct {
			Email string `json:"email"`
		} `json:"created"`
		NotCreated map[string]struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"notCreated"`
	}
	if json.Unmarshal(first[0], &name) != nil || json.Unmarshal(first[1], &result) != nil {
		return "", forwarderErr("Fastmail answered without an address")
	}
	if no, ok := result.NotCreated["new-masked-email"]; ok || name == "error" {
		if !ok {
			no.Type, no.Description = result.Type, result.Description
		}
		msg := "Fastmail refused to make a masked address"
		if said := oneLine(strings.Trim(no.Type+": "+no.Description, ": ")); said != "" {
			msg += ": " + said
		}
		return "", forwarderErr(msg)
	}
	return result.Created["new-masked-email"].Email, nil
}

// Forward Email: POST /v1/domains/{domain}/aliases, the token as Basic authentication's user name.
func forwardEmail(ctx context.Context, s *Service, f forwarder, req aliasRequest) (string, error) {
	var out struct {
		Name   string          `json:"name"`
		Domain json.RawMessage `json:"domain"`
	}
	body := map[string]string{"description": req.description}
	if req.site != "" {
		body["labels"] = req.site
	}
	auth := map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(req.token+":"))}
	if err := s.call(ctx, f, http.MethodPost, f.base+"/v1/domains/"+url.PathEscape(req.domain)+"/aliases", auth, body, &out); err != nil {
		return "", err
	}
	domain := req.domain
	var d struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(out.Domain, &d) == nil && d.Name != "" {
		domain = d.Name
	}
	if out.Name == "" {
		return "", forwarderErr("Forward Email answered without an address")
	}
	return out.Name + "@" + domain, nil
}
