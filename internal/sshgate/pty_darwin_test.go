package sshgate

import (
	"bytes"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// getTermios is the request that reads a terminal's mode.
const getTermios = unix.TIOCGETA

// openPTY makes a pseudo-terminal: what a terminal has, and what the program in it has.
func openPTY() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	name := make([]byte, 128)
	for _, c := range []struct {
		req uintptr
		arg unsafe.Pointer
	}{{unix.TIOCPTYGRANT, nil}, {unix.TIOCPTYUNLK, nil}, {unix.TIOCPTYGNAME, unsafe.Pointer(&name[0])}} {
		//nolint:staticcheck // there is no wrapper for these requests, and it is a test
		if _, _, e := unix.Syscall(unix.SYS_IOCTL, master.Fd(), c.req, uintptr(c.arg)); e != 0 {
			_ = master.Close()
			return nil, nil, e
		}
	}
	slave, err = os.OpenFile(string(name[:bytes.IndexByte(name, 0)]), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
	}
	return master, slave, err
}
