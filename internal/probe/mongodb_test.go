package probe

import (
	"bytes"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"hash"
	"io"
	"math"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bson"
	"github.com/openlinkos/beacon/internal/mongowire"
	"github.com/openlinkos/beacon/internal/scram/scramtest"
)

// ---- mongodb: fake servers that speak OP_MSG

// mongoReply writes doc as the OP_MSG answering header h.
func mongoReply(c net.Conn, h [16]byte, doc []byte) error {
	out := binary.LittleEndian.AppendUint32(nil, uint32(16+5+len(doc)))
	out = binary.LittleEndian.AppendUint32(out, 7)
	out = append(out, h[4:8]...)
	out = binary.LittleEndian.AppendUint32(out, mongowire.OpMsg)
	out = append(binary.LittleEndian.AppendUint32(out, 0), 0)
	_, err := c.Write(append(out, doc...))
	return err
}

// mongoRead reads one OP_MSG: its header and its body's document.
func mongoRead(c net.Conn) ([16]byte, []byte, error) {
	var h [16]byte
	if _, err := io.ReadFull(c, h[:]); err != nil {
		return h, nil, err
	}
	rest := make([]byte, binary.LittleEndian.Uint32(h[:])-16)
	if _, err := io.ReadFull(c, rest); err != nil {
		return h, nil, err
	}
	return h, rest[5:], nil
}

func fakeMongo(answer func(cmd bson.Doc) []byte) func(net.Conn) {
	return func(c net.Conn) {
		for {
			h, raw, err := mongoRead(c)
			if err != nil {
				return
			}
			cmd, err := bson.Parse(raw)
			if err != nil {
				return
			}
			if mongoReply(c, h, answer(cmd)) != nil {
				return
			}
		}
	}
}

func TestMongoDB(t *testing.T) {
	topology := bson.Document(bson.Elem(0x07, "processId", make([]byte, 12)), bson.Elem(0x12, "counter", make([]byte, 8)))
	hosts := bson.Document(bson.String("0", "db1.example.com:27017"), bson.String("1", "db2.example.com:27017"))
	primary := func(isPrimary bool) func(bson.Doc) []byte {
		return func(cmd bson.Doc) []byte {
			if cmd.Num("hello") != 1 || cmd.Str("$db") != "admin" {
				return bson.Document(bson.Double("ok", 0), bson.String("errmsg", "unexpected command"))
			}
			return bson.Document(bson.Bool("isWritablePrimary", isPrimary), bson.Elem(0x03, "topologyVersion", topology),
				bson.Elem(0x04, "hosts", hosts), bson.String("setName", "rs0"), bson.Elem(0x09, "localTime", make([]byte, 8)),
				bson.Elem(0x0b, "re", []byte("a.*\x00i\x00")), bson.Elem(0x0a, "nothing", nil), bson.Int32("maxWireVersion", 21),
				bson.Elem(0x05, "bin", append(binary.LittleEndian.AppendUint32(nil, 3), 0, 1, 2, 3)), bson.Double("ok", 1))
		}
	}
	p := &Prober{}
	wantReason(t, "primary", runService(t, p, Module{Prober: "mongodb", MongoDB: MongoDBModule{RequirePrimary: true}}, serveFake(t, fakeMongo(primary(true)))), "")
	secondary := serveFake(t, fakeMongo(primary(false)))
	wantReason(t, "secondary", runService(t, p, Module{Prober: "mongodb"}, secondary), "")
	wantReason(t, "secondary, primary required", runService(t, p, Module{Prober: "mongodb", MongoDB: MongoDBModule{RequirePrimary: true}}, secondary), ReasonBanner)
	query := func(path, op, value string) Module {
		return Module{Prober: "mongodb", MongoDB: MongoDBModule{JSONQuery: &JSONQuery{Path: path, Operator: op, Value: value}}}
	}
	wantReason(t, "a JSON query of hello", runService(t, p, query("hosts[1]", "==", "db2.example.com:27017"), secondary), "")
	wantReason(t, "a JSON query of hello, not holding", runService(t, p, query("setName", "==", "rs1"), secondary), ReasonJSON)
	old := serveFake(t, fakeMongo(func(cmd bson.Doc) []byte {
		if cmd.Num("isMaster") == 1 {
			return bson.Document(bson.Bool("ismaster", true), bson.Int32("ok", 1))
		}
		return bson.Document(bson.Double("ok", 0), bson.String("errmsg", "no such command: 'hello'"), bson.Int32("code", 59))
	}))
	wantReason(t, "isMaster", runService(t, p, Module{Prober: "mongodb", MongoDB: MongoDBModule{RequirePrimary: true}}, old), "")
	refusing := serveFake(t, fakeMongo(func(bson.Doc) []byte {
		return bson.Document(bson.Double("ok", 0), bson.String("errmsg", "command hello requires authentication"), bson.Int32("code", 13))
	}))
	wantReason(t, "unauthorised", runService(t, p, Module{Prober: "mongodb"}, refusing), ReasonAuth)
	broken := serveFake(t, fakeMongo(func(bson.Doc) []byte { return []byte{9, 0, 0, 0, 0x42, 'x', 0, 0, 0} }))
	wantReason(t, "unreadable BSON", runService(t, p, Module{Prober: "mongodb"}, broken), ReasonProtocol)

	cfg, pool := fakeTLS(t)
	secure := serveFake(t, func(c net.Conn) {
		tc := tls.Server(c, cfg)
		if tc.Handshake() == nil {
			fakeMongo(primary(true))(tc)
		}
	})
	if r := runService(t, &Prober{RootCAs: pool}, Module{Prober: "mongodb", MongoDB: MongoDBModule{ServiceTLS: ServiceTLS{TLS: true}}}, secure); !r.Success || !hasCertExpiry(r) {
		t.Errorf("tls: %+v", r)
	}
}

// mongoServer is a MongoDB server that signs a user in with SCRAM and then runs commands.
type mongoServer struct {
	user, password string
	mechs          []string // the user's mechanisms: SCRAM-SHA-256 and SCRAM-SHA-1 when nil
	silentMechs    bool     // hello says nothing of the user's mechanisms
	wire           int32    // hello's maxWireVersion: 21 when 0
	badSignature   bool
	emptyExchange  bool // does not skip the empty exchange
	answer         func(name string, cmd bson.Doc, raw []byte) []byte

	mu   sync.Mutex
	runs []string // each command after the sign-in, as JSON, and the mechanism signed in with
}

func (s *mongoServer) ran() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.runs)
}

func (s *mongoServer) note(what string) {
	s.mu.Lock()
	s.runs = append(s.runs, what)
	s.mu.Unlock()
}

func (s *mongoServer) userMechs() []string {
	if s.mechs == nil {
		return []string{"SCRAM-SHA-1", "SCRAM-SHA-256"}
	}
	return s.mechs
}

func mongoFailure(code int32, name, msg string) []byte {
	return bson.Document(bson.Double("ok", 0), bson.String("errmsg", msg), bson.Int32("code", code), bson.String("codeName", name))
}

func (s *mongoServer) serve(c net.Conn) {
	var srv *scramtest.Server
	signedIn := false
	for {
		h, raw, err := mongoRead(c)
		if err != nil {
			return
		}
		cmd, err := bson.Parse(raw)
		if err != nil {
			return
		}
		var name string
		_ = bson.Each(raw, func(_ byte, n string, _ []byte) bool { name = n; return false })
		var out []byte
		switch name {
		case "hello":
			wire := s.wire
			if wire == 0 {
				wire = 21
			}
			elems := [][]byte{bson.Bool("isWritablePrimary", true), bson.Int32("maxWireVersion", wire)}
			if asked := cmd.Str("saslSupportedMechs"); asked == "admin."+s.user && !s.silentMechs {
				var mechs [][]byte
				for i, m := range s.userMechs() {
					mechs = append(mechs, bson.String(string(rune('0'+i)), m))
				}
				elems = append(elems, bson.Elem(0x04, "saslSupportedMechs", bson.Document(mechs...)))
			}
			out = bson.Document(append(elems, bson.Double("ok", 1))...)
		case "saslStart":
			mech := cmd.Str("mechanism")
			var h func() hash.Hash
			password := s.password
			switch mech {
			case "SCRAM-SHA-256":
				h = sha256.New
			case "SCRAM-SHA-1":
				sum := md5.Sum([]byte(s.user + ":mongo:" + s.password))
				h, password = sha1.New, hex.EncodeToString(sum[:])
			}
			if h == nil || !slices.Contains(s.userMechs(), mech) || cmd.Str("$db") != "admin" {
				out = mongoFailure(334, "MechanismUnavailable", "Unable to use "+mech+" based authentication for user")
				break
			}
			srv = scramtest.NewServer(h, s.user, password)
			srv.BadSignature = s.badSignature
			first, ok := srv.First(string(cmd.Bin("payload")))
			if !ok {
				out = mongoFailure(18, "AuthenticationFailed", "Authentication failed.")
				break
			}
			s.note(mech)
			out = bson.Document(bson.Int32("conversationId", 1), bson.Bool("done", false), bson.Binary("payload", []byte(first)), bson.Double("ok", 1))
		case "saslContinue":
			switch {
			case srv == nil || cmd.Num("conversationId") != 1:
				out = mongoFailure(17, "ProtocolError", "No SASL session state found")
			case signedIn:
				out = bson.Document(bson.Int32("conversationId", 1), bson.Bool("done", true), bson.Binary("payload", nil), bson.Double("ok", 1))
			default:
				final, ok := srv.Final(string(cmd.Bin("payload")))
				if !ok {
					out = mongoFailure(18, "AuthenticationFailed", "Authentication failed.")
					break
				}
				signedIn = true
				out = bson.Document(bson.Int32("conversationId", 1), bson.Bool("done", !s.emptyExchange), bson.Binary("payload", []byte(final)),
					bson.Double("ok", 1))
			}
		default:
			if !signedIn && s.user != "" {
				out = mongoFailure(13, "Unauthorized", "Command "+name+" requires authentication")
				break
			}
			j, _ := bson.ToJSON(raw, maxJSONText)
			s.note(string(j))
			out = s.answer(name, cmd, raw)
		}
		if mongoReply(c, h, out) != nil {
			return
		}
	}
}

// serverStatus is an answer of many BSON types.
func serverStatus() []byte {
	oid, _ := hex.DecodeString("65a1b2c3d4e5f60718293a4b")
	when := time.Date(2026, 12, 3, 9, 30, 0, 123e6, time.UTC).UnixMilli()
	return bson.Document(
		bson.String("host", "db1.example.com"),
		bson.String("version", "7.0.5"),
		bson.Double("uptime", 12345.5),
		bson.Int64("uptimeMillis", 12345500123),
		bson.Elem(0x09, "localTime", binary.LittleEndian.AppendUint64(nil, uint64(when))),
		bson.Elem(0x03, "connections", bson.Document(bson.Int32("current", 42), bson.Int32("available", 838818), bson.Int64("totalCreated", 1<<40))),
		bson.Elem(0x03, "storageEngine", bson.Document(bson.String("name", "wiredTiger"), bson.Bool("persistent", true))),
		bson.Elem(0x04, "tags", bson.Document(bson.String("0", "a"), bson.Int32("1", 2), bson.Elem(0x0a, "2", nil))),
		bson.Elem(0x07, "electionId", oid),
		bson.Elem(0x11, "opTime", binary.LittleEndian.AppendUint64(nil, 1733218200<<32|7)),
		bson.Binary("token", []byte("hi")),
		bson.Elem(0x13, "ratio", append(binary.LittleEndian.AppendUint64(nil, 15), binary.LittleEndian.AppendUint64(nil, 0x303e000000000000)...)),
		bson.Double("ok", 1),
	)
}

func mongoModule(d MongoDBModule) Module { return Module{Prober: "mongodb", MongoDB: d} }

func TestMongoDBSignInAndCommand(t *testing.T) {
	p := &Prober{SecretsDir: secretsWith(t, "s3cret")}
	wrong := &Prober{SecretsDir: secretsWith(t, "guess")}
	answer := func(name string, cmd bson.Doc, _ []byte) []byte {
		switch name {
		case "ping":
			return bson.Document(bson.Double("ok", 1))
		case "serverStatus":
			return serverStatus()
		case "find":
			if cmd.Str("$db") != "shop" {
				return mongoFailure(26, "NamespaceNotFound", "ns does not exist")
			}
			return bson.Document(bson.Elem(0x03, "cursor", bson.Document(bson.Elem(0x04, "firstBatch", bson.Document(
				bson.Elem(0x03, "0", bson.Document(bson.String("status", "open"), bson.Int32("n", 3))))))), bson.Double("ok", 1))
		}
		return mongoFailure(59, "CommandNotFound", "no such command: '"+name+"'")
	}
	s := &mongoServer{user: "probe", password: "s3cret", answer: answer}
	addr := serveFake(t, s.serve)
	login := MongoDBModule{Username: "probe", PasswordFile: "pw"}
	with := func(f func(*MongoDBModule)) Module {
		d := login
		f(&d)
		return mongoModule(d)
	}

	wantReason(t, "sign-in", runService(t, p, mongoModule(login), addr), "")
	if got := s.ran(); len(got) != 1 || got[0] != "SCRAM-SHA-256" {
		t.Errorf("signed in with %q, not SCRAM-SHA-256 alone", got)
	}
	r := runService(t, wrong, mongoModule(login), addr)
	wantReason(t, "a wrong password", r, ReasonAuth)
	if strings.Contains(r.Detail, "guess") || strings.Contains(r.Detail, "s3cret") || !strings.Contains(r.Detail, "AuthenticationFailed") {
		t.Errorf("the detail: %s", r.Detail)
	}
	wantReason(t, "an unknown user", runService(t, p, mongoModule(MongoDBModule{Username: "nobody", PasswordFile: "pw"}), addr), ReasonAuth)
	wantReason(t, "a command without signing in", runService(t, p, mongoModule(MongoDBModule{Command: `{"ping": 1}`}), addr), ReasonAuth)

	// the command, its order, its database, and the query of its reply
	wantReason(t, "ping", runService(t, p, with(func(d *MongoDBModule) { d.Command = `{"ping": 1}` }), addr), "")
	find := `{"find": "orders", "filter": {"status": "open", "n": {"$gte": 2.5}}, "limit": 1, "big": {"$numberLong": "9007199254740993"}}`
	wantReason(t, "find", runService(t, p, with(func(d *MongoDBModule) {
		d.Command, d.Database = find, "shop"
		d.JSONQuery = &JSONQuery{Path: "cursor.firstBatch[0].n", Operator: ">=", Value: "3"}
	}), addr), "")
	runs := s.ran()
	if got := runs[len(runs)-1]; got != `{"find":"orders","filter":{"status":"open","n":{"$gte":2.5}},"limit":1,"big":9007199254740993,"$db":"shop"}` {
		t.Errorf("the command as the server read it: %s", got)
	}
	for _, c := range []struct {
		what, path, op, value, reason string
	}{
		{"a nested number", "connections.current", ">", "0", ""},
		{"a string", "storageEngine.name", "==", "wiredTiger", ""},
		{"a string, not holding", "storageEngine.name", "==", "inMemory", ReasonJSON},
		{"an int64", "uptimeMillis", "==", "12345500123", ""},
		{"a double", "uptime", "<", "20000", ""},
		{"a boolean", "storageEngine.persistent", "==", "true", ""},
		{"an array's element", "tags[1]", "==", "2", ""},
		{"a date", "localTime", "==", "2026-12-03T09:30:00.123Z", ""},
		{"an ObjectId", "electionId", "==", "65a1b2c3d4e5f60718293a4b", ""},
		{"a timestamp", "opTime.t", "==", "1733218200", ReasonJSON}, // a timestamp is a value, not a document to step into
		{"a timestamp as JSON", "opTime", "contains", `"t":1733218200`, ""},
		{"a decimal", "ratio", "==", "1.5", ""},
		{"binary data", "token", "==", "aGk=", ""},
		{"a document as JSON", "storageEngine", "contains", `"name":"wiredTiger"`, ""},
		{"missing", "connections.nope", "==", "1", ReasonJSON},
		{"an index of a document", "connections[0]", "==", "1", ReasonJSON},
		{"the whole reply", "$", "contains", `"version":"7.0.5"`, ""},
	} {
		m := with(func(d *MongoDBModule) {
			d.Command = `{"serverStatus": 1}`
			d.JSONQuery = &JSONQuery{Path: c.path, Operator: c.op, Value: c.value}
		})
		wantReason(t, c.what, runService(t, p, m, addr), c.reason)
	}
	r = runService(t, p, with(func(d *MongoDBModule) { d.Command = `{"nosuchcmd": 1}` }), addr)
	wantReason(t, "a command error", r, ReasonBanner)
	if !strings.Contains(r.Detail, "CommandNotFound no such command: 'nosuchcmd'") {
		t.Errorf("the detail: %s", r.Detail)
	}
	wantReason(t, "the wrong database", runService(t, p, with(func(d *MongoDBModule) { d.Command = find }), addr), ReasonBanner)

	// the mechanisms: SCRAM-SHA-1 when that is all the user has, or all an old server knows
	for _, c := range []struct {
		what string
		s    *mongoServer
		mech string
	}{
		{"SCRAM-SHA-1 only", &mongoServer{mechs: []string{"SCRAM-SHA-1"}}, "SCRAM-SHA-1"},
		{"a server that does not say", &mongoServer{silentMechs: true}, "SCRAM-SHA-256"},
		{"an old server that does not say", &mongoServer{silentMechs: true, wire: 6}, "SCRAM-SHA-1"},
		{"the empty exchange", &mongoServer{emptyExchange: true}, "SCRAM-SHA-256"},
	} {
		c.s.user, c.s.password, c.s.answer = "probe", "s3cret", answer
		wantReason(t, c.what, runService(t, p, with(func(d *MongoDBModule) { d.Command = `{"ping": 1}` }), serveFake(t, c.s.serve)), "")
		if got := c.s.ran(); len(got) != 2 || got[0] != c.mech || !strings.HasPrefix(got[1], `{"ping":1`) {
			t.Errorf("%s: %q", c.what, got)
		}
	}
	sha1Only := &mongoServer{user: "probe", password: "s3cret", mechs: []string{"SCRAM-SHA-1"}, answer: answer}
	wantReason(t, "SCRAM-SHA-1, a wrong password", runService(t, wrong, mongoModule(login), serveFake(t, sha1Only.serve)), ReasonAuth)
	forged := &mongoServer{user: "probe", password: "s3cret", badSignature: true, answer: answer}
	r = runService(t, p, with(func(d *MongoDBModule) { d.Command = `{"ping": 1}` }), serveFake(t, forged.serve))
	wantReason(t, "a wrong server signature", r, ReasonAuth)
	if len(forged.ran()) != 1 || !strings.Contains(r.Detail, "signature") {
		t.Errorf("the command ran after a wrong server signature, or the detail: %q %s", forged.ran(), r.Detail)
	}
	wantReason(t, "a password file with a path", runService(t, p, mongoModule(MongoDBModule{Username: "probe", PasswordFile: "../pw"}), addr), ReasonConfig)
}

// A reply larger than a service message is read for a command, up to MongoDB's 16 MiB; one that says
// it is larger is refused, and one that stops short fails.
func TestMongoDBLargeReply(t *testing.T) {
	big := strings.Repeat("x", 1<<20)
	s := &mongoServer{answer: func(string, bson.Doc, []byte) []byte {
		return bson.Document(bson.String("blob", big), bson.Double("ok", 1))
	}}
	p := &Prober{}
	m := mongoModule(MongoDBModule{Command: `{"getBlob": 1}`, JSONQuery: &JSONQuery{Path: "blob", Operator: "contains", Value: "xxx"}})
	wantReason(t, "a reply of a megabyte", runService(t, p, m, serveFake(t, s.serve)), "")
	m.MongoDB.JSONQuery = &JSONQuery{Path: "$", Operator: "contains", Value: "xxx"}
	r := runService(t, p, m, serveFake(t, s.serve))
	wantReason(t, "the whole of a large reply as JSON", r, ReasonJSON)
	if !strings.Contains(r.Detail, "query a part of it") {
		t.Errorf("the detail: %s", r.Detail)
	}

	claim := func(n uint32, send int) string {
		return serveFake(t, func(c net.Conn) {
			for i := 0; ; i++ {
				h, _, err := mongoRead(c)
				if err != nil {
					return
				}
				if i == 0 {
					_ = mongoReply(c, h, bson.Document(bson.Bool("isWritablePrimary", true), bson.Double("ok", 1)))
					continue
				}
				out := binary.LittleEndian.AppendUint32(nil, n)
				out = append(out, h[4:8]...)
				out = binary.LittleEndian.AppendUint32(append(out, h[4:8]...), mongowire.OpMsg)
				_, _ = c.Write(append(out, make([]byte, send)...))
				return
			}
		})
	}
	wantReason(t, "a reply beyond 16 MiB", runService(t, p, mongoModule(MongoDBModule{Command: `{"ping": 1}`}), claim(maxMongoReply+17, 0)), ReasonProtocol)
	if r := runService(t, p, mongoModule(MongoDBModule{Command: `{"ping": 1}`}), claim(10<<20, 100)); r.Success {
		t.Error("a reply cut short passes")
	}
}

func TestMongoDBModuleCheck(t *testing.T) {
	if m := mongoModule(MongoDBModule{RequirePrimary: true}); m.check() != nil || m.Protocol() != 3 {
		t.Errorf("hello alone is of protocol 3, not %d", m.Protocol())
	}
	for _, d := range []MongoDBModule{
		{Username: "probe"}, {Username: "probe", PasswordFile: "pw", AuthSource: "users"}, {Command: `{"ping": 1}`},
		{Command: `{"dbStats": 1}`, Database: "shop"}, {JSONQuery: &JSONQuery{Path: "setName", Value: "rs0"}},
	} {
		m := mongoModule(d)
		if err := m.check(); err != nil || m.Protocol() != 5 {
			t.Errorf("%+v: %v, protocol %d", d, err, m.Protocol())
		}
	}
	for want, d := range map[string]MongoDBModule{
		"needs a username":            {PasswordFile: "pw"},
		"auth_source is the database": {AuthSource: "admin"},
		"mongodb.auth_source":         {Username: "u", AuthSource: "a.b"},
		"mongodb.database: \"":        {Command: `{"ping": 1}`, Database: "a b"},
		"it needs a command":          {Database: "shop"},
		"mongodb.username":            {Username: "a\nb"},
		"a JSON object":               {Command: `[1]`},
		"$db: give":                   {Command: `{"ping": 1, "$db": "x"}`},
		"the command's name":          {Command: `{"$query": 1}`},
		"more than one":               {Command: `{"ping": 1} {"ping": 1}`},
		"name and value":              {Command: `{}`},
		"not JSON":                    {Command: `{"ping": }`},
		"at most":                     {Command: `{"x": "` + strings.Repeat("y", maxMongoCommand) + `"}`},
		"$numberLong stands alone":    {Command: `{"x": {"$numberLong": "1", "y": 2}}`},
		"64-bit":                      {Command: `{"x": {"$numberLong": "1e3"}}`},
		"nested deeper":               {Command: `{"x": ` + strings.Repeat("[", 101) + strings.Repeat("]", 101) + `}`},
		"json_query.operator":         {JSONQuery: &JSONQuery{Path: "a", Operator: "~", Value: "1"}},
		"json_query.path":             {JSONQuery: &JSONQuery{Path: "a[", Value: "1"}},
	} {
		m := mongoModule(d)
		if err := m.check(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	if !mongoDatabase("shop_1-a") || mongoDatabase("") || mongoDatabase(strings.Repeat("a", 64)) || mongoDatabase("a$b") {
		t.Error("MongoDatabase")
	}
	m := mongoModule(MongoDBModule{Username: "u", PasswordFile: "/etc/pw"})
	if err := CheckSecretFiles(&Modules{Modules: map[string]*Module{"m": &m}}); err == nil || !strings.Contains(err.Error(), "mongodb.password_file") {
		t.Errorf("a password file with a path: %v", err)
	}
}

// Commands keep their order and take the smallest number type that holds each number.
func TestMongoCommandBSON(t *testing.T) {
	b, err := mongoCommandBSON(`{"z": 1, "a": [2147483647, 2147483648, -2147483649, 1.5, 1e2, true, null, "s"], "m": {"$numberLong": "-5"}}`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	_ = bson.Each(b, func(_ byte, n string, _ []byte) bool { names = append(names, n); return true })
	if !slices.Equal(names, []string{"z", "a", "m"}) {
		t.Errorf("the order: %q", names)
	}
	var types []byte
	_, arr, _, _ := bsonLookup(b, []pathStep{{key: "a"}})
	_ = bson.Each(arr, func(t byte, _ string, _ []byte) bool { types = append(types, t); return true })
	if !bytes.Equal(types, []byte{0x10, 0x12, 0x12, 0x01, 0x01, 0x08, 0x0a, 0x02}) {
		t.Errorf("the types: % x", types)
	}
	if typ, v, _, _ := bsonLookup(b, []pathStep{{key: "m"}}); typ != 0x12 || int64(binary.LittleEndian.Uint64(v)) != -5 {
		t.Errorf("$numberLong: %x % x", typ, v)
	}
	j, err := bson.ToJSON(b, maxJSONText)
	if err != nil || string(j) != `{"z":1,"a":[2147483647,2147483648,-2147483649,1.5,100,true,null,"s"],"m":-5}` {
		t.Errorf("as JSON: %s %v", j, err)
	}
}

func TestBSONToJSON(t *testing.T) {
	j, err := bson.ToJSON(serverStatus(), maxJSONText)
	want := `{"host":"db1.example.com","version":"7.0.5","uptime":12345.5,"uptimeMillis":12345500123,"localTime":"2026-12-03T09:30:00.123Z",` +
		`"connections":{"current":42,"available":838818,"totalCreated":1099511627776},"storageEngine":{"name":"wiredTiger","persistent":true},` +
		`"tags":["a",2,null],"electionId":"65a1b2c3d4e5f60718293a4b","opTime":{"t":1733218200,"i":7},"token":"aGk=","ratio":"1.5","ok":1}`
	if err != nil || string(j) != want {
		t.Errorf("got  %s %v\nwant %s", j, err, want)
	}
	if !json.Valid(j) {
		t.Error("not JSON")
	}
	deep := bson.Document()
	for range bson.MaxDepth + 1 {
		deep = bson.Document(bson.Elem(0x03, "d", deep))
	}
	if _, err := bson.ToJSON(deep, maxJSONText); err == nil {
		t.Error("BSON nested beyond the limit")
	}
	odd, err := bson.ToJSON(bson.Document(bson.Double("nan", math.NaN()), bson.Double("inf", math.Inf(-1)), bson.Elem(0x0b, "re", []byte("^a\x00i\x00")),
		bson.Elem(0x7f, "max", nil)), maxJSONText)
	if err != nil || string(odd) != `{"nan":"NaN","inf":"-Infinity","re":"/^a/i","max":null}` {
		t.Errorf("odd values: %s %v", odd, err)
	}
}

func TestDecimal128(t *testing.T) {
	for _, c := range []struct {
		hi, lo uint64
		want   string
	}{
		{0x3040000000000000, 0, "0"},
		{0xb040000000000000, 0, "-0"},
		{0x3040000000000000, 1, "1"},
		{0xb040000000000000, 1, "-1"},
		{0x303e000000000000, 1, "0.1"},
		{0x3034000000000000, 1234, "0.001234"},
		{0x302c000000000000, 1234, "1.234E-7"},
		{0x3046000000000000, 1, "1E+3"},
		{0x3046000000000000, 0, "0E+3"},
		{0x3040000000000000, 12345678901234567, "12345678901234567"},
		{0x5fffed09bead87c0, 0x378d8e63ffffffff, "9.999999999999999999999999999999999E+6144"},
		{0x0000000000000000, 1, "1E-6176"},
		{0x7c00000000000000, 0, "NaN"},
		{0x7800000000000000, 0, "Infinity"},
		{0xf800000000000000, 0, "-Infinity"},
		{0x6c10000000000000, 0, "0"},                                    // a coefficient beyond 10³⁴-1: zero
		{0x0001ed09bead87c1, 0, "0E-6176"},                              // above 10³⁴-1 in the first form: zero too
		{0x3040000000000000, 0x0de0b6b3a7640000, "1000000000000000000"}, // 10¹⁸
	} {
		if got := bson.Decimal128(c.lo, c.hi); got != c.want {
			t.Errorf("%016x %016x: %s, want %s", c.hi, c.lo, got, c.want)
		}
	}
}

// Whatever a server sends back, reading it does not panic.
func FuzzBSON(f *testing.F) {
	doc := serverStatus()
	f.Add(doc)
	for i := range doc {
		f.Add(doc[:i])
		for _, x := range []byte{0x00, 0x01, 0x04, 0x7f, 0x80, 0xff} {
			b := bytes.Clone(doc)
			b[i] = x
			f.Add(b)
		}
	}
	steps, _ := parseJSONPath("connections.current")
	f.Fuzz(func(_ *testing.T, b []byte) {
		_, _ = bson.ToJSON(b, maxJSONText)
		_, _ = bson.Parse(b)
		_, _, _, _ = bsonLookup(b, steps)
		_ = bsonQuery(&JSONQuery{Path: "$", Operator: "contains", Value: "x"}, b)
	})
}

// Whatever a command says, it turns into BSON that reads back, or into an error.
func FuzzMongoCommand(f *testing.F) {
	for _, s := range []string{`{"ping": 1}`, `{"find": "x", "filter": {"a": [1, 2.5, "s", null, true, {"$numberLong": "7"}]}}`, `{"a": {"b": {"c": []}}}`,
		`{"x": 1e400}`, `{"$numberLong": "1"}`, `{"a": {"$numberLong": 1}}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		b, err := mongoCommandBSON(s)
		if err != nil {
			return
		}
		if _, err := bson.ToJSON(b, maxJSONText); err != nil {
			t.Fatalf("%q: %v", s, err)
		}
	})
}
