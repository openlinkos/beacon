package sshgate

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/store"
)

// A command and a file written may use secrets of the vault their caller never sees. The vault gives the
// values once the session has its id, so that its record of the use names the session; from then on all that the
// machine sends goes through the session's masker before it is kept or answered: into the recording, the
// transcript, a job's output, the diff of a file.
//
// What the caller sent (the command, its standard input, a file's content) is recorded as they wrote it, with a
// secret's label where the secret went. Nobody looks for the values in it: the caller knows what they wrote, and
// a record that hid a value there would tell them which of their guesses it is.
//
// The values reach the machine on the command's standard input, before the command's own, since sshd takes
// no environment from its client unless it is told to, and what is on a command line every account of the
// machine can read. A short sh script (lender) reads them and gives them to the command as the caller
// asked: in variables of its environment, in files only its account reads, removed once it has ended, or as
// its standard input.

var (
	// ErrNoSecrets is a use of secrets where there is no way to give one without it being seen: a Telnet
	// device, on which every line is typed and shown.
	ErrNoSecrets = errors.New("secrets go into commands and files over SSH only")
	// ErrNoVault is a use of secrets while there is no vault.
	ErrNoVault = errors.New("the vault is not available")
)

// SecretRefusal is the vault's refusal of a secret, with the status and the code the API answers it with.
type SecretRefusal struct {
	Status int
	Code   string
	Err    error
}

func (r *SecretRefusal) Error() string { return r.Err.Error() }
func (r *SecretRefusal) Unwrap() error { return r.Err }

// SecretRef puts a field of a vault item (its own secret when no field is named) into a command: in the
// environment variable Env, in a temporary file whose path is in the environment variable File, or as the
// command's standard input.
type SecretRef struct {
	ID    string `json:"id" jsonschema:"the item id from list_secrets"`
	Field string `json:"field,omitempty" jsonschema:"password, username, totp (the current code), private_key, secret or a custom field's name; left out, the item's main secret"`
	Env   string `json:"env,omitempty" jsonschema:"the environment variable to put it in"`
	File  string `json:"file,omitempty" jsonschema:"the variable that gets the path of a temporary file with it, gone when the command ends"`
	Stdin bool   `json:"stdin,omitempty" jsonschema:"true: it is the command's standard input"`
}

// SecretFill puts a field of a vault item where a file's content says {{secret:NAME}}.
type SecretFill struct {
	ID    string `json:"id" jsonschema:"the item id from list_secrets"`
	Field string `json:"field,omitempty" jsonschema:"as run_command's; left out, the item's main secret"`
	Name  string `json:"name" jsonschema:"fills {{secret:NAME}}"`
}

// SecretField is a field of a vault item to use.
type SecretField struct{ Item, Field string }

// SecretPlace is where secrets are used: a session on a machine, for "a command" or "a file"; Run and
// Reason are the session's.
type SecretPlace struct{ Machine, Session, For, Run, Reason string }

// SecretValue is a field's value, with what the records may say of it.
type SecretValue struct {
	Used  store.UsedSecret
	Value string
}

// SecretSource is the vault for one caller.
type SecretSource interface {
	// Check refuses what Lend would, before there is a session.
	Check(want []SecretField) error
	// Lend records the use and gives the values, in the order asked, with what to mask.
	Lend(ctx context.Context, at SecretPlace, want []SecretField) ([]SecretValue, *mask.Masker, error)
}

const maxSecrets = 20

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,99}$`)

// lending is the vault's part in one run: which secrets, and what to do with them once they are there.
type lending struct {
	source SecretSource
	want   []SecretField
	as     []string // how each is given, as the record says it
	what   string
	place  func(values []SecretValue, masks *mask.Masker) (placed, error)
	// scrub, when set, is given all that the run printed on stdout, masked, before any of it is kept.
	scrub func([]byte) []byte
	// taken is told of the masker before the run starts.
	taken func(*mask.Masker)
}

// placed is how a run goes with its secrets: its command when it is another one, its standard input and what
// the record keeps of that. Of one with secrets in files, dir is the name of their directory, cleanup the
// command that removes it when the run is cut short, and guard the one that does when the connection breaks.
type placed struct {
	command string
	stdin   []byte
	kept    []byte
	dir     string
	cleanup string
	guard   string
}

// maskedOutput takes what a command given secrets prints to where it is kept, without them: to the transcript
// each of its two outputs by itself, and to the recording, whoever watches and a job's output both as they came.
type maskedOutput struct {
	s   *session
	tap func(p []byte, stderr bool)
	// scrub, when set, is given all of stdout, masked, before any of it is kept.
	scrub func([]byte) []byte

	mu       sync.Mutex
	each     [2]*mask.Stream // streamOut and streamErr
	both     *mask.Stream
	unscrubb []byte
}

func (o *maskedOutput) write(p []byte, stderr bool) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.open()
	stream := streamOut
	if stderr {
		stream = streamErr
	}
	text := o.each[stream].Next(p)
	if o.scrub != nil && !stderr {
		if len(o.unscrubb)+len(text) > maxRecording {
			return errUnrecorded
		}
		o.unscrubb = append(o.unscrubb, text...)
		return nil
	}
	o.transcribe(stream, text)
	return o.record(o.both.Pieces(p, stream, o.s.g.now()))
}

func (o *maskedOutput) open() {
	if o.both == nil {
		o.each, o.both = [2]*mask.Stream{o.s.mask.Stream(), o.s.mask.Stream()}, o.s.mask.Stream()
	}
}

// end keeps what is held back until a secret could be told from it.
func (o *maskedOutput) end() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.open()
	last := o.each[streamOut].Rest()
	var scrubbed []mask.Piece
	if o.scrub != nil {
		last = o.scrub(append(o.unscrubb, last...))
		scrubbed = o.both.Pieces(last, streamOut, o.s.g.now())
	}
	o.transcribe(streamOut, last)
	o.transcribe(streamErr, o.each[streamErr].Rest())
	return o.record(append(scrubbed, o.both.Last()...))
}

func (o *maskedOutput) transcribe(stream int, text []byte) {
	o.s.mu.Lock()
	defer o.s.mu.Unlock()
	o.s.keep(map[int]*strings.Builder{streamOut: &o.s.stdout, streamErr: &o.s.stderr}[stream], text)
}

func (o *maskedOutput) record(pieces []mask.Piece) error {
	cast, _, _ := o.s.parts()
	for _, p := range pieces {
		if !cast.passed(p.From, p.Text, p.At) {
			o.s.halt()
			return errUnrecorded
		}
		o.s.out.Add(int64(len(p.Text)))
		if o.tap != nil {
			o.tap(p.Text, p.From == streamErr)
		}
	}
	return nil
}

// commandSecrets checks how a command asks for its secrets, and with the vault that it may have them.
func (in RunInput) commandSecrets(command string) (*lending, error) {
	if len(in.Secrets) == 0 {
		return nil, nil //nolint:nilnil // a command without secrets
	}
	if len(in.Secrets) > maxSecrets {
		return nil, fmt.Errorf("%w: a command takes at most %d secrets", ErrBadInput, maxSecrets)
	}
	var names []string
	stdin := false
	l := &lending{source: in.Vault, what: "a command"}
	for _, r := range in.Secrets {
		ways := 0
		for _, is := range []bool{r.Env != "", r.File != "", r.Stdin} {
			if is {
				ways++
			}
		}
		name := r.Env + r.File
		switch {
		case r.ID == "":
			return nil, fmt.Errorf("%w: a secret names the vault item it is of (id)", ErrBadInput)
		case ways != 1:
			return nil, fmt.Errorf("%w: a secret goes to one of env, file and stdin", ErrBadInput)
		case !r.Stdin && (!envName.MatchString(name) || strings.HasPrefix(name, "_beacon_")):
			return nil, fmt.Errorf("%w: %q is no name for an environment variable", ErrBadInput, short(name, 100))
		case !r.Stdin && slices.Contains(names, name):
			return nil, fmt.Errorf("%w: two secrets go to the variable %s", ErrBadInput, name)
		case r.Stdin && (stdin || in.Stdin != ""):
			return nil, fmt.Errorf("%w: the command has one standard input: one secret, or stdin", ErrBadInput)
		}
		if r.Stdin {
			stdin = true
		} else {
			names = append(names, name)
		}
		if l.want = append(l.want, SecretField{r.ID, r.Field}); r.Stdin {
			name = "stdin"
		}
		l.as = append(l.as, name)
	}
	refs := slices.Clone(in.Secrets)
	l.place = func(values []SecretValue, masks *mask.Masker) (placed, error) {
		return placeInCommand(command, in.Stdin, refs, values, masks), nil
	}
	return l, l.check()
}

func (l *lending) check() error {
	if l.source == nil {
		return ErrNoVault
	}
	return l.source.Check(l.want)
}

// open takes the secrets from the vault for session s, which masks them from here on.
func (l *lending) open(ctx context.Context, s *session) (placed, error) {
	values, masks, err := l.source.Lend(ctx, SecretPlace{Machine: s.rec.Machine, Session: s.rec.ID, For: l.what, Run: s.rec.Run, Reason: s.rec.Reason}, l.want)
	if err != nil {
		return placed{}, err
	}
	s.mask = masks
	for i, v := range values {
		if v.Used.As = l.as[i]; !slices.Contains(s.used, v.Used) {
			s.used = append(s.used, v.Used)
		}
	}
	if l.taken != nil {
		l.taken(masks)
	}
	return l.place(values, masks)
}

// checkedSource is a source that has checked what is asked of it already: a job's, for each of its machines.
type checkedSource struct{ SecretSource }

func (checkedSource) Check([]SecretField) error { return nil }

// placeInCommand is how command is run with values, each where its ref says. What the values are, and how
// long, is on its standard input alone.
func placeInCommand(command, stdin string, refs []SecretRef, values []SecretValue, masks *mask.Masker) placed {
	var head, vars, files strings.Builder
	tail, kept, dir := stdin, stdin, "beacon-"+randomName()
	for i, r := range refs {
		v := values[i].Value
		if r.Stdin {
			tail, kept = v, masks.String(v)
			continue
		}
		fmt.Fprintf(&head, "%d\n%s\n", strings.Count(v, "\n")+1, v)
		if r.Env != "" {
			fmt.Fprintf(&vars, "%s=$_beacon_%d; export %s\n", r.Env, i, r.Env)
		} else {
			fmt.Fprintf(&files, "_beacon_file \"$_beacon_%d\" %d || _beacon_fail 'could not write the file of a secret'\n", i, i)
			fmt.Fprintf(&vars, "%s=$_beacon_dir/%d; export %s\n", r.File, i, r.File)
		}
	}
	out := placed{command: command, stdin: []byte(tail), kept: []byte(kept)}
	if head.Len() == 0 {
		return out
	}
	var body strings.Builder
	body.WriteString(lender)
	for i, r := range refs {
		if !r.Stdin {
			fmt.Fprintf(&body, "_beacon_take || _beacon_fail 'the secrets did not come whole'; _beacon_%d=$_beacon_v\n", i)
		}
	}
	if files.Len() > 0 {
		body.WriteString(lendFiles + files.String())
		// in a shell of their own the command's variables, PATH or IFS say, do not reach what removes the files
		body.WriteString("(\n" + vars.String() + "exec \"$_beacon_sh\" -c \"$1\"\n)\nexit $?")
		out.command = script(body.String(), command, dir)
		out.dir, out.cleanup, out.guard = dir, script(removeFiles, dir), script(watchFiles, dir)
	} else {
		body.WriteString(vars.String() + `exec "$_beacon_sh" -c "$1"`)
		out.command = script(body.String(), command)
	}
	out.stdin = append([]byte(head.String()), tail...)
	return out
}

func randomName() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// lender begins the script that gives a command its secrets: $1 is the command, for the account's own
// shell, as sshd runs one. A value comes as how many lines it has and those lines, read with read alone,
// which takes no more of the input than its line and starts no process whose arguments could be seen. None
// of the script's own variables is exported.
const lender = `_beacon_sh=${SHELL:-/bin/sh}
_beacon_fail() { echo "beacon: $1; the command was not run" >&2; exit 126; }
_beacon_take() {
	IFS= read -r _beacon_n || return 1
	_beacon_v= _beacon_i=0
	while [ "$_beacon_i" -lt "$_beacon_n" ]; do
		IFS= read -r _beacon_l || return 1
		if [ "$_beacon_i" -gt 0 ]; then _beacon_v="$_beacon_v
$_beacon_l"; else _beacon_v=$_beacon_l; fi
		_beacon_i=$((_beacon_i + 1))
	done
}
`

// fileDirs are the directories a file of a secret may be in, in memory where the machine has such a place.
const fileDirs = `"${XDG_RUNTIME_DIR:-}" /dev/shm "${TMPDIR:-}" /tmp`

// lendFiles makes the directory $2 that only the account may open, removed when the script ends, and says
// how a value becomes a file there: awk has it from its environment, since a shell's printf may be a program
// of its own.
const lendFiles = `_beacon_dir=
for _beacon_b in ` + fileDirs + `; do
	if [ -n "$_beacon_b" ] && [ -d "$_beacon_b" ] && (umask 077 && mkdir "$_beacon_b/$2") 2>/dev/null; then _beacon_dir=$_beacon_b/$2; break; fi
done
[ -n "$_beacon_dir" ] || _beacon_fail 'there is no directory for the file of a secret'
trap 'rm -rf "$_beacon_dir"' EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
_beacon_file() { (umask 077 && _beacon_v=$1 awk 'BEGIN { ORS = ""; print ENVIRON["_beacon_v"] }' > "$_beacon_dir/$2"); }
`

// removeFiles removes the directory $1 of a command that was killed before it could.
const removeFiles = `for b in ` + fileDirs + `; do if [ -n "$b" ] && [ -d "$b/$1" ]; then rm -rf "$b/$1" || exit 1; fi; done`

// watchFiles removes the directory $1 when the connection closes, which ends its standard input: a command goes
// on when that happens, or is killed before it could. A line instead says that the command has ended and removed its files
// itself. What it was making as the connection closed goes the second time.
const watchFiles = `trap '' HUP
read -r x && exit 0
(` + removeFiles + `)
sleep 2
` + removeFiles

// guardFiles starts watch, watchFiles, on a machine before the command whose files it is for. over tells it that the
// command has ended. A machine that takes one session a connection has none: its command removes its files as it ends.
func guardFiles(cl *ssh.Client, watch string) (over func()) {
	none := func() {}
	sess, err := cl.NewSession()
	if err != nil {
		return none
	}
	in, err := sess.StdinPipe()
	if err == nil {
		err = sess.Start(watch)
	}
	if err != nil {
		_ = sess.Close()
		return none
	}
	return func() {
		_, _ = io.WriteString(in, "\n")
		_ = sess.Close()
	}
}

// removeWait bounds how long the files of a command cut short may take to remove.
const removeWait = 5 * time.Second

// removeLent runs a cleanup over the connection of a command that was cut short, and reports whether it is done.
func removeLent(cl *ssh.Client, cleanup string) bool {
	done := make(chan bool, 1)
	go func() {
		sess, err := cl.NewSession()
		if err != nil {
			done <- false
			return
		}
		defer func() { _ = sess.Close() }()
		done <- sess.Run(cleanup) == nil
	}()
	select {
	case ok := <-done:
		return ok
	case <-time.After(removeWait):
		return false
	}
}

// keptReader sends data once keep has recorded kept, which stands for it in the record.
type keptReader struct {
	data io.Reader
	kept []byte
	keep func([]byte) bool
}

func (r *keptReader) Read(p []byte) (int, error) {
	for len(r.kept) > 0 {
		n := min(len(r.kept), 32<<10)
		if !r.keep(r.kept[:n]) {
			return 0, errUnrecorded
		}
		r.kept = r.kept[n:]
	}
	return r.data.Read(p)
}

// secretPlaces are where a file's content takes a secret: {{secret:NAME}}.
var secretPlaces = regexp.MustCompile(`\{\{secret:([A-Za-z0-9_.-]{1,64})\}\}`)

// fileSecrets checks the secrets a file's content takes and, with the vault, that the caller may use them.
func fileSecrets(vault SecretSource, content string, fills []SecretFill) (*lending, error) {
	if len(fills) > maxSecrets {
		return nil, fmt.Errorf("%w: a file takes at most %d secrets", ErrBadInput, maxSecrets)
	}
	l := &lending{source: vault, what: "a file"}
	at := map[string]int{}
	for i, f := range fills {
		_, twice := at[f.Name]
		switch {
		case f.ID == "":
			return nil, fmt.Errorf("%w: a secret names the vault item it is of (id)", ErrBadInput)
		case !secretPlaces.MatchString("{{secret:"+f.Name+"}}") || twice:
			return nil, fmt.Errorf("%w: each secret has a name of its own, of letters, digits, dashes, underscores and dots, where the content says {{secret:NAME}}", ErrBadInput)
		case !strings.Contains(content, "{{secret:"+f.Name+"}}"):
			return nil, fmt.Errorf("%w: the content has no place {{secret:%s}}", ErrBadInput, f.Name)
		}
		at[f.Name] = i
		l.want, l.as = append(l.want, SecretField{f.ID, f.Field}), append(l.as, f.Name)
	}
	for _, m := range secretPlaces.FindAllStringSubmatch(content, -1) {
		if _, ok := at[m[1]]; !ok {
			return nil, fmt.Errorf("%w: no secret is named %s, which the content has a place for", ErrBadInput, m[1])
		}
	}
	return l, l.check()
}

// fill puts the values of fills in their places in content, all at once: a value that has such a place in
// it stays as it is.
func fill(content string, fills []SecretFill, values []SecretValue) string {
	return secretPlaces.ReplaceAllStringFunc(content, func(place string) string {
		for i, f := range fills {
			if place == "{{secret:"+f.Name+"}}" {
				return values[i].Value
			}
		}
		return place
	})
}

// earlierSecrets finds what a file had before where its new content takes a secret. The vault knows an item's
// last passwords, and a file may have had another: a line that is one of the content's but for the secret
// has one there. A place with nothing else on its line tells no line of the old file from another.
type earlierSecrets struct{ lines []*regexp.Regexp }

func newEarlierSecrets(content string) (e earlierSecrets, all bool) {
	all = true
	for line := range strings.SplitSeq(content, "\n") {
		places := secretPlaces.FindAllStringIndex(line, -1)
		if len(places) == 0 {
			continue
		}
		var re strings.Builder
		rest, literal := 0, ""
		for _, p := range places {
			literal += line[rest:p[0]]
			re.WriteString("(" + regexp.QuoteMeta(line[rest:p[0]]) + ")(.*)")
			rest = p[1]
		}
		literal += line[rest:]
		re.WriteString("(" + regexp.QuoteMeta(line[rest:]) + ")")
		if !strings.ContainsFunc(literal, func(r rune) bool { return r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' }) {
			all = false
			continue
		}
		e.lines = append(e.lines, regexp.MustCompile("^"+re.String()+"\r?$"))
	}
	return e, all
}

const earlierLabel = "[secret:earlier]"

// scrub is a file as it was with those values taken out; what is masked already stays.
func (e earlierSecrets) scrub(before []byte) []byte {
	lines := strings.Split(string(before), "\n")
	for i, line := range lines {
		for _, re := range e.lines {
			m := re.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			var b strings.Builder
			for j, part := range m[1:] {
				if j%2 == 1 && part != "" && (!strings.HasPrefix(part, "[secret:") || !strings.HasSuffix(part, "]")) {
					part = earlierLabel
				}
				b.WriteString(part)
			}
			lines[i] = b.String()
			break
		}
	}
	return []byte(strings.Join(lines, "\n"))
}
