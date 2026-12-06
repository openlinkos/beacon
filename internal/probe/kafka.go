package probe

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/scram"
)

// ---- kafka

// Kafka's own protocol, the requests encoded by hand: ApiVersions (v0), which every broker since Kafka
// 0.10 answers before any sign-in; with a username, a SASL sign-in (SaslHandshake v1, then
// SaslAuthenticate v0, Kafka 1.0 or later): PLAIN, or SCRAM-SHA-256 or SCRAM-SHA-512 (RFC 5802 and
// 7677, as KIP-84 has Kafka speak them: the client's first and final messages each in a
// SaslAuthenticate, and the server's signature checked); then Metadata, v4 when the broker speaks it,
// so that asking for a topic never creates it (allow_auto_topic_creation false), v1 otherwise. Without
// a topic the probe asks for no topics at all, so that the answer stays small on a large cluster. With
// produce, one record holding the message (a record batch of magic 2, its CRC32C computed here) is
// written with Produce v3 and acks=1 to the topic's partition 0, on that partition's leader: the broker
// the probe is talking to when it is the only one, or the leader's advertised address otherwise, as
// clients do.
//
// The target is tried first and then the further brokers, each with an equal share of the time left,
// so that one that hangs leaves the others time; the first broker that answers ApiVersions decides,
// and when none answers, the last one's failure is the result. Failures: dns, connect, timeout and tls
// as for any connection; protocol when what answers is not a Kafka broker, or one too old for the
// requests above (Produce v3 needs Kafka 0.11); auth when the sign-in is refused (or the broker closes
// the connection on it, or after ApiVersions when no username is set, as a SASL listener does, or
// does not prove with SCRAM that it knows the password too), and
// when the user may not see or write the topic; topic when the topic is missing or in error, has no
// partition, a partition in error or without a leader, or its leader refuses the record. The password
// never appears in a failure.

// Kafka API keys and the versions the probe speaks.
const (
	kafkaProduce          int16 = 0
	kafkaMetadata         int16 = 3
	kafkaSaslHandshake    int16 = 17
	kafkaApiVersions      int16 = 18
	kafkaSaslAuthenticate int16 = 36
)

// kafkaClientID is the client id the probe gives in each request.
const kafkaClientID = "beacon-probe"

// kafkaDefaultMessage is the record's value when the module gives no message.
const kafkaDefaultMessage = "beacon-probe"

// Limits of a Kafka module.
const (
	maxKafkaBrokers = 20
	maxKafkaMessage = 64 << 10
)

// kafkaErrors are the names of Kafka's error codes a probe may meet.
var kafkaErrors = map[int16]string{
	-1: "UNKNOWN_SERVER_ERROR", 1: "OFFSET_OUT_OF_RANGE", 2: "CORRUPT_MESSAGE", 3: "UNKNOWN_TOPIC_OR_PARTITION",
	5: "LEADER_NOT_AVAILABLE", 6: "NOT_LEADER_OR_FOLLOWER", 7: "REQUEST_TIMED_OUT", 8: "BROKER_NOT_AVAILABLE",
	9: "REPLICA_NOT_AVAILABLE", 10: "MESSAGE_TOO_LARGE", 17: "INVALID_TOPIC_EXCEPTION", 18: "RECORD_LIST_TOO_LARGE",
	19: "NOT_ENOUGH_REPLICAS", 20: "NOT_ENOUGH_REPLICAS_AFTER_APPEND", 21: "INVALID_REQUIRED_ACKS", 29: "TOPIC_AUTHORIZATION_FAILED",
	31: "CLUSTER_AUTHORIZATION_FAILED", 33: "UNSUPPORTED_SASL_MECHANISM", 34: "ILLEGAL_SASL_STATE", 35: "UNSUPPORTED_VERSION",
	42: "INVALID_REQUEST", 44: "POLICY_VIOLATION", 56: "KAFKA_STORAGE_ERROR", 58: "SASL_AUTHENTICATION_FAILED",
}

// kafkaErrorName is an error code's name, with its number when the probe does not know it.
func kafkaErrorName(code int16) string {
	if s, ok := kafkaErrors[code]; ok {
		return s
	}
	return "error code " + strconv.Itoa(int(code))
}

// kafkaTopicError is the failure of a topic's or partition's error code (none when 0): auth when the
// user may not see or write the topic, topic otherwise.
func kafkaTopicError(code int16, format string, args ...any) error {
	err := fmt.Errorf(format, args...)
	if code != 0 {
		err = fmt.Errorf("%w: %s", err, kafkaErrorName(code))
	}
	if code == 29 || code == 31 {
		return &stepError{ReasonAuth, err}
	}
	return &stepError{ReasonTopic, err}
}

func (k *KafkaModule) check() error {
	if len(k.Brokers) > maxKafkaBrokers {
		return fmt.Errorf("kafka.brokers: at most %d", maxKafkaBrokers)
	}
	for _, b := range k.Brokers {
		if !kafkaBroker(b) {
			return fmt.Errorf("kafka.brokers: %q is not a broker, host or host:port such as kafka-1.example.com:9092", b)
		}
	}
	if k.Topic != "" && !KafkaTopic(k.Topic) {
		return fmt.Errorf("kafka.topic: %q is not a topic's name: letters, digits, dots, dashes and underscores, at most 249", k.Topic)
	}
	if k.Produce && k.Topic == "" {
		return errors.New("kafka: produce needs a topic to write to")
	}
	if k.Message != "" && !k.Produce {
		return errors.New("kafka: a message is written only with produce")
	}
	if len(k.Message) > maxKafkaMessage {
		return fmt.Errorf("kafka.message: at most %d bytes", maxKafkaMessage)
	}
	if !oneLine(k.Username, 1024) {
		return errors.New("kafka.username: at most 1024 bytes, on one line")
	}
	if k.PasswordFile != "" && k.Username == "" {
		return errors.New("kafka: a password file needs a username")
	}
	if k.Mechanism != "" && !slices.Contains(KafkaMechanisms, k.Mechanism) {
		return fmt.Errorf("kafka.mechanism: one of %s, not %q", strings.Join(KafkaMechanisms, ", "), k.Mechanism)
	}
	if k.Mechanism != "" && k.Username == "" {
		return errors.New("kafka: a mechanism needs a username to sign in with")
	}
	return nil
}

// KafkaTopic reports whether s may be a Kafka topic's name.
func KafkaTopic(s string) bool {
	if s == "" || len(s) > 249 || s == "." || s == ".." {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// kafkaBroker reports whether s is a broker: a host, or host:port.
func kafkaBroker(s string) bool {
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		host, port = s, ""
	}
	if host == "" || len(host) > 253 || strings.ContainsFunc(host, func(r rune) bool { return r <= ' ' || r == 0x7f || r == '/' }) {
		return false
	}
	if port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	return true
}

func (p *Prober) kafka(ctx context.Context, m KafkaModule, target string) Result {
	password, err := p.secret("kafka.password_file", m.PasswordFile)
	if err != nil {
		return fail(ReasonConfig, err)
	}
	if strings.ContainsRune(password, 0) || len(password) > 4096 {
		return fail(ReasonConfig, configError("kafka.password_file: a password of at most 4096 bytes, without NUL"))
	}
	brokers := append([]string{target}, m.Brokers...)
	var r Result
	for i, b := range brokers {
		bctx, cancel := shareOf(ctx, len(brokers)-i)
		r = Result{}
		answered, err := p.kafkaCheck(bctx, m, password, withPort(b, "9092"), &r)
		if err != nil {
			r = failed(bctx, r, err)
		} else {
			r.Success = true
		}
		cancel()
		if answered || ctx.Err() != nil {
			break
		}
	}
	return r
}

// kafkaCheck checks the cluster through one broker; answered says whether the broker answered
// ApiVersions, after which no other broker is tried.
func (p *Prober) kafkaCheck(ctx context.Context, m KafkaModule, password, addr string, r *Result) (answered bool, err error) {
	c, answered, err := p.kafkaOpen(ctx, m, password, addr, r)
	if err != nil {
		return answered, err
	}
	defer func() { _ = c.conn.Close() }()
	md, err := c.metadata(m.Topic, m.Username != "")
	if err != nil || m.Topic == "" {
		return true, err
	}
	t, ok := md.topics[m.Topic]
	switch {
	case !ok:
		return true, &stepError{ReasonTopic, fmt.Errorf("the metadata leaves out topic %s", m.Topic)}
	case t.code != 0:
		return true, kafkaTopicError(t.code, "topic %s", m.Topic)
	case len(t.partitions) == 0:
		return true, &stepError{ReasonTopic, fmt.Errorf("topic %s has no partition", m.Topic)}
	}
	for _, pt := range t.partitions {
		switch {
		case pt.leader < 0:
			return true, kafkaTopicError(pt.code, "topic %s partition %d has no leader", m.Topic, pt.index)
		case pt.code != 0 && pt.code != 9: // REPLICA_NOT_AVAILABLE: a follower is down, the partition still works
			return true, kafkaTopicError(pt.code, "topic %s partition %d", m.Topic, pt.index)
		}
	}
	if !m.Produce {
		return true, nil
	}
	if !c.speaks(kafkaProduce, 3) {
		return true, protocolError("the broker does not speak Produce v3 (Kafka 0.11 or later)")
	}
	var leader int32 = -1
	for _, pt := range t.partitions {
		if pt.index == 0 {
			leader = pt.leader
		}
	}
	if leader < 0 {
		return true, &stepError{ReasonTopic, fmt.Errorf("topic %s has no partition 0", m.Topic)}
	}
	lc := c
	if la, ok := md.brokers[leader]; len(md.brokers) > 1 && ok && !strings.EqualFold(la, addr) {
		var scratch Result
		lc, _, err = p.kafkaOpen(ctx, m, password, la, &scratch)
		if err != nil {
			return true, fmt.Errorf("partition 0's leader, broker %d at %s: %w", leader, la, err)
		}
		defer func() { _ = lc.conn.Close() }()
	} else if !ok && len(md.brokers) > 1 {
		return true, &stepError{ReasonTopic, fmt.Errorf("topic %s partition 0's leader, broker %d, is not in the metadata", m.Topic, leader)}
	}
	value := m.Message
	if value == "" {
		value = kafkaDefaultMessage
	}
	return true, lc.produce(ctx, m.Topic, []byte(value))
}

// kafkaConn is a connection to a broker, with the API versions it speaks.
type kafkaConn struct {
	conn     net.Conn
	corr     int32
	versions map[int16][2]int16 // api key: min and max version
}

// kafkaOpen connects to a broker, asks its API versions and signs in when the module has a username.
func (p *Prober) kafkaOpen(ctx context.Context, m KafkaModule, password, addr string, r *Result) (*kafkaConn, bool, error) {
	conn, err := p.connect(ctx, m.IPConfig, addr, m.ServiceTLS, r)
	if err != nil {
		return nil, false, err
	}
	c := &kafkaConn{conn: conn}
	if err := c.apiVersions(); err != nil {
		_ = conn.Close()
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			if !m.TLS {
				return nil, false, protocolError("the broker closed the connection without answering ApiVersions; does its listener want TLS?")
			}
			return nil, false, protocolError("the broker closed the connection without answering ApiVersions")
		}
		return nil, false, err
	}
	if m.Username != "" {
		if err := c.sasl(m.Mechanism, m.Username, password); err != nil {
			_ = conn.Close()
			return nil, true, err
		}
	}
	return c, true, nil
}

// speaks reports whether the broker speaks version v of API key.
func (c *kafkaConn) speaks(key, v int16) bool {
	r, ok := c.versions[key]
	return ok && r[0] <= v && v <= r[1]
}

// call sends a request and reads its response, checking its correlation id.
func (c *kafkaConn) call(key, version int16, body []byte) ([]byte, error) {
	c.corr++
	req := make([]byte, 4, 14+len(kafkaClientID)+len(body))
	req = binary.BigEndian.AppendUint16(req, uint16(key))
	req = binary.BigEndian.AppendUint16(req, uint16(version))
	req = binary.BigEndian.AppendUint32(req, uint32(c.corr))
	req = kafkaString(req, kafkaClientID)
	req = append(req, body...)
	binary.BigEndian.PutUint32(req, uint32(len(req)-4))
	if _, err := c.conn.Write(req); err != nil {
		return nil, err
	}
	var n [4]byte
	if _, err := io.ReadFull(c.conn, n[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(n[:])
	if size < 4 || size > maxServiceMessage {
		return nil, protocolError("not a Kafka response (size %d)", size)
	}
	resp := make([]byte, size)
	if _, err := io.ReadFull(c.conn, resp); err != nil {
		return nil, err
	}
	if got := int32(binary.BigEndian.Uint32(resp)); got != c.corr {
		return nil, protocolError("a Kafka response to request %d, not %d", got, c.corr)
	}
	return resp[4:], nil
}

// apiVersions asks the broker which versions of each API it speaks (v0).
func (c *kafkaConn) apiVersions() error {
	b, err := c.call(kafkaApiVersions, 0, nil)
	if err != nil {
		return err
	}
	rd := kafkaReader{b: b}
	code := rd.int16()
	n := rd.array(6)
	c.versions = make(map[int16][2]int16, n)
	for range n {
		key, lo, hi := rd.int16(), rd.int16(), rd.int16()
		c.versions[key] = [2]int16{lo, hi}
	}
	switch {
	case rd.err != nil:
		return rd.err
	case code != 0:
		return answerError("ApiVersions: %s", kafkaErrorName(code))
	case !c.speaks(kafkaMetadata, 1) && !c.speaks(kafkaMetadata, 4):
		return protocolError("the broker speaks neither Metadata v1 nor v4")
	}
	return nil
}

// sasl signs in with SASL by mechanism: PLAIN when empty, or SCRAM-SHA-256 or SCRAM-SHA-512.
func (c *kafkaConn) sasl(mechanism, user, password string) error {
	mech, sc := "PLAIN", (*scram.Client)(nil)
	switch mechanism {
	case "scram-sha-256":
		mech, sc = "SCRAM-SHA-256", scram.New(sha256.New, user, password)
	case "scram-sha-512":
		mech, sc = "SCRAM-SHA-512", scram.New(sha512.New, user, password)
	}
	if !c.speaks(kafkaSaslHandshake, 1) || !c.speaks(kafkaSaslAuthenticate, 0) {
		return protocolError("the broker does not speak SaslHandshake v1 and SaslAuthenticate (Kafka 1.0 or later)")
	}
	b, err := c.call(kafkaSaslHandshake, 1, kafkaString(nil, mech))
	if err != nil {
		return err
	}
	rd := kafkaReader{b: b}
	code := rd.int16()
	var offered []string
	for range rd.array(2) {
		offered = append(offered, rd.str())
	}
	switch {
	case rd.err != nil:
		return rd.err
	case code == 33:
		return authError("the broker does not offer SASL/%s, only %s", mech, strings.Join(offered, ", "))
	case code != 0:
		return authError("SaslHandshake: %s", kafkaErrorName(code))
	}
	if sc == nil {
		_, err := c.saslAuthenticate(mech, []byte("\x00"+user+"\x00"+password))
		return err
	}
	serverFirst, err := c.saslAuthenticate(mech, []byte(sc.First()))
	if err != nil {
		return err
	}
	final, err := sc.Final(string(serverFirst))
	if err != nil {
		return scramError(err)
	}
	serverFinal, err := c.saslAuthenticate(mech, []byte(final))
	if err != nil {
		return err
	}
	return scramError(sc.Verify(string(serverFinal)))
}

// saslAuthenticate sends one SaslAuthenticate (v0) and returns what the broker sends back; a refusal
// is an auth failure.
func (c *kafkaConn) saslAuthenticate(mech string, auth []byte) ([]byte, error) {
	body := binary.BigEndian.AppendUint32(nil, uint32(len(auth)))
	b, err := c.call(kafkaSaslAuthenticate, 0, append(body, auth...))
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, authError("the broker closed the connection on SASL/%s", mech)
	}
	if err != nil {
		return nil, err
	}
	rd := kafkaReader{b: b}
	code := rd.int16()
	msg := rd.str()
	var out []byte
	if code == 0 {
		if n := rd.int32(); n > 0 {
			out = rd.take(int(n))
		}
	}
	if rd.err != nil {
		return nil, rd.err
	}
	if code != 0 {
		return nil, authError("SASL/%s: %s %.200s", mech, kafkaErrorName(code), msg)
	}
	return out, nil
}

type kafkaPartition struct {
	index, leader int32
	code          int16
}

type kafkaTopic struct {
	code       int16
	partitions []kafkaPartition
}

type kafkaCluster struct {
	brokers map[int32]string // node id: host:port
	topics  map[string]kafkaTopic
}

// metadata asks for the brokers and the topic (none when empty), with v4 when the broker speaks it so
// that the topic is never created, with v1 otherwise.
func (c *kafkaConn) metadata(topic string, signedIn bool) (kafkaCluster, error) {
	version := int16(1)
	if c.speaks(kafkaMetadata, 4) {
		version = 4
	}
	var body []byte
	if topic == "" {
		body = binary.BigEndian.AppendUint32(body, 0) // no topics (null would be all of them)
	} else {
		body = kafkaString(binary.BigEndian.AppendUint32(body, 1), topic)
	}
	if version >= 4 {
		body = append(body, 0) // allow_auto_topic_creation: false
	}
	b, err := c.call(kafkaMetadata, version, body)
	if !signedIn && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
		return kafkaCluster{}, authError("the broker closed the connection on Metadata; does it want a SASL sign-in?")
	}
	if err != nil {
		return kafkaCluster{}, err
	}
	rd := kafkaReader{b: b}
	if version >= 3 {
		rd.int32() // throttle_time_ms
	}
	md := kafkaCluster{brokers: map[int32]string{}, topics: map[string]kafkaTopic{}}
	for range rd.array(14) {
		id, host, port := rd.int32(), rd.str(), rd.int32()
		rd.str() // rack
		md.brokers[id] = net.JoinHostPort(host, strconv.Itoa(int(port)))
	}
	if version >= 2 {
		rd.str() // cluster_id
	}
	rd.int32() // controller_id
	for range rd.array(9) {
		t := kafkaTopic{code: rd.int16()}
		name := rd.str()
		rd.bool() // is_internal
		for range rd.array(22) {
			pt := kafkaPartition{code: rd.int16(), index: rd.int32(), leader: rd.int32()}
			rd.skipArray(4) // replica_nodes
			rd.skipArray(4) // isr_nodes
			t.partitions = append(t.partitions, pt)
		}
		md.topics[name] = t
	}
	if rd.err != nil {
		return kafkaCluster{}, rd.err
	}
	return md, nil
}

// produce writes one record holding value to the topic's partition 0, with acks=1.
func (c *kafkaConn) produce(ctx context.Context, topic string, value []byte) error {
	timeout := int32(10000)
	if dl, ok := ctx.Deadline(); ok {
		timeout = int32(min(max(time.Until(dl).Milliseconds(), 1), 30000))
	}
	batch := kafkaRecordBatch(value, time.Now())
	body := binary.BigEndian.AppendUint16(nil, 0xffff) // transactional_id: null
	body = binary.BigEndian.AppendUint16(body, 1)      // acks: the leader's
	body = binary.BigEndian.AppendUint32(body, uint32(timeout))
	body = binary.BigEndian.AppendUint32(body, 1) // one topic
	body = kafkaString(body, topic)
	body = binary.BigEndian.AppendUint32(body, 1) // one partition
	body = binary.BigEndian.AppendUint32(body, 0) // partition 0
	body = binary.BigEndian.AppendUint32(body, uint32(len(batch)))
	body = append(body, batch...)
	b, err := c.call(kafkaProduce, 3, body)
	if err != nil {
		return err
	}
	rd := kafkaReader{b: b}
	found := false
	for range rd.array(6) {
		name := rd.str()
		for range rd.array(26) {
			index, code := rd.int32(), rd.int16()
			rd.int64() // base_offset
			rd.int64() // log_append_time_ms
			if rd.err != nil || name != topic || index != 0 {
				continue
			}
			found = true
			if code != 0 {
				return kafkaTopicError(code, "producing to topic %s partition 0", topic)
			}
		}
	}
	switch {
	case rd.err != nil:
		return rd.err
	case !found:
		return protocolError("the Produce response leaves out topic %s partition 0", topic)
	}
	return nil
}

// kafkaCastagnoli is the CRC32C table a record batch's checksum uses.
var kafkaCastagnoli = crc32.MakeTable(crc32.Castagnoli)

// kafkaRecordBatch is a record batch (magic 2) of one record: no key, value, no headers, stamped now.
func kafkaRecordBatch(value []byte, now time.Time) []byte {
	rec := []byte{0}                   // attributes
	rec = binary.AppendVarint(rec, 0)  // timestamp delta
	rec = binary.AppendVarint(rec, 0)  // offset delta
	rec = binary.AppendVarint(rec, -1) // key: null
	rec = binary.AppendVarint(rec, int64(len(value)))
	rec = append(rec, value...)
	rec = binary.AppendVarint(rec, 0) // no headers
	ts := uint64(now.UnixMilli())
	b := make([]byte, 0, 61+binary.MaxVarintLen64+len(rec))
	b = binary.BigEndian.AppendUint64(b, 0)          // base offset
	b = binary.BigEndian.AppendUint32(b, 0)          // batch length, below
	b = binary.BigEndian.AppendUint32(b, 0xffffffff) // partition leader epoch: none
	b = append(b, 2)                                 // magic
	b = binary.BigEndian.AppendUint32(b, 0)          // CRC32C, below
	b = binary.BigEndian.AppendUint16(b, 0)          // attributes: no compression, create time
	b = binary.BigEndian.AppendUint32(b, 0)          // last offset delta
	b = binary.BigEndian.AppendUint64(b, ts)         // first timestamp
	b = binary.BigEndian.AppendUint64(b, ts)         // max timestamp
	b = binary.BigEndian.AppendUint64(b, ^uint64(0)) // producer id: none
	b = binary.BigEndian.AppendUint16(b, 0xffff)     // producer epoch: none
	b = binary.BigEndian.AppendUint32(b, 0xffffffff) // base sequence: none
	b = binary.BigEndian.AppendUint32(b, 1)          // one record
	b = binary.AppendVarint(b, int64(len(rec)))
	b = append(b, rec...)
	binary.BigEndian.PutUint32(b[8:], uint32(len(b)-12))
	binary.BigEndian.PutUint32(b[17:], crc32.Checksum(b[21:], kafkaCastagnoli))
	return b
}

// kafkaString appends a string as Kafka writes one: its length in two bytes, then the string.
func kafkaString(b []byte, s string) []byte {
	return append(binary.BigEndian.AppendUint16(b, uint16(len(s))), s...)
}

// kafkaReader reads a response's fields in turn; the first field that runs past the end makes err a
// protocol failure, and every later read is zero.
type kafkaReader struct {
	b   []byte
	err error
}

func (r *kafkaReader) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if n < 0 || n > len(r.b) {
		r.err = protocolError("a truncated Kafka response")
		return nil
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *kafkaReader) int16() int16 {
	if b := r.take(2); b != nil {
		return int16(binary.BigEndian.Uint16(b))
	}
	return 0
}

func (r *kafkaReader) int32() int32 {
	if b := r.take(4); b != nil {
		return int32(binary.BigEndian.Uint32(b))
	}
	return 0
}

func (r *kafkaReader) int64() int64 {
	if b := r.take(8); b != nil {
		return int64(binary.BigEndian.Uint64(b))
	}
	return 0
}

func (r *kafkaReader) bool() bool {
	b := r.take(1)
	return b != nil && b[0] != 0
}

// str reads a (nullable) string; null is "".
func (r *kafkaReader) str() string {
	n := r.int16()
	if n < 0 {
		return ""
	}
	return string(r.take(int(n)))
}

// array reads an array's length (null is empty), refusing one longer than its elements, of at least
// least bytes each, could be in what is left.
func (r *kafkaReader) array(least int) int {
	n := int(r.int32())
	switch {
	case r.err != nil || n <= 0:
		return 0
	case n > len(r.b)/least:
		r.err = protocolError("a Kafka array of %d longer than the response", n)
		return 0
	}
	return n
}

// skipArray skips an array of elements of size bytes each.
func (r *kafkaReader) skipArray(size int) {
	r.take(r.array(size) * size)
}
