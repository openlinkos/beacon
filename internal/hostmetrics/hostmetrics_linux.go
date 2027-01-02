//go:build linux

package hostmetrics

import (
	"errors"

	"golang.org/x/sys/unix"

	"github.com/openlinkos/beacon/internal/probe"
)

// filesystems reports each watched filesystem's space and, with full (a collection configuration),
// its inodes, whether it is mounted read-only, and whether it could be asked at all: a filesystem whose
// device fails has node_filesystem_device_error 1 and no other series, as the Node Exporter has it.
func (c *Collector) filesystems(full bool) []probe.Sample {
	var out []probe.Sample
	var machine map[string]bool
	if full {
		machine = c.machineReadOnly()
	}
	for i, m := range c.mounts() {
		if i == maxDevices {
			break
		}
		l := label("device", m.Device, "mountpoint", m.Point, "fstype", m.Type)
		var st unix.Statfs_t
		if err := unix.Statfs(m.Point, &st); err != nil {
			// not visible from the service's sandbox, or gone: only a failing device is an error
			if full && !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.EACCES) {
				out = append(out, probe.Sample{Name: "node_filesystem_device_error", Help: "Whether an error occurred while getting statistics for the given device", Labels: l, Value: 1})
			}
			continue
		}
		bs := float64(st.Bsize)
		out = append(out,
			probe.Sample{Name: "node_filesystem_size_bytes", Help: "Filesystem size in bytes", Labels: l, Value: float64(st.Blocks) * bs},
			probe.Sample{Name: "node_filesystem_free_bytes", Help: "Filesystem free space in bytes", Labels: l, Value: float64(st.Bfree) * bs},
			probe.Sample{Name: "node_filesystem_avail_bytes", Help: "Filesystem space available to non-root users in bytes", Labels: l, Value: float64(st.Bavail) * bs})
		if !full {
			continue
		}
		out = append(out,
			probe.Sample{Name: "node_filesystem_files", Help: "Filesystem total file nodes", Labels: l, Value: float64(st.Files)},
			probe.Sample{Name: "node_filesystem_files_free", Help: "Filesystem total free file nodes", Labels: l, Value: float64(st.Ffree)},
			probe.Sample{Name: "node_filesystem_device_error", Help: "Whether an error occurred while getting statistics for the given device", Labels: l, Value: 0})
		// Read-only on the machine, not in the service's sandbox (machineReadOnly); left out when that is not known.
		if ro, known := readOnly(machine, m.Point, st.Flags&unix.ST_RDONLY != 0); known {
			readonly := 0.0
			if ro {
				readonly = 1
			}
			out = append(out, probe.Sample{Name: "node_filesystem_readonly", Help: "Filesystem read-only status", Labels: l, Value: readonly})
		}
	}
	return out
}

// system returns uname and the kernel's time sync state. adjtimex can be refused by a sandbox
// (systemd's ProtectClock); the sync state is then left out.
func (c *Collector) system(timex bool) []probe.Sample {
	var out []probe.Sample
	var u unix.Utsname
	if err := unix.Uname(&u); err == nil {
		out = append(out, probe.Sample{Name: "node_uname_info", Help: "Labeled system information as provided by the uname system call",
			Labels: label("sysname", unix.ByteSliceToString(u.Sysname[:]), "release", unix.ByteSliceToString(u.Release[:]),
				"machine", unix.ByteSliceToString(u.Machine[:]), "nodename", unix.ByteSliceToString(u.Nodename[:])), Value: 1})
	}
	if !timex {
		return out
	}
	var tx unix.Timex
	if _, err := unix.Adjtimex(&tx); err == nil {
		synced := 1.0
		if tx.Status&unix.STA_UNSYNC != 0 {
			synced = 0
		}
		offset := float64(tx.Offset) / 1e6 // microseconds, unless the kernel says nanoseconds
		if tx.Status&unix.STA_NANO != 0 {
			offset = float64(tx.Offset) / 1e9
		}
		out = append(out,
			probe.Sample{Name: "node_timex_sync_status", Help: "Is clock synchronized to a reliable server (1 = yes, 0 = no)", Value: synced},
			probe.Sample{Name: "node_timex_offset_seconds", Help: "Time offset in between local system and reference clock", Value: offset})
	}
	return out
}
