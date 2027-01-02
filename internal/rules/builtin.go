package rules

import (
	"slices"
	"strings"
	"time"
)

// BuiltinHost is the set of built-in rules for a machine with a collector.
const BuiltinHost = "host"

// The built-in rules are in force on every installation without being stored, for the machines whose
// collector writes the metrics they read (job="host", or a probe location's own machine): a rule whose
// metrics nobody writes returns no series and raises nothing. Each is the rule of the same name in one of
// the sets people already run, over the metric names of node_exporter and process-exporter that the
// collector emits (testdata/collector_metrics.txt), so that what is known about those alerts holds here:
//
//	APA         awesome-prometheus-alerts, host-and-hardware/node-exporter.yml
//	node-mixin  node_exporter/docs/node-mixin (alerts/alerts.libsonnet, config.libsonnet)
//	n9e         Nightingale, integrations/Linux/alerts/linux_by_exporter.json
//
// The sets join on instance; here a machine is the host label, which the gateway sets from the
// collector's token. Where two thresholds of one alert exist, they are two rules of one name, and the
// critical one inhibits the warning of the same machine (the default inhibit rule).
//
// Somebody who changes one stores their version under its id; switching one off is such a change.

// fsReal leaves out the filesystems that are no disk of the machine, as APA's rules do.
const fsReal = `fstype!~"^(fuse.*|tmpfs|cifs|nfs)"`

type builtinRule struct {
	id, name, severity string
	expr               string
	wait               time.Duration
	summary, describe  string
	atOnce             bool
}

// msg marks a built-in rule's words for the Chinese catalogue (internal/i18n's TestCatalogue), which has each
// template with the same actions. The rule keeps the English; whoever shows an alert of a built-in rule whose
// words nobody changed fills the Chinese template instead (bridge's own_alerts_rules.go).
func msg(text string) string { return text }

var builtinHost = []builtinRule{
	// node-mixin NodeCPUHighUsage: its expression and its threshold (cpuHighUsageThreshold: 90). The set waits
	// 15m and calls it info; the design of Beacon's monitoring asks for a warning after 5m.
	{id: "host-high-cpu-usage", name: "HostHighCpuUsage", severity: SeverityWarning, wait: 5 * time.Minute,
		expr:     `sum without (mode) (avg without (cpu) (rate(node_cpu_seconds_total{mode!~"idle|iowait"}[2m]))) * 100 > 90`,
		summary:  msg("CPU usage is high on {{ $labels.host }}"),
		describe: msg(`CPU usage has been above 90% for 5 minutes, and is {{ printf "%.1f" $value }}% now.`)},

	// APA HostCpuLoadSaturation (for 10m); the threshold is node-mixin's systemSaturationPerCoreThreshold: 2.
	{id: "host-cpu-load-saturation", name: "HostCpuLoadSaturation", severity: SeverityWarning, wait: 10 * time.Minute,
		expr:     `node_load1 / count without (cpu, mode) (node_cpu_seconds_total{mode="idle"}) > 2`,
		summary:  msg("The load is high on {{ $labels.host }}"),
		describe: msg(`The 1-minute load per core has been above 2 for 10 minutes, and is {{ printf "%.2f" $value }} now.`)},

	// APA HostOutOfMemory: less than 10% available for 2m, a warning.
	{id: "host-out-of-memory", name: "HostOutOfMemory", severity: SeverityWarning, wait: 2 * time.Minute,
		expr:     `node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes < 0.10`,
		summary:  msg("Memory is running out on {{ $labels.host }}"),
		describe: msg(`{{ $value | humanizePercentage }} of the memory is available, less than 10%.`)},
	// The same alert at half of APA's threshold, critical: no set has a second threshold for it, and
	// node-mixin's NodeMemoryHighUtilization (90% used) is the warning above.
	{id: "host-out-of-memory-critical", name: "HostOutOfMemory", severity: SeverityCritical, wait: 2 * time.Minute,
		expr:     `node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes < 0.05`,
		summary:  msg("Memory is almost exhausted on {{ $labels.host }}"),
		describe: msg(`{{ $value | humanizePercentage }} of the memory is available, less than 5%.`)},

	// APA HostSwapIsFillingUp: more than 80% of the swap used for 2m.
	{id: "host-swap-filling-up", name: "HostSwapIsFillingUp", severity: SeverityWarning, wait: 2 * time.Minute,
		expr:     `((1 - (node_memory_SwapFree_bytes / node_memory_SwapTotal_bytes)) * 100 > 80) and node_memory_SwapTotal_bytes > 0`,
		summary:  msg("Swap is filling up on {{ $labels.host }}"),
		describe: msg(`{{ printf "%.1f" $value }}% of the swap is used, more than 80%.`)},

	// APA HostOutOfDiskSpace: less than 10% left for 2m, on a filesystem that is not read-only. APA calls
	// this threshold critical; here it is the warning, and the critical one is below.
	{id: "host-out-of-disk-space", name: "HostOutOfDiskSpace", severity: SeverityWarning, wait: 2 * time.Minute,
		expr:     `(node_filesystem_avail_bytes{` + fsReal + `} / node_filesystem_size_bytes < 0.10) and on (host, device, mountpoint) node_filesystem_readonly == 0`,
		summary:  msg("Disk space is running out on {{ $labels.host }}: {{ $labels.mountpoint }}"),
		describe: msg(`{{ $value | humanizePercentage }} of {{ $labels.mountpoint }} ({{ $labels.device }}) is left, less than 10%.`)},
	// node-mixin NodeFilesystemAlmostOutOfSpace warns at fsSpaceAvailableWarningThreshold: 5, which is the
	// critical threshold the design of Beacon's monitoring asks for.
	{id: "host-out-of-disk-space-critical", name: "HostOutOfDiskSpace", severity: SeverityCritical, wait: 2 * time.Minute,
		expr:     `(node_filesystem_avail_bytes{` + fsReal + `} / node_filesystem_size_bytes < 0.05) and on (host, device, mountpoint) node_filesystem_readonly == 0`,
		summary:  msg("Disk space is almost exhausted on {{ $labels.host }}: {{ $labels.mountpoint }}"),
		describe: msg(`{{ $value | humanizePercentage }} of {{ $labels.mountpoint }} ({{ $labels.device }}) is left, less than 5%.`)},

	// APA HostDiskMayFillIn24Hours: the last 3 hours, continued, leave nothing within 24 hours.
	{id: "host-disk-may-fill-in-24-hours", name: "HostDiskMayFillIn24Hours", severity: SeverityWarning, wait: 2 * time.Minute,
		expr: `predict_linear(node_filesystem_avail_bytes{` + fsReal + `}[3h], 86400) <= 0 and node_filesystem_avail_bytes > 0 ` +
			`and on (host, device, mountpoint) node_filesystem_readonly == 0`,
		summary:  msg("The disk may fill within 24 hours on {{ $labels.host }}: {{ $labels.mountpoint }}"),
		describe: msg(`At the rate of the last 3 hours, {{ $labels.mountpoint }} ({{ $labels.device }}) has no space left within 24 hours.`)},

	// APA HostOutOfInodes: less than 10% of the inodes free for 2m. APA calls it critical; it is a warning
	// here, as the disk space at the same threshold is.
	{id: "host-out-of-inodes", name: "HostOutOfInodes", severity: SeverityWarning, wait: 2 * time.Minute,
		expr: `(node_filesystem_files_free / node_filesystem_files < 0.10 and on (host, device, mountpoint) node_filesystem_readonly == 0) ` +
			`and node_filesystem_files > 0`,
		summary:  msg("Inodes are running out on {{ $labels.host }}: {{ $labels.mountpoint }}"),
		describe: msg(`{{ $value | humanizePercentage }} of the inodes of {{ $labels.mountpoint }} ({{ $labels.device }}) are free, less than 10%.`)},

	// APA HostFilesystemDeviceError: for 2m, critical. n9e has the same metric above 0.
	{id: "host-filesystem-device-error", name: "HostFilesystemDeviceError", severity: SeverityCritical, wait: 2 * time.Minute,
		expr:     `node_filesystem_device_error{` + fsReal + `} == 1`,
		summary:  msg("A filesystem cannot be read on {{ $labels.host }}: {{ $labels.mountpoint }}"),
		describe: msg(`{{ $labels.mountpoint }} ({{ $labels.device }}) answers with an error when its statistics are read.`)},

	// No set has this as an alert of its own: they read node_filesystem_readonly only to leave read-only
	// filesystems out of the others. The value is the metric's own 1; the wait is that of the device
	// error, and the filesystems that are read-only by nature are left out.
	{id: "host-filesystem-read-only", name: "HostFilesystemReadOnly", severity: SeverityWarning, wait: 2 * time.Minute,
		expr:     `node_filesystem_readonly{fstype!~"^(fuse.*|tmpfs|cifs|nfs|squashfs|iso9660|erofs|romfs|cramfs)"} == 1`,
		summary:  msg("A filesystem is read-only on {{ $labels.host }}: {{ $labels.mountpoint }}"),
		describe: msg(`{{ $labels.mountpoint }} ({{ $labels.device }}) is mounted read-only, as the kernel remounts a filesystem after errors.`)},

	// APA HostFileDescriptorsLimitCritical: more than 90% for 2m, critical. node-mixin NodeFileDescriptorLimit
	// and n9e have the same 90%.
	{id: "host-file-descriptors-limit", name: "HostFileDescriptorsLimit", severity: SeverityCritical, wait: 2 * time.Minute,
		expr:     `node_filefd_allocated * 100 / node_filefd_maximum > 90`,
		summary:  msg("File descriptors are running out on {{ $labels.host }}"),
		describe: msg(`{{ printf "%.1f" $value }}% of the kernel's file descriptors are allocated, more than 90%.`)},

	// APA HostOomKillDetected: any kill within 30m, at once. n9e has the same over 1m.
	{id: "host-oom-kill-detected", name: "HostOomKillDetected", severity: SeverityWarning, atOnce: true,
		expr:     `increase(node_vmstat_oom_kill[30m]) > 0`,
		summary:  msg("The kernel killed a process for memory on {{ $labels.host }}"),
		describe: msg(`The OOM killer ran within the last 30 minutes.`)},

	// APA HostUnusualDiskIo: a disk busy more than 80% of the time for 5m. node-mixin's NodeDiskIOSaturation
	// reads node_disk_io_time_weighted_seconds_total, which the collector does not emit.
	{id: "host-unusual-disk-io", name: "HostUnusualDiskIo", severity: SeverityWarning, wait: 5 * time.Minute,
		expr:     `rate(node_disk_io_time_seconds_total[5m]) > 0.8`,
		summary:  msg("A disk is saturated on {{ $labels.host }}: {{ $labels.device }}"),
		describe: msg(`{{ $labels.device }} has been busy {{ $value | humanizePercentage }} of the time, more than 80%, for 5 minutes.`)},

	// APA HostNetworkReceiveErrors and HostNetworkTransmitErrors: more than 1% of the packets for 2m, which
	// is node-mixin's NodeNetworkReceiveErrs and NodeNetworkTransmitErrs threshold too.
	{id: "host-network-receive-errors", name: "HostNetworkReceiveErrors", severity: SeverityWarning, wait: 2 * time.Minute,
		expr: `(rate(node_network_receive_errs_total[2m]) / rate(node_network_receive_packets_total[2m]) > 0.01) ` +
			`and rate(node_network_receive_packets_total[2m]) > 0`,
		summary:  msg("A network interface receives errors on {{ $labels.host }}: {{ $labels.device }}"),
		describe: msg(`{{ $value | humanizePercentage }} of the packets {{ $labels.device }} received in the last 2 minutes had errors.`)},
	{id: "host-network-transmit-errors", name: "HostNetworkTransmitErrors", severity: SeverityWarning, wait: 2 * time.Minute,
		expr: `(rate(node_network_transmit_errs_total[2m]) / rate(node_network_transmit_packets_total[2m]) > 0.01) ` +
			`and rate(node_network_transmit_packets_total[2m]) > 0`,
		summary:  msg("A network interface has transmit errors on {{ $labels.host }}: {{ $labels.device }}"),
		describe: msg(`{{ $value | humanizePercentage }} of the packets {{ $labels.device }} sent in the last 2 minutes had errors.`)},

	// APA HostConntrackLimit: more than 80% for 5m, n9e's threshold too (node-mixin warns at 75%).
	{id: "host-conntrack-limit", name: "HostConntrackLimit", severity: SeverityWarning, wait: 5 * time.Minute,
		expr:     `(node_nf_conntrack_entries / node_nf_conntrack_entries_limit > 0.8) and node_nf_conntrack_entries_limit > 0`,
		summary:  msg("The connection tracking table is filling up on {{ $labels.host }}"),
		describe: msg(`{{ $value | humanizePercentage }} of the conntrack entries are in use, more than 80%.`)},

	// APA HostClockSkew, which is node-mixin's NodeClockSkewDetected: more than 50 ms and not getting
	// better, for 10m.
	{id: "host-clock-skew", name: "HostClockSkew", severity: SeverityWarning, wait: 10 * time.Minute,
		expr: `(node_timex_offset_seconds > 0.05 and deriv(node_timex_offset_seconds[5m]) >= 0) ` +
			`or (node_timex_offset_seconds < -0.05 and deriv(node_timex_offset_seconds[5m]) <= 0)`,
		summary:  msg("The clock is off on {{ $labels.host }}"),
		describe: msg(`The clock is {{ $value | humanizeDuration }} from its reference, more than 50 ms, and is not coming back.`)},

	// node-mixin NodeClockNotSynchronising: not synchronised over 5m, for 10m. The set also asks for
	// node_timex_maxerror_seconds >= 16, a metric the collector does not emit.
	{id: "host-clock-not-synchronising", name: "HostClockNotSynchronising", severity: SeverityWarning, wait: 10 * time.Minute,
		expr:     `min_over_time(node_timex_sync_status[5m]) == 0`,
		summary:  msg("The clock is not synchronising on {{ $labels.host }}"),
		describe: msg(`The kernel reports that no time server disciplines the clock. Check that NTP or chrony runs.`)},

	// process-exporter's namedprocess_namegroup_num_procs at 0, critical, as the design of Beacon's
	// monitoring has it: a process named in the collection configuration has no instance. No set has a
	// wait for it; 30 seconds pass over a restart.
	{id: "host-process-not-running", name: "HostProcessNotRunning", severity: SeverityCritical, wait: 30 * time.Second, atOnce: true,
		expr:     `namedprocess_namegroup_num_procs == 0`,
		summary:  msg("{{ $labels.groupname }} is not running on {{ $labels.host }}"),
		describe: msg(`No process of {{ $labels.groupname }} has run for 30 seconds.`)},

	// APA HostSystemdServiceCrashed: at once, a warning (node-mixin's NodeSystemdServiceFailed waits 5m).
	{id: "host-systemd-service-crashed", name: "HostSystemdServiceCrashed", severity: SeverityWarning,
		expr:     `node_systemd_unit_state{state="failed"} == 1`,
		summary:  msg("A systemd unit failed on {{ $labels.host }}: {{ $labels.name }}"),
		describe: msg(`{{ $labels.name }} is in the failed state.`)},

	// APA HostRebooted: up for less than 3 minutes, info.
	{id: "host-rebooted", name: "HostRebooted", severity: SeverityInfo,
		expr:     `(time() - node_boot_time_seconds) < 180`,
		summary:  msg("{{ $labels.host }} restarted"),
		describe: msg(`The machine booted {{ $value | humanizeDuration }} ago.`)},
}

// Builtin are the built-in rules, by id, as they are in force when nobody changed them.
func Builtin() []Rule {
	out := make([]Rule, 0, len(builtinHost))
	for _, b := range builtinHost {
		r := Rule{ID: b.id, Name: b.name, Expr: b.expr, For: Duration(b.wait), Severity: b.severity, Summary: b.summary,
			Description: b.describe, NotifyAtOnce: b.atOnce, Builtin: BuiltinHost}
		r.Normalize()
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b Rule) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// BuiltinRule is the built-in rule with id as it is when nobody changed it.
func BuiltinRule(id string) (Rule, bool) {
	for _, r := range Builtin() {
		if r.ID == id {
			return r, true
		}
	}
	return Rule{}, false
}

// InForce are the rules in force, by id: the built-in ones, each replaced by the stored rule of its id
// when there is one, and the other stored rules. A stored rule of a built-in's id keeps saying where it
// came from.
func InForce(stored []Rule) []Rule {
	byID := map[string]Rule{}
	for _, r := range Builtin() {
		byID[r.ID] = r
	}
	for _, r := range stored {
		if b, ok := byID[r.ID]; ok && b.Builtin != "" {
			r.Builtin = b.Builtin
		} else {
			r.Builtin = ""
		}
		byID[r.ID] = r
	}
	out := make([]Rule, 0, len(byID))
	for _, r := range byID {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b Rule) int { return strings.Compare(a.ID, b.ID) })
	return out
}
