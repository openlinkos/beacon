package probe

import (
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/tls"
	"encoding/binary"
	"hash/crc32"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/scram/scramtest"
)

// ---- kafka: a fake broker that speaks the wire protocol

type kafkaFakeTopic struct {
	code       int16
	partitions [][2]int32 // index, leader
}

type kafkaFake struct {
	id          int32
	brokers     map[int32]string // the cluster's brokers, by node id
	topics      map[string]kafkaFakeTopic
	metadataMax int16 // the highest Metadata version it speaks: 1 or 4
	noProduce   bool  // speaks Produce up to v2 only
	user, pass  string
	mechanisms  []string // offered SASL mechanisms; PLAIN when empty
	badSCRAM    bool     // answers SCRAM with a server signature that does not prove the password
	produceCode int16
	tls         *tls.Config

	mu         sync.Mutex
	produced   []string
	metaTopics []string
	metaVer    int16
	autoCreate bool
}

// seen is the last Metadata request: its version, the topics asked for and whether it allowed creating them.
func (f *kafkaFake) seen() (int16, []string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.metaVer, f.metaTopics, f.autoCreate
}

func (t kafkaFakeTopic) leader(index int32) int32 {
	for _, p := range t.partitions {
		if p[0] == index {
			return p[1]
		}
	}
	return -1
}

func (f *kafkaFake) values() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.produced...)
}

// listenKafka listens on a local port; the address is known before the fake serves it.
func listenKafka(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func (f *kafkaFake) serveOn(ln net.Listener) {
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				if f.tls != nil {
					tc := tls.Server(c, f.tls)
					if tc.Handshake() != nil {
						return
					}
					f.serve(tc)
					return
				}
				f.serve(c)
			}()
		}
	}()
}

// kafkaFakeReq is a request as the fake reads it.
type kafkaFakeReq struct {
	key, version int16
	corr         int32
	rd           kafkaReader
}

func (f *kafkaFake) serve(c net.Conn) {
	authed := f.user == ""
	var srv *scramtest.Server // the SCRAM conversation, once a SCRAM mechanism is chosen
	for {
		var n [4]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			return
		}
		size := binary.BigEndian.Uint32(n[:])
		if size > 1<<20 {
			return // not a Kafka request (a TLS handshake, say)
		}
		b := make([]byte, size)
		if _, err := io.ReadFull(c, b); err != nil {
			return
		}
		rd := kafkaReader{b: b}
		req := kafkaFakeReq{key: rd.int16(), version: rd.int16(), corr: rd.int32()}
		rd.str() // client id
		req.rd = rd
		var out []byte
		switch req.key {
		case kafkaApiVersions:
			out = f.apiVersions()
		case kafkaSaslHandshake:
			mech := req.rd.str()
			offered := f.mechanisms
			if offered == nil {
				offered = []string{"PLAIN"}
			}
			code := int16(33)
			for _, m := range offered {
				if m == mech {
					code = 0
				}
			}
			switch {
			case code == 0 && mech == "SCRAM-SHA-256":
				srv = scramtest.NewServer(sha256.New, f.user, f.pass)
			case code == 0 && mech == "SCRAM-SHA-512":
				srv = scramtest.NewServer(sha512.New, f.user, f.pass)
			}
			if srv != nil {
				srv.BadSignature = f.badSCRAM
			}
			out = binary.BigEndian.AppendUint16(nil, uint16(code))
			out = binary.BigEndian.AppendUint32(out, uint32(len(offered)))
			for _, m := range offered {
				out = kafkaString(out, m)
			}
		case kafkaSaslAuthenticate:
			ln := int(req.rd.int32())
			auth := string(req.rd.take(ln))
			var reply string
			ok := false
			switch {
			case srv != nil && !srv.Started():
				reply, ok = srv.First(auth)
			case srv != nil:
				if reply, ok = srv.Final(auth); ok {
					authed = true
				}
			case auth == "\x00"+f.user+"\x00"+f.pass:
				ok, authed = true, true
			}
			if ok {
				out = binary.BigEndian.AppendUint16(nil, 0)
				out = binary.BigEndian.AppendUint16(out, 0xffff)
				out = binary.BigEndian.AppendUint32(out, uint32(len(reply)))
				out = append(out, reply...)
			} else {
				out = binary.BigEndian.AppendUint16(nil, 58)
				out = kafkaString(out, "Authentication failed: Invalid username or password")
				out = binary.BigEndian.AppendUint32(out, 0)
			}
		case kafkaMetadata:
			if !authed {
				return // as a SASL listener does with a request before the sign-in
			}
			out = f.metadata(req)
		case kafkaProduce:
			if !authed {
				return
			}
			out = f.produce(req)
		default:
			return
		}
		resp := binary.BigEndian.AppendUint32(nil, uint32(4+len(out)))
		resp = binary.BigEndian.AppendUint32(resp, uint32(req.corr))
		if _, err := c.Write(append(resp, out...)); err != nil {
			return
		}
	}
}

func (f *kafkaFake) apiVersions() []byte {
	produceMax := int16(8)
	if f.noProduce {
		produceMax = 2
	}
	apis := [][3]int16{{kafkaProduce, 0, produceMax}, {kafkaMetadata, 0, f.metadataMax}, {kafkaSaslHandshake, 0, 1},
		{kafkaApiVersions, 0, 2}, {kafkaSaslAuthenticate, 0, 1}}
	out := binary.BigEndian.AppendUint16(nil, 0)
	out = binary.BigEndian.AppendUint32(out, uint32(len(apis)))
	for _, a := range apis {
		for _, v := range a {
			out = binary.BigEndian.AppendUint16(out, uint16(v))
		}
	}
	return out
}

func (f *kafkaFake) metadata(req kafkaFakeReq) []byte {
	rd := req.rd
	var asked []string
	for range rd.array(2) {
		asked = append(asked, rd.str())
	}
	auto := req.version < 4
	if req.version >= 4 {
		auto = rd.bool()
	}
	f.mu.Lock()
	f.metaTopics, f.metaVer, f.autoCreate = asked, req.version, auto
	f.mu.Unlock()
	var out []byte
	if req.version >= 3 {
		out = binary.BigEndian.AppendUint32(out, 0)
	}
	out = binary.BigEndian.AppendUint32(out, uint32(len(f.brokers)))
	for id, addr := range f.brokers {
		host, port, _ := net.SplitHostPort(addr)
		n, _ := strconv.Atoi(port)
		out = binary.BigEndian.AppendUint32(out, uint32(id))
		out = kafkaString(out, host)
		out = binary.BigEndian.AppendUint32(out, uint32(n))
		out = binary.BigEndian.AppendUint16(out, 0xffff) // rack
	}
	if req.version >= 2 {
		out = kafkaString(out, "fake-cluster")
	}
	out = binary.BigEndian.AppendUint32(out, uint32(f.id))
	out = binary.BigEndian.AppendUint32(out, uint32(len(asked)))
	for _, name := range asked {
		t, ok := f.topics[name]
		if !ok {
			t = kafkaFakeTopic{code: 3}
		}
		out = binary.BigEndian.AppendUint16(out, uint16(t.code))
		out = kafkaString(out, name)
		out = append(out, 0)
		out = binary.BigEndian.AppendUint32(out, uint32(len(t.partitions)))
		for _, p := range t.partitions {
			code := int16(0)
			if p[1] < 0 {
				code = 5
			}
			out = binary.BigEndian.AppendUint16(out, uint16(code))
			out = binary.BigEndian.AppendUint32(out, uint32(p[0]))
			out = binary.BigEndian.AppendUint32(out, uint32(p[1]))
			out = binary.BigEndian.AppendUint32(out, 1) // replicas
			out = binary.BigEndian.AppendUint32(out, uint32(p[1]))
			out = binary.BigEndian.AppendUint32(out, 1) // in sync
			out = binary.BigEndian.AppendUint32(out, uint32(p[1]))
		}
	}
	return out
}

func (f *kafkaFake) produce(req kafkaFakeReq) []byte {
	rd := req.rd
	rd.str()   // transactional id
	rd.int16() // acks
	rd.int32() // timeout
	var out []byte
	nt := rd.array(2)
	out = binary.BigEndian.AppendUint32(out, uint32(nt))
	for range nt {
		name := rd.str()
		np := rd.array(4)
		out = kafkaString(out, name)
		out = binary.BigEndian.AppendUint32(out, uint32(np))
		for range np {
			index := rd.int32()
			batch := rd.take(int(rd.int32()))
			code := f.produceCode
			value, ok := decodeBatch(batch)
			switch {
			case !ok:
				code = 2 // CORRUPT_MESSAGE
			case code == 0 && f.topics[name].leader(index) != f.id:
				code = 6 // NOT_LEADER_OR_FOLLOWER
			case code == 0:
				f.mu.Lock()
				f.produced = append(f.produced, value)
				f.mu.Unlock()
			}
			out = binary.BigEndian.AppendUint32(out, uint32(index))
			out = binary.BigEndian.AppendUint16(out, uint16(code))
			out = binary.BigEndian.AppendUint64(out, 0)
			out = binary.BigEndian.AppendUint64(out, ^uint64(0))
		}
	}
	return binary.BigEndian.AppendUint32(out, 0)
}

// decodeBatch reads a record batch of one record, checking its length, magic and CRC32C.
func decodeBatch(b []byte) (string, bool) {
	if len(b) < 61 || int(binary.BigEndian.Uint32(b[8:])) != len(b)-12 || b[16] != 2 ||
		binary.BigEndian.Uint32(b[17:]) != crc32.Checksum(b[21:], crc32.MakeTable(crc32.Castagnoli)) ||
		binary.BigEndian.Uint32(b[57:]) != 1 {
		return "", false
	}
	r := bytes.NewReader(b[61:])
	length, err := binary.ReadVarint(r)
	if err != nil || int(length) != r.Len() {
		return "", false
	}
	if a, _ := r.ReadByte(); a != 0 {
		return "", false
	}
	_, _ = binary.ReadVarint(r) // timestamp delta
	_, _ = binary.ReadVarint(r) // offset delta
	if k, _ := binary.ReadVarint(r); k != -1 {
		return "", false
	}
	n, err := binary.ReadVarint(r)
	if err != nil || n < 0 || int(n) > r.Len() {
		return "", false
	}
	v := make([]byte, n)
	_, _ = io.ReadFull(r, v)
	if h, _ := binary.ReadVarint(r); h != 0 || r.Len() != 0 {
		return "", false
	}
	return string(v), true
}

// startKafka serves a fake broker of id 1 that is the whole cluster, leading every partition it has.
func startKafka(t *testing.T, f *kafkaFake) string {
	t.Helper()
	ln := listenKafka(t)
	addr := ln.Addr().String()
	if f.id == 0 {
		f.id = 1
	}
	if f.brokers == nil {
		f.brokers = map[int32]string{f.id: addr}
	}
	if f.metadataMax == 0 {
		f.metadataMax = 4
	}
	f.serveOn(ln)
	return addr
}

func kafkaTopics() map[string]kafkaFakeTopic {
	return map[string]kafkaFakeTopic{
		"orders": {partitions: [][2]int32{{1, 1}, {0, 1}}},
		"orphan": {partitions: [][2]int32{{0, 1}, {1, -1}}},
		"secret": {code: 29},
		"empty":  {},
	}
}

func kafkaModule(k KafkaModule) Module { return Module{Prober: "kafka", Kafka: k} }

func TestKafka(t *testing.T) {
	p := &Prober{}
	f := &kafkaFake{topics: kafkaTopics()}
	addr := startKafka(t, f)
	if r := runService(t, p, kafkaModule(KafkaModule{}), addr); !r.Success {
		t.Fatalf("no topic: %+v", r)
	}
	if ver, topics, auto := f.seen(); ver != 4 || topics != nil || auto {
		t.Errorf("without a topic, Metadata v4 for no topics: v%d %q auto %v", ver, topics, auto)
	}
	wantReason(t, "topic", runService(t, p, kafkaModule(KafkaModule{Topic: "orders"}), addr), "")
	if _, topics, auto := f.seen(); len(topics) != 1 || topics[0] != "orders" || auto {
		t.Errorf("a topic is asked for without creating it: %q %v", topics, auto)
	}
	wantReason(t, "missing topic", runService(t, p, kafkaModule(KafkaModule{Topic: "missing"}), addr), ReasonTopic)
	wantReason(t, "leaderless partition", runService(t, p, kafkaModule(KafkaModule{Topic: "orphan"}), addr), ReasonTopic)
	wantReason(t, "no partition", runService(t, p, kafkaModule(KafkaModule{Topic: "empty"}), addr), ReasonTopic)
	wantReason(t, "not authorised", runService(t, p, kafkaModule(KafkaModule{Topic: "secret"}), addr), ReasonAuth)
	if r := runService(t, p, kafkaModule(KafkaModule{Topic: "orphan"}), addr); !strings.Contains(r.Detail, "partition 1 has no leader") {
		t.Errorf("leaderless detail: %s", r.Detail)
	}

	// an older broker: Metadata v1
	old := &kafkaFake{topics: kafkaTopics(), metadataMax: 1}
	oldAddr := startKafka(t, old)
	wantReason(t, "metadata v1", runService(t, p, kafkaModule(KafkaModule{Topic: "orders"}), oldAddr), "")
	if ver, _, _ := old.seen(); ver != 1 {
		t.Errorf("an older broker is asked with v1, not v%d", ver)
	}

	// the target is the first broker tried; the first that answers decides
	closed := func() string {
		ln := listenKafka(t)
		a := ln.Addr().String()
		_ = ln.Close()
		return a
	}()
	wantReason(t, "closed", runService(t, p, kafkaModule(KafkaModule{}), closed), ReasonConnect)
	wantReason(t, "closed, then a broker", runService(t, p, kafkaModule(KafkaModule{Brokers: []string{addr}}), closed), "")
	silent := serveFake(t, func(c net.Conn) { _, _ = io.Copy(io.Discard, c) })
	m := kafkaModule(KafkaModule{})
	m.Timeout = Duration(300 * time.Millisecond)
	wantReason(t, "silent", runService(t, p, m, silent), ReasonTimeout)
	m = kafkaModule(KafkaModule{Brokers: []string{addr}})
	m.Timeout = Duration(2 * time.Second)
	wantReason(t, "silent, then a broker", runService(t, p, m, silent), "")
	wantReason(t, "an answering broker decides", runService(t, p, kafkaModule(KafkaModule{Topic: "missing", Brokers: []string{oldAddr}}), addr), ReasonTopic)
	httpish := serveFake(t, func(c net.Conn) {
		_, _ = io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\n")
		_, _ = io.Copy(io.Discard, c)
	})
	wantReason(t, "http", runService(t, p, kafkaModule(KafkaModule{}), httpish), ReasonProtocol)
	hangup := serveFake(t, func(c net.Conn) { // reads the request, then closes without a word
		var n [4]byte
		if _, err := io.ReadFull(c, n[:]); err == nil {
			_, _ = io.CopyN(io.Discard, c, int64(binary.BigEndian.Uint32(n[:])))
		}
	})
	wantReason(t, "a TLS listener spoken to in clear", runService(t, p, kafkaModule(KafkaModule{}), hangup), ReasonProtocol)
}

func TestKafkaProduce(t *testing.T) {
	p := &Prober{}
	f := &kafkaFake{topics: kafkaTopics()}
	addr := startKafka(t, f)
	wantReason(t, "produce", runService(t, p, kafkaModule(KafkaModule{Topic: "orders", Produce: true, Message: "hello"}), addr), "")
	wantReason(t, "produce the default", runService(t, p, kafkaModule(KafkaModule{Topic: "orders", Produce: true}), addr), "")
	if v := f.values(); len(v) != 2 || v[0] != "hello" || v[1] != kafkaDefaultMessage {
		t.Errorf("produced: %q", v)
	}
	refusing := &kafkaFake{topics: kafkaTopics(), produceCode: 19}
	wantReason(t, "produce refused", runService(t, p, kafkaModule(KafkaModule{Topic: "orders", Produce: true}), startKafka(t, refusing)), ReasonTopic)
	old := &kafkaFake{topics: kafkaTopics(), noProduce: true}
	wantReason(t, "no produce v3", runService(t, p, kafkaModule(KafkaModule{Topic: "orders", Produce: true}), startKafka(t, old)), ReasonProtocol)

	// partition 0's leader is another broker: the probe writes to it there
	lnA, lnB := listenKafka(t), listenKafka(t)
	brokers := map[int32]string{1: lnA.Addr().String(), 2: lnB.Addr().String()}
	topics := map[string]kafkaFakeTopic{"orders": {partitions: [][2]int32{{0, 2}}}}
	a := &kafkaFake{id: 1, brokers: brokers, topics: topics, metadataMax: 4}
	b := &kafkaFake{id: 2, brokers: brokers, topics: topics, metadataMax: 4}
	a.serveOn(lnA)
	b.serveOn(lnB)
	wantReason(t, "produce to the leader", runService(t, p, kafkaModule(KafkaModule{Topic: "orders", Produce: true, Message: "there"}), brokers[1]), "")
	if len(a.values()) != 0 || len(b.values()) != 1 || b.values()[0] != "there" {
		t.Errorf("the leader takes the record: %q %q", a.values(), b.values())
	}
	_ = lnB.Close()
	r := runService(t, p, kafkaModule(KafkaModule{Topic: "orders", Produce: true}), brokers[1])
	wantReason(t, "the leader is down", r, ReasonConnect)
	if !strings.Contains(r.Detail, "leader, broker 2") {
		t.Errorf("the detail names the leader: %s", r.Detail)
	}
}

func TestKafkaSASLAndTLS(t *testing.T) {
	p := &Prober{SecretsDir: secretsWith(t, "s3cret")}
	f := &kafkaFake{topics: kafkaTopics(), user: "probe", pass: "s3cret"}
	addr := startKafka(t, f)
	wantReason(t, "sasl", runService(t, p, kafkaModule(KafkaModule{Username: "probe", PasswordFile: "pw", Topic: "orders"}), addr), "")
	wantReason(t, "sasl produce", runService(t, p, kafkaModule(KafkaModule{Username: "probe", PasswordFile: "pw", Topic: "orders", Produce: true}), addr), "")
	wrong := &Prober{SecretsDir: secretsWith(t, "guess")}
	r := runService(t, wrong, kafkaModule(KafkaModule{Username: "probe", PasswordFile: "pw"}), addr)
	wantReason(t, "wrong password", r, ReasonAuth)
	if strings.Contains(r.Detail, "guess") {
		t.Errorf("the password is in the detail: %s", r.Detail)
	}
	wantReason(t, "no sign-in", runService(t, p, kafkaModule(KafkaModule{}), addr), ReasonAuth)
	wantReason(t, "a secret with a path", runService(t, p, kafkaModule(KafkaModule{Username: "probe", PasswordFile: "../pw"}), addr), ReasonConfig)
	scram := &kafkaFake{user: "probe", pass: "s3cret", mechanisms: []string{"SCRAM-SHA-512"}}
	wantReason(t, "no PLAIN", runService(t, p, kafkaModule(KafkaModule{Username: "probe", PasswordFile: "pw"}), startKafka(t, scram)), ReasonAuth)

	cfg, pool := fakeTLS(t)
	secure := &kafkaFake{topics: kafkaTopics(), tls: cfg}
	secureAddr := startKafka(t, secure)
	m := kafkaModule(KafkaModule{ServiceTLS: ServiceTLS{TLS: true}, Topic: "orders", Produce: true})
	if r := runService(t, &Prober{RootCAs: pool}, m, secureAddr); !r.Success || !hasCertExpiry(r) {
		t.Errorf("tls: %+v", r)
	}
	wantReason(t, "untrusted", runService(t, &Prober{}, m, secureAddr), ReasonTLS)
	m.Kafka.TLSConfig = &TLSConfig{InsecureSkipVerify: true}
	wantReason(t, "ignore tls", runService(t, &Prober{}, m, secureAddr), "")
	wantReason(t, "tls on plain", runService(t, &Prober{}, kafkaModule(KafkaModule{ServiceTLS: ServiceTLS{TLS: true}}), addr), ReasonTLS)
}

// SASL/SCRAM-SHA-256 and SCRAM-SHA-512: the right password signs in, a wrong one is refused, and a
// broker that cannot prove it knows the password is refused by the probe.
func TestKafkaSCRAM(t *testing.T) {
	p := &Prober{SecretsDir: secretsWith(t, "s3cret")}
	wrong := &Prober{SecretsDir: secretsWith(t, "guess")}
	for _, mech := range []string{"scram-sha-256", "scram-sha-512"} {
		offered := []string{"PLAIN", strings.ToUpper(mech)}
		addr := startKafka(t, &kafkaFake{topics: kafkaTopics(), user: "probe", pass: "s3cret", mechanisms: offered})
		m := kafkaModule(KafkaModule{Username: "probe", PasswordFile: "pw", Mechanism: mech, Topic: "orders", Produce: true})
		wantReason(t, mech, runService(t, p, m, addr), "")
		r := runService(t, wrong, m, addr)
		wantReason(t, mech+" wrong password", r, ReasonAuth)
		if strings.Contains(r.Detail, "guess") || !strings.Contains(r.Detail, "SASL_AUTHENTICATION_FAILED") {
			t.Errorf("%s: the detail: %s", mech, r.Detail)
		}
		other := kafkaModule(KafkaModule{Username: "someone", PasswordFile: "pw", Mechanism: mech})
		wantReason(t, mech+" unknown user", runService(t, p, other, addr), ReasonAuth)
		forged := startKafka(t, &kafkaFake{topics: kafkaTopics(), user: "probe", pass: "s3cret", mechanisms: offered, badSCRAM: true})
		r = runService(t, p, m, forged)
		wantReason(t, mech+" wrong server signature", r, ReasonAuth)
		if !strings.Contains(r.Detail, "signature") || strings.Contains(r.Detail, "s3cret") {
			t.Errorf("%s: the detail: %s", mech, r.Detail)
		}
	}
	plainOnly := startKafka(t, &kafkaFake{user: "probe", pass: "s3cret"})
	r := runService(t, p, kafkaModule(KafkaModule{Username: "probe", PasswordFile: "pw", Mechanism: "scram-sha-256"}), plainOnly)
	wantReason(t, "SCRAM not offered", r, ReasonAuth)
	if !strings.Contains(r.Detail, "SCRAM-SHA-256, only PLAIN") {
		t.Errorf("the detail names what is offered: %s", r.Detail)
	}
	sha512Only := startKafka(t, &kafkaFake{user: "probe", pass: "s3cret", mechanisms: []string{"SCRAM-SHA-512"}})
	wantReason(t, "plain by name", runService(t, p, kafkaModule(KafkaModule{Username: "probe", PasswordFile: "pw", Mechanism: "plain"}), sha512Only), ReasonAuth)
}

func TestKafkaModuleCheck(t *testing.T) {
	good := []KafkaModule{{}, {Brokers: []string{"kafka-2.example.com:9092", "kafka-3.example.com", "[2001:db8::1]:9093"}, Topic: "orders.v1_x-y",
		Username: "probe", PasswordFile: "kafka", Mechanism: "scram-sha-512", Produce: true, Message: "hi"}}
	for _, k := range good {
		m := kafkaModule(k)
		if err := m.Check(); err != nil {
			t.Errorf("%+v: %v", k, err)
		}
		if m.Protocol() != 5 {
			t.Errorf("kafka is of protocol 5, not %d", m.Protocol())
		}
	}
	for want, k := range map[string]KafkaModule{
		"kafka.brokers: \"https":  {Brokers: []string{"https://kafka.example.com"}},
		"kafka.brokers: \"kafka":  {Brokers: []string{"kafka.example.com:0"}},
		"kafka.brokers: at most":  {Brokers: make([]string, 21)},
		"kafka.topic: \"a b\"":    {Topic: "a b"},
		"kafka.topic: \"..\"":     {Topic: ".."},
		"needs a topic":           {Produce: true},
		"only with produce":       {Topic: "orders", Message: "x"},
		"kafka.message":           {Topic: "orders", Produce: true, Message: strings.Repeat("x", maxKafkaMessage+1)},
		"kafka.username":          {Username: "a\nb"},
		"needs a username":        {PasswordFile: "kafka"},
		"kafka.mechanism: one of": {Username: "probe", Mechanism: "SCRAM-SHA-256"},
		"a mechanism needs":       {Mechanism: "scram-sha-512"},
	} {
		m := kafkaModule(k)
		if err := m.Check(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	if KafkaTopic(strings.Repeat("a", 250)) || !KafkaTopic(strings.Repeat("a", 249)) {
		t.Error("a topic's name is at most 249")
	}
	// the table is CRC32C's (Castagnoli): its check value
	if got := crc32.Checksum([]byte("123456789"), kafkaCastagnoli); got != 0xe3069283 {
		t.Errorf("CRC32C: %08x", got)
	}
	if v, ok := decodeBatch(kafkaRecordBatch([]byte("x"), time.Now())); !ok || v != "x" {
		t.Errorf("a batch reads back: %q %v", v, ok)
	}
}

// A response that says it is longer than a probe reads, or answers another request, is not Kafka's.
func TestKafkaBadResponses(t *testing.T) {
	answer := func(resp []byte) string {
		return serveFake(t, func(c net.Conn) {
			var n [4]byte
			if _, err := io.ReadFull(c, n[:]); err != nil {
				return
			}
			_, _ = io.CopyN(io.Discard, c, int64(binary.BigEndian.Uint32(n[:])))
			_, _ = c.Write(resp)
			_, _ = io.Copy(io.Discard, c)
		})
	}
	p := &Prober{}
	huge := binary.BigEndian.AppendUint32(nil, maxServiceMessage+1)
	wantReason(t, "huge", runService(t, p, kafkaModule(KafkaModule{}), answer(huge)), ReasonProtocol)
	other := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, 6), 99)
	wantReason(t, "another request's", runService(t, p, kafkaModule(KafkaModule{}), answer(append(other, 0, 0))), ReasonProtocol)
	short := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, 10), 1)
	short = append(short, 0, 0, 0x7f, 0xff, 0xff, 0xff) // an array of 2³¹ elements
	wantReason(t, "truncated", runService(t, p, kafkaModule(KafkaModule{}), answer(short)), ReasonProtocol)
}
