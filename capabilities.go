package containerkit

import "strings"

// Capability is a Linux capability for [ContainerSpec.CapAdd] and
// [ContainerSpec.CapDrop]. The constants cover every capability of current
// kernels; a newer one can be given as Capability("NAME"). The "CAP_"
// prefix is optional, as it is for the Docker CLI.
type Capability string

// CapAll stands for every capability: CapDrop(CapAll) then CapAdd only what
// the process needs.
const CapAll Capability = "ALL"

// Linux capabilities, named as in capabilities(7) without the "CAP_"
// prefix. The ones the Engine grants by default are marked.
const (
	CapAuditControl      Capability = "AUDIT_CONTROL"
	CapAuditRead         Capability = "AUDIT_READ"
	CapAuditWrite        Capability = "AUDIT_WRITE" // default
	CapBlockSuspend      Capability = "BLOCK_SUSPEND"
	CapBPF               Capability = "BPF"
	CapCheckpointRestore Capability = "CHECKPOINT_RESTORE"
	CapChown             Capability = "CHOWN"        // default
	CapDACOverride       Capability = "DAC_OVERRIDE" // default
	CapDACReadSearch     Capability = "DAC_READ_SEARCH"
	CapFowner            Capability = "FOWNER" // default
	CapFsetid            Capability = "FSETID" // default
	CapIPCLock           Capability = "IPC_LOCK"
	CapIPCOwner          Capability = "IPC_OWNER"
	CapKill              Capability = "KILL" // default
	CapLease             Capability = "LEASE"
	CapLinuxImmutable    Capability = "LINUX_IMMUTABLE"
	CapMACAdmin          Capability = "MAC_ADMIN"
	CapMACOverride       Capability = "MAC_OVERRIDE"
	CapMknod             Capability = "MKNOD" // default
	CapNetAdmin          Capability = "NET_ADMIN"
	CapNetBindService    Capability = "NET_BIND_SERVICE" // default
	CapNetBroadcast      Capability = "NET_BROADCAST"
	CapNetRaw            Capability = "NET_RAW" // default
	CapPerfmon           Capability = "PERFMON"
	CapSetfcap           Capability = "SETFCAP" // default
	CapSetgid            Capability = "SETGID"  // default
	CapSetpcap           Capability = "SETPCAP" // default
	CapSetuid            Capability = "SETUID"  // default
	CapSysAdmin          Capability = "SYS_ADMIN"
	CapSysBoot           Capability = "SYS_BOOT"
	CapSysChroot         Capability = "SYS_CHROOT" // default
	CapSysModule         Capability = "SYS_MODULE"
	CapSysNice           Capability = "SYS_NICE"
	CapSysPacct          Capability = "SYS_PACCT"
	CapSysPtrace         Capability = "SYS_PTRACE"
	CapSysRawio          Capability = "SYS_RAWIO"
	CapSysResource       Capability = "SYS_RESOURCE"
	CapSysTime           Capability = "SYS_TIME"
	CapSysTTYConfig      Capability = "SYS_TTY_CONFIG"
	CapSyslog            Capability = "SYSLOG"
	CapWakeAlarm         Capability = "WAKE_ALARM"
)

// valid reports whether c looks like a capability name: letters, digits
// and underscores, with an optional "CAP_" prefix.
func (c Capability) valid() bool {
	name := strings.TrimPrefix(strings.ToUpper(string(c)), "CAP_")
	if name == "" {
		return false
	}
	for _, r := range name {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}
