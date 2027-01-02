package secevents

import (
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// What a machine sends is untrusted text, and a command line or a path may hold a secret. Before anything is
// kept, judged or told, every event is made what Beacon shows: its kind and its choices are checked, secrets
// are taken out (masked), and every text is cleaned as text from outside Beacon is (store.CleanText: no
// terminal escapes, control or invisible characters, one line) and cut to a length.
//
// Secrets are taken out twice. The values Beacon itself gave to a command on that machine a while ago are
// found as internal/mask finds them in what a command prints, and become their labels. What Beacon cannot
// know is found by its form: the value of an option or a variable whose name says that it is a secret, the
// password in a URL, a bearer token, a private key and the tokens of well-known services. Those become
// [secret]. A secret in another form is not found: the collector's command lines are kept only as long as the
// retention says, and are shown to whoever may read the machine's command records.

// The lengths texts are cut to, in characters.
const (
	maxName    = 64  // a user, a process's name, a method, a service, an owner
	maxAddress = 64  // an address that does not parse
	maxText    = 512 // a command line, a path
)

// future is how far ahead of Beacon's clock a machine's may be before its time is not believed.
const future = 5 * time.Minute

// secretMark stands where a secret was that is known by its form.
const secretMark = "[secret]"

// cleaned is an event as it is kept, and the address a login came from when it is one.
type cleaned struct {
	targets.Event
	addr  netip.Addr // of Source, when it parses
	clock bool       // its time is Beacon's, the machine's being none or ahead
}

// idOf is an event's id as it is kept: itself when it is at most 64 letters, digits and . _ : + / = -, and
// else a digest of it, so that whatever a machine sends as one is a short word that means nothing to whoever
// reads or searches it.
func idOf(id string) string {
	if id == "" || idRe.MatchString(id) {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:16])
}

var idRe = regexp.MustCompile(`^[A-Za-z0-9._:+/=-]{1,64}$`)

// clean makes e what is kept, or says why it is not: "invalid" for what is no event of a known kind, "old"
// for one from before what is kept.
func clean(e targets.Event, now time.Time, keep time.Duration, masks *mask.Masker) (cleaned, string) {
	text := func(s string, limit int) string { return store.CleanText(shapes(masks.String(s)), limit, false) }
	out := cleaned{Event: targets.Event{Kind: e.Kind, At: e.At.UTC().Round(0), ID: idOf(e.ID)}}
	if e.At.IsZero() || e.At.After(now.Add(future)) {
		out.At, out.clock = now.UTC(), true
	}
	if keep > 0 && out.At.Before(now.Add(-keep)) {
		return out, "old"
	}
	switch e.Kind {
	case targets.EventLogin:
		if e.Result != "accepted" && e.Result != "failed" {
			return out, "invalid"
		}
		out.Result, out.User, out.Method, out.Service = e.Result, text(e.User, maxName), text(e.Method, maxName), text(e.Service, maxName)
		out.CertCA = text(e.CertCA, 100)
		if a, ok := address(e.Source); ok {
			out.addr, out.Source = a, a.String()
		} else {
			out.Source = text(e.Source, maxAddress)
		}
	case targets.EventProcess:
		out.PID, out.PPID, out.DeletedExe = max(e.PID, 0), max(e.PPID, 0), e.DeletedExe
		out.User, out.Comm, out.Parent = text(e.User, maxName), text(e.Comm, maxName), text(e.Parent, maxName)
		out.Exe = text(e.Exe, maxText)
		out.Cmdline = store.CleanText(shapes(arguments(masks.String(e.Cmdline))), maxText, false)
		if out.Exe == "" && out.Comm == "" {
			return out, "invalid"
		}
	case targets.EventPort:
		if e.Change != "opened" && e.Change != "closed" || e.Protocol != "tcp" && e.Protocol != "udp" || e.Port < 1 || e.Port > 65535 {
			return out, "invalid"
		}
		out.Change, out.Protocol, out.Port, out.Process = e.Change, e.Protocol, e.Port, text(e.Process, maxName)
		out.Initial = e.Initial && e.Change == "opened"
		if a, ok := address(e.Address); ok {
			out.addr, out.Address = a, a.String()
		} else {
			out.Address = text(e.Address, maxAddress)
		}
	case targets.EventFile:
		out.Path = text(e.Path, maxText)
		if e.Change != "created" && e.Change != "modified" && e.Change != "deleted" || out.Path == "" {
			return out, "invalid"
		}
		out.Change, out.Mode, out.Owner = e.Change, text(e.Mode, 16), text(e.Owner, maxName)
		if sha256Re.MatchString(e.SHA256) {
			out.SHA256 = strings.ToLower(e.SHA256)
		}
	default:
		out.Kind = ""
		return out, "invalid"
	}
	return out, ""
}

var sha256Re = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// address reads an address as sshd and /proc write one: alone, in brackets, with a zone.
func address(s string) (netip.Addr, bool) {
	s = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(s), "["), "]")
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, false
	}
	return a.Unmap().WithZone(""), true
}

// ---- secrets known by their form

// shaped are secrets that say what they are wherever they stand: the password in a URL, what follows
// Authorization or Bearer, a private key, and the tokens of services that give theirs a prefix (Beacon's own
// among them).
var shaped = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*:/{1,2}[^/\s:@]*):[^@\s/]+@`), "${1}:" + secretMark + "@"},
	{regexp.MustCompile(`(?i)(authorization\s*[:=]\s*(?:bearer|basic|token|digest)?\s*)[^\s'"]+`), "${1}" + secretMark},
	{regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{16,}`), "${1}" + secretMark},
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*`), secretMark},
	{regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), secretMark},
	{regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}|glpat-[A-Za-z0-9_-]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|sk-[A-Za-z0-9_-]{20,})`), secretMark},
	{regexp.MustCompile(`\blb[tcdkr]_[A-Za-z0-9_-]{16,}`), secretMark},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), secretMark},
}

func shapes(s string) string {
	for _, f := range shaped {
		s = f.re.ReplaceAllString(s, f.with)
	}
	return s
}

// secretWords are the words that say, in the name of an option or a variable, that its value is a secret;
// secretPairs those that say so together (api key, access_key).
var (
	secretWords = map[string]bool{"password": true, "passwd": true, "passphrase": true, "pwd": true, "secret": true,
		"secrets": true, "token": true, "apikey": true, "credential": true, "credentials": true, "authorization": true}
	secretPairs = map[string]bool{"api key": true, "access key": true, "private key": true, "secret key": true, "auth key": true, "auth token": true}
)

var wordRe = regexp.MustCompile(`[A-Za-z0-9]+`)

// named reports whether the name of an option or a variable says that its value is a secret.
func named(name string) bool {
	words := wordRe.FindAllString(strings.ToLower(name), -1)
	for i, w := range words {
		// pass says so at the end of a name alone: --pass, not --pass-through
		if secretWords[w] || i > 0 && secretPairs[words[i-1]+" "+w] || w == "pass" && i == len(words)-1 {
			return true
		}
	}
	return false
}

var variableRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// takesPassword are the programs whose -pVALUE is a password, as mysql's is.
var takesPassword = map[string]bool{"mysql": true, "mysqldump": true, "mysqladmin": true, "mysqlsh": true, "mariadb": true,
	"mariadb-dump": true, "mariadb-admin": true, "mycli": true}

// arguments takes the secrets out of a command line by what its arguments are: the value of an option or a
// variable named for a secret, given with = or as the next argument; the password of -u USER:PASSWORD; the
// -pPASSWORD of mysql and its kin. The arguments are those the kernel keeps apart (NUL), or, in a line
// joined by spaces, the words.
func arguments(line string) string {
	var args []string
	if strings.ContainsRune(line, 0) {
		args = strings.Split(strings.TrimRight(line, "\x00"), "\x00")
	} else {
		args = strings.Fields(line)
	}
	next, user := false, false
	program := ""
	for i, a := range args {
		hide, login := next, user
		next, user = false, false
		switch {
		case i == 0:
			program = a[strings.LastIndexByte(a, '/')+1:]
		case hide && !strings.HasPrefix(a, "-"):
			args[i] = secretMark
		case login && strings.Contains(a, ":"):
			name, _, _ := strings.Cut(a, ":")
			args[i] = name + ":" + secretMark
		case strings.HasPrefix(a, "-"):
			name, value, given := strings.Cut(a, "=")
			switch {
			case given && value != "" && named(name):
				args[i] = name + "=" + secretMark
			case given && variableRe.MatchString(value) && named(value[:strings.IndexByte(value, '=')]): // --env=NAME=VALUE
				args[i] = name + "=" + value[:strings.IndexByte(value, '=')+1] + secretMark
			case !given && named(name):
				next = true
			case a == "-u" || a == "--user" || a == "--proxy-user":
				user = true
			case takesPassword[program] && strings.HasPrefix(a, "-p") && len(a) > 2 && !strings.HasPrefix(a, "--"):
				args[i] = "-p" + secretMark
			}
		case variableRe.MatchString(a):
			name, value, _ := strings.Cut(a, "=")
			if value != "" && named(name) {
				args[i] = name + "=" + secretMark
			}
		}
	}
	return strings.Join(args, " ")
}
