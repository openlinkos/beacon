package hostevents

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/openlinkos/beacon/internal/targets"
)

// Listening ports, from /proc/net each cycle: the TCP sockets that listen and the UDP sockets bound
// without a peer. On the first cycle every one of them is sent once, as opened and marked initial: what
// the machine had when the collector started, so that a port opened while the collector was stopped is
// not lost. After that only changes are sent. A UDP port in the kernel's range for outgoing traffic
// (ip_local_port_range) is left out: every DNS query binds one for a moment. A port opened and closed
// again between two cycles is not seen.

type portKey struct {
	protocol, address string
	port              int
}

type portState struct {
	known   map[portKey]string // the process that listens, as far as it was found
	started bool
}

type listener struct {
	key   portKey
	inode string
}

// listeners reads one of /proc/net/tcp, tcp6, udp and udp6. low and high are the range left out (UDP).
func listeners(b []byte, protocol string, low, high int) []listener {
	var out []listener
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		// sl local_address rem_address st tx_queue:rx_queue tr:tm->when retrnsmt uid timeout inode …
		if len(f) < 10 || f[0] == "sl" {
			continue
		}
		addr, port, ok := socketAddress(f[1])
		if !ok {
			continue
		}
		switch protocol {
		case "tcp":
			if f[3] != "0A" { // TCP_LISTEN
				continue
			}
		case "udp":
			if _, peer, ok := socketAddress(f[2]); !ok || peer != 0 || port >= low && port <= high {
				continue
			}
		}
		out = append(out, listener{key: portKey{protocol: protocol, address: addr, port: port}, inode: f[9]})
	}
	return out
}

// socketAddress reads an address as /proc/net writes it: the bytes in hexadecimal, each 32-bit word in
// the machine's byte order (little-endian on every machine the collector runs on), a colon, the port.
func socketAddress(s string) (string, int, bool) {
	h, p, ok := strings.Cut(s, ":")
	raw, err := hex.DecodeString(h)
	port, perr := strconv.ParseUint(p, 16, 16)
	if !ok || err != nil || perr != nil || len(raw) != 4 && len(raw) != 16 {
		return "", 0, false
	}
	for i := 0; i+4 <= len(raw); i += 4 {
		slices.Reverse(raw[i : i+4])
	}
	a, _ := netip.AddrFromSlice(raw)
	return a.String(), int(port), true
}

func (c *Collector) cyclePorts() {
	low, high := 32768, 60999
	if f := strings.Fields(string(c.readProc("sys/net/ipv4/ip_local_port_range"))); len(f) == 2 {
		if l, err := strconv.Atoi(f[0]); err == nil {
			if h, err := strconv.Atoi(f[1]); err == nil {
				low, high = l, h
			}
		}
	}
	var now []listener
	read := false
	for _, x := range []struct{ file, protocol string }{{"net/tcp", "tcp"}, {"net/tcp6", "tcp"}, {"net/udp", "udp"}, {"net/udp6", "udp"}} {
		b := c.readProc(x.file)
		if b == nil {
			continue
		}
		read = true
		now = append(now, listeners(b, x.protocol, low, high)...)
	}
	if !read {
		c.setStatus(KindPorts, "none", false, false, "cannot collect listening ports: /proc/net/tcp cannot be read")
		return
	}
	c.setStatus(KindPorts, "proc", true, false, "")
	ps := &c.ports
	cur := make(map[portKey]string, len(now))
	var opened []listener
	for _, l := range now {
		if _, dup := cur[l.key]; dup {
			continue
		}
		if name, had := ps.known[l.key]; had {
			cur[l.key] = name
			continue
		}
		cur[l.key] = ""
		opened = append(opened, l)
	}
	if len(opened) > 0 {
		owners := c.socketOwners(opened)
		for _, l := range opened {
			cur[l.key] = owners[l.inode]
			c.emit(targets.Event{Kind: targets.EventPort, Change: "opened", Protocol: l.key.protocol, Address: l.key.address, Port: l.key.port,
				Process: owners[l.inode], Initial: !ps.started})
		}
	}
	if ps.started {
		for k, name := range ps.known {
			if _, still := cur[k]; !still {
				c.emit(targets.Event{Kind: targets.EventPort, Change: "closed", Protocol: k.protocol, Address: k.address, Port: k.port, Process: name})
			}
		}
	}
	ps.known, ps.started = cur, true
}

func (c *Collector) readProc(name string) []byte {
	b, err := os.ReadFile(filepath.Join(c.ProcRoot, name)) //nolint:gosec // under /proc
	if err != nil {
		return nil
	}
	return b
}

// socketOwners finds the processes that hold the listeners' sockets, by the sockets' inodes among every
// process's open files. It needs leave to read other accounts' processes (root, or CAP_SYS_PTRACE with
// CAP_DAC_READ_SEARCH); without it the events name no process. It runs on the first cycle and when a
// port opened.
func (c *Collector) socketOwners(ls []listener) map[string]string {
	want := map[string]string{} // socket:[inode] → inode
	for _, l := range ls {
		if l.inode != "" && l.inode != "0" {
			want["socket:["+l.inode+"]"] = l.inode
		}
	}
	out := map[string]string{}
	ents, err := os.ReadDir(c.ProcRoot)
	if err != nil || len(want) == 0 {
		return out
	}
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		dir := filepath.Join(c.ProcRoot, e.Name(), "fd")
		d, err := os.Open(dir) //nolint:gosec // under /proc
		if err != nil {
			continue
		}
		names, _ := d.Readdirnames(-1)
		_ = d.Close()
		for _, n := range names {
			target, err := os.Readlink(filepath.Join(dir, n))
			if err != nil {
				continue
			}
			if inode, ok := want[target]; ok && out[inode] == "" {
				out[inode] = strings.TrimSpace(string(c.readProc(e.Name() + "/comm")))
			}
		}
		if len(out) == len(want) {
			break
		}
	}
	return out
}
