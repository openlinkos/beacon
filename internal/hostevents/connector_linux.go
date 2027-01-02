//go:build linux

package hostevents

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// The kernel's proc connector (linux/cn_proc.h), over a netlink socket: after one message that asks
// for them, the kernel sends an event for every fork, exec, exit and change of identity on the machine.
// A socket filter keeps all but the execs in the kernel, so that a busy machine does not wake the
// collector for each fork and exit.

const (
	cnIdxProc         = 1
	cnValProc         = 1
	procCnMcastListen = 1
	procCnMcastIgnore = 2
	procEventExec     = 2

	nlmsgHdrLen = 16
	cnMsgLen    = 20
	whatOffset  = nlmsgHdrLen + cnMsgLen // of proc_event.what in a message
	pidOffset   = whatOffset + 16        // of exec.process_pid; the thread group's ID follows it
)

// procConnector listens to the proc connector until ctx ends and calls exec with the ID of each
// process that ran a program; ready is called once it listens. It returns at once with the reason when
// the collector may not listen.
func procConnector(ctx context.Context, ready func(), exec func(pid int)) error {
	if !firstPIDNamespace() {
		return errors.New("not in the machine's first PID namespace, where the kernel sends no process events")
	}
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, unix.NETLINK_CONNECTOR)
	if err != nil {
		return fmt.Errorf("netlink socket: %w", err)
	}
	defer func() { _ = unix.Close(fd) }()
	if err := unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK, Groups: cnIdxProc}); err != nil {
		return fmt.Errorf("netlink bind: %w", err)
	}
	// Keep only execs: what, a 32-bit word in the machine's byte order, which the filter loads big-endian.
	var native [4]byte
	binary.NativeEndian.PutUint32(native[:], procEventExec)
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: whatOffset},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: binary.BigEndian.Uint32(native[:]), Jt: 0, Jf: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: 0xffffffff},
		{Code: unix.BPF_RET | unix.BPF_K, K: 0},
	}
	_ = unix.SetsockoptSockFprog(fd, unix.SOL_SOCKET, unix.SO_ATTACH_FILTER, &unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]})
	if err := connectorOp(fd, procCnMcastListen); err != nil {
		return fmt.Errorf("netlink send: %w", err)
	}
	defer func() { _ = connectorOp(fd, procCnMcastIgnore) }()
	ready()
	buf := make([]byte, 4<<10)
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for ctx.Err() == nil {
		n, err := unix.Poll(fds, 1000)
		if err != nil && !errors.Is(err, unix.EINTR) {
			return fmt.Errorf("netlink poll: %w", err)
		}
		if n <= 0 {
			continue
		}
		for { // everything that waits
			n, _, err := unix.Recvfrom(fd, buf, unix.MSG_DONTWAIT)
			if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) {
				break
			}
			if errors.Is(err, unix.ENOBUFS) { // events came faster than they were read: some are lost
				continue
			}
			if err != nil {
				return fmt.Errorf("netlink receive: %w", err)
			}
			for msg := buf[:n]; len(msg) >= nlmsgHdrLen; {
				size := int(binary.NativeEndian.Uint32(msg))
				if size < nlmsgHdrLen || size > len(msg) {
					break
				}
				if size >= pidOffset+8 && binary.NativeEndian.Uint32(msg[whatOffset:]) == procEventExec {
					exec(int(binary.NativeEndian.Uint32(msg[pidOffset+4:]))) // the thread group's ID, as /proc lists the process
				}
				msg = msg[min((size+3)&^3, len(msg)):]
			}
		}
	}
	return nil
}

// connectorOp sends the proc connector one operation: listen, or ignore.
func connectorOp(fd int, op uint32) error {
	msg := make([]byte, nlmsgHdrLen+cnMsgLen+4)
	binary.NativeEndian.PutUint32(msg[0:], uint32(len(msg)))
	binary.NativeEndian.PutUint16(msg[4:], unix.NLMSG_DONE)
	binary.NativeEndian.PutUint32(msg[12:], uint32(os.Getpid()))
	binary.NativeEndian.PutUint32(msg[16:], cnIdxProc)
	binary.NativeEndian.PutUint32(msg[20:], cnValProc)
	binary.NativeEndian.PutUint16(msg[32:], 4) // the length of what follows
	binary.NativeEndian.PutUint32(msg[36:], op)
	return unix.Sendto(fd, msg, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK})
}

// firstPIDNamespace reports whether the collector runs in the machine's first PID namespace: its
// NSpid line then has one ID. A kernel too old to say so is taken to have no other.
func firstPIDNamespace() bool {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return true
	}
	for l := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(l, "NSpid:"); ok {
			return len(strings.Fields(v)) == 1
		}
	}
	return true
}
