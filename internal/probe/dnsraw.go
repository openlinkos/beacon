package probe

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
)

// The record types Go's resolver cannot ask for, CAA and SOA, asked for by hand: one question, over UDP
// and again over TCP when the answer is cut, to the module's server or the first of the probe's own
// (/etc/resolv.conf). Answers are read with name compression; nothing else of DNS is spoken.

// rawTypes are the record types asked for by hand, by their number.
var rawTypes = map[string]uint16{"SOA": 6, "CAA": 257}

// rawLookup asks server (host:port; empty: the probe's own resolver) for name's records of qtype.
func rawLookup(ctx context.Context, server, qtype, name string) ([]string, error) {
	t := rawTypes[qtype]
	if server == "" {
		var err error
		if server, err = systemResolver(); err != nil {
			return nil, err
		}
	}
	q, id, err := dnsQuery(name, t)
	if err != nil {
		return nil, err
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "udp", server)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if _, err := conn.Write(q); err != nil {
		return nil, err
	}
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		return nil, err
	}
	answer := buf[:n]
	if len(answer) >= 4 && answer[2]&0x02 != 0 { // truncated: ask again over TCP
		if answer, err = dnsTCP(ctx, server, q); err != nil {
			return nil, err
		}
	}
	return dnsAnswers(answer, id, t)
}

// systemResolver is the first name server in /etc/resolv.conf, with port 53.
func systemResolver() (string, error) {
	f, err := os.Open("/etc/resolv.conf")
	if err != nil {
		return "", fmt.Errorf("no name server to ask: %w", err)
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == "nameserver" {
			return net.JoinHostPort(strings.TrimSuffix(fields[1], "%"), "53"), nil
		}
	}
	return "", errors.New("no name server in /etc/resolv.conf")
}

func dnsTCP(ctx context.Context, server string, q []byte) ([]byte, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", server)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if _, err := conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(q))), q...)); err != nil {
		return nil, err
	}
	var l [2]byte
	if _, err := io.ReadFull(conn, l[:]); err != nil {
		return nil, err
	}
	answer := make([]byte, binary.BigEndian.Uint16(l[:]))
	_, err = io.ReadFull(conn, answer)
	return answer, err
}

// dnsQuery is a query for name's records of type t, recursion desired, and its id.
func dnsQuery(name string, t uint16) ([]byte, uint16, error) {
	var idb [2]byte
	_, _ = rand.Read(idb[:])
	id := binary.BigEndian.Uint16(idb[:])
	q := binary.BigEndian.AppendUint16(nil, id)
	q = append(q, 0x01, 0x00, 0, 1, 0, 0, 0, 0, 0, 0) // RD; one question
	name = strings.TrimSuffix(name, ".")
	if len(name) > 253 {
		return nil, 0, fmt.Errorf("%q is too long a name", name)
	}
	for label := range strings.SplitSeq(name, ".") {
		if label == "" || len(label) > 63 {
			return nil, 0, fmt.Errorf("%q is not a name to resolve", name)
		}
		q = append(append(q, byte(len(label))), label...)
	}
	q = append(q, 0)
	q = binary.BigEndian.AppendUint16(q, t)
	return binary.BigEndian.AppendUint16(q, 1), id, nil // class IN
}

var dnsRcodes = map[byte]string{1: "the query was malformed", 2: "the server failed", 3: "no such name", 4: "not implemented", 5: "refused"}

// dnsAnswers reads the answers of type t from a response to query id, each as text.
func dnsAnswers(msg []byte, id, t uint16) ([]string, error) {
	if len(msg) < 12 || binary.BigEndian.Uint16(msg) != id || msg[2]&0x80 == 0 {
		return nil, errors.New("not an answer to the query")
	}
	if rc := msg[3] & 0x0f; rc != 0 {
		if s, ok := dnsRcodes[rc]; ok {
			return nil, &net.DNSError{Err: s, IsNotFound: rc == 3}
		}
		return nil, &net.DNSError{Err: "answer code " + strconv.Itoa(int(rc))}
	}
	qd, an := int(binary.BigEndian.Uint16(msg[4:])), int(binary.BigEndian.Uint16(msg[6:]))
	off := 12
	for range qd {
		_, next, err := dnsName(msg, off)
		if err != nil || next+4 > len(msg) {
			return nil, errors.New("a question cut short")
		}
		off = next + 4
	}
	var out []string
	for range an {
		_, next, err := dnsName(msg, off)
		if err != nil || next+10 > len(msg) {
			return nil, errors.New("an answer cut short")
		}
		rt, rdlen := binary.BigEndian.Uint16(msg[next:]), int(binary.BigEndian.Uint16(msg[next+8:]))
		start := next + 10
		if start+rdlen > len(msg) {
			return nil, errors.New("an answer longer than the message")
		}
		if rt == t {
			texts, err := dnsRecord(msg, start, rdlen, t)
			if err != nil {
				return nil, err
			}
			out = append(out, texts...)
		}
		off = start + rdlen
	}
	return out, nil
}

// dnsRecord is a CAA or SOA record as text: in dig's form first, then shorter forms an expectation may
// name (a CAA record's tag and value, or its value alone; a SOA record's primary name server).
func dnsRecord(msg []byte, off, n int, t uint16) ([]string, error) {
	rd := msg[off : off+n]
	switch t {
	case rawTypes["CAA"]:
		if len(rd) < 2 || 2+int(rd[1]) > len(rd) {
			return nil, errors.New("a CAA record cut short")
		}
		tag, value := string(rd[2:2+int(rd[1])]), string(rd[2+int(rd[1]):])
		return []string{fmt.Sprintf("%d %s %q", rd[0], tag, value), tag + " " + value, value}, nil
	case rawTypes["SOA"]:
		mname, next, err := dnsName(msg, off)
		if err != nil {
			return nil, err
		}
		rname, next, err := dnsName(msg, next)
		if err != nil || next+20 > off+n {
			return nil, errors.New("a SOA record cut short")
		}
		v := make([]uint32, 5)
		for i := range v {
			v[i] = binary.BigEndian.Uint32(msg[next+4*i:])
		}
		return []string{fmt.Sprintf("%s %s %d %d %d %d %d", mname, rname, v[0], v[1], v[2], v[3], v[4]), mname}, nil
	}
	return nil, nil
}

// dnsName reads a name at off, following compression pointers, and the offset after it.
func dnsName(msg []byte, off int) (string, int, error) {
	var labels []string
	end, jumps := -1, 0
	for {
		if off >= len(msg) {
			return "", 0, errors.New("a name cut short")
		}
		l := int(msg[off])
		switch {
		case l == 0:
			if end < 0 {
				end = off + 1
			}
			return strings.Join(labels, ".") + ".", end, nil
		case l&0xc0 == 0xc0:
			if off+1 >= len(msg) || jumps > 32 {
				return "", 0, errors.New("a name that points too far")
			}
			if end < 0 {
				end = off + 2
			}
			off, jumps = int(binary.BigEndian.Uint16(msg[off:])&0x3fff), jumps+1
		case l&0xc0 != 0 || off+1+l > len(msg):
			return "", 0, errors.New("a name cut short")
		default:
			labels = append(labels, string(msg[off+1:off+1+l]))
			off += 1 + l
		}
	}
}
