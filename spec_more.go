package containerkit

import (
	"maps"
	"slices"
	"strings"
)

// extraSpec holds the less common container settings. It is kept apart
// from ContainerSpec's core fields so the conversions read in two passes:
// the everyday settings, then these.
type extraSpec struct {
	domainName      string
	macAddress      string
	volumesFrom     []string
	volumeDriver    string
	networkMode     string
	networkDisabled bool
	dns             []string
	dnsOptions      []string
	dnsSearch       []string
	groupAdd        []string
	logDriver       string
	logOptions      map[string]string
	shmSize         int64
	memReservation  int64
	memSwap         int64
	memSwappiness   *int64
	cpuShares       int64
	cpuPeriod       int64
	cpuQuota        int64
	cpusetCPUs      string
	cpusetMems      string
	cpuCount        int64
	cpuPercent      int64
	cpuRTPeriod     int64
	cpuRTRuntime    int64
	pidsLimit       *int64
	oomScoreAdj     int
	oomKillDisable  bool
	blkioWeight     uint16
	blkioWeightDev  []weightDevice
	blkioReadBps    []throttleDevice
	blkioWriteBps   []throttleDevice
	blkioReadIOps   []throttleDevice
	blkioWriteIOps  []throttleDevice
	ulimits         []ulimit
	sysctls         map[string]string
	securityOpt     []string
	storageOpt      map[string]string
	devices         []deviceMapping
	deviceCgroup    []string
	gpus            []gpuRequest
	ipcMode         string
	pidMode         string
	utsMode         string
	usernsMode      string
	cgroupnsMode    string
	cgroupParent    string
	isolation       string
	runtime         string
	annotations     map[string]string
	links           []string
	umask           *uint32
	tmpfsOpts       map[string]string // target -> mount options, Engine form

	// Engine only.
	consoleSize *[2]uint

	// Compose only.
	containerName    string
	envFiles         []string
	labelFiles       []string
	secrets          []fileRef
	configs          []fileRef
	pullPolicy       string
	attach           *bool
	extendsFile      string
	extendsService   string
	useAPISocket     bool
	postStart        []hook
	preStop          []hook
	watch            []watchRule
	externalLinks    []string
	scale            *int
	deployMode       string
	reserveCPUs      float64
	reserveMemory    int64
	placement        []string
	models           []string
	pullRefreshAfter string
}

type weightDevice struct {
	path   string
	weight uint16
}

type throttleDevice struct {
	path string
	rate uint64
}

type ulimit struct {
	name       string
	soft, hard int64
}

type deviceMapping struct {
	host, container, perms string
}

type gpuRequest struct {
	driver string
	count  int
	ids    []string
	caps   []string
}

type fileRef struct {
	source, target string
	uid, gid       string
	mode           *uint32
}

type hook struct {
	command []string
	user    string
}

type watchRule struct {
	path, action, target string
	ignore               []string
}

// PullPolicy controls when Compose pulls a service image.
type PullPolicy string

// Pull policies accepted by [ContainerSpec.PullPolicy].
const (
	PullAlways  PullPolicy = "always"
	PullMissing PullPolicy = "missing"
	PullNever   PullPolicy = "never"
	PullBuild   PullPolicy = "build"
	PullDaily   PullPolicy = "daily"
	PullWeekly  PullPolicy = "weekly"
)

// WatchAction is what Compose watch does when a watched path changes.
type WatchAction string

// Watch actions accepted by [ContainerSpec.Watch].
const (
	WatchSync        WatchAction = "sync"
	WatchRebuild     WatchAction = "rebuild"
	WatchSyncRestart WatchAction = "sync+restart"
	WatchRestart     WatchAction = "restart"
	WatchSyncExec    WatchAction = "sync+exec"
)

// DomainName sets the container's DNS domain name.
func (s *ContainerSpec) DomainName(name string) *ContainerSpec {
	s.x.domainName = name
	return s
}

// MacAddress sets the MAC address on the container's primary network.
func (s *ContainerSpec) MacAddress(mac string) *ContainerSpec {
	s.x.macAddress = mac
	return s
}

// VolumesFrom mounts every volume of other containers (Engine) or services
// (Compose). Append ":ro" for read-only.
func (s *ContainerSpec) VolumesFrom(sources ...string) *ContainerSpec {
	s.x.volumesFrom = append(s.x.volumesFrom, sources...)
	return s
}

// VolumeDriver sets the default driver for volumes this container creates.
func (s *ContainerSpec) VolumeDriver(driver string) *ContainerSpec {
	s.x.volumeDriver = driver
	return s
}

// NetworkMode sets a network mode other than a named network: "host",
// "none", "bridge", "container:NAME" or "service:NAME" (Compose). It cannot
// be combined with [ContainerSpec.Network].
func (s *ContainerSpec) NetworkMode(mode string) *ContainerSpec {
	if mode == "" {
		s.errs.add("NetworkMode: empty")
		return s
	}
	s.x.networkMode = mode
	return s
}

// NetworkDisabled starts the container with networking off. Engine only;
// in Compose use NetworkMode("none").
func (s *ContainerSpec) NetworkDisabled() *ContainerSpec {
	s.x.networkDisabled = true
	return s
}

// DNS sets custom DNS server addresses.
func (s *ContainerSpec) DNS(servers ...string) *ContainerSpec {
	s.x.dns = append(s.x.dns, servers...)
	return s
}

// DNSOption adds resolv.conf options, such as "ndots:2".
func (s *ContainerSpec) DNSOption(options ...string) *ContainerSpec {
	s.x.dnsOptions = append(s.x.dnsOptions, options...)
	return s
}

// DNSSearch adds DNS search domains.
func (s *ContainerSpec) DNSSearch(domains ...string) *ContainerSpec {
	s.x.dnsSearch = append(s.x.dnsSearch, domains...)
	return s
}

// GroupAdd adds supplementary groups for the container process.
func (s *ContainerSpec) GroupAdd(groups ...string) *ContainerSpec {
	s.x.groupAdd = append(s.x.groupAdd, groups...)
	return s
}

// Logging sets the log driver, such as "json-file" or "syslog", and its
// options. opts may be nil.
func (s *ContainerSpec) Logging(driver string, opts map[string]string) *ContainerSpec {
	s.x.logDriver = driver
	s.x.logOptions = maps.Clone(opts)
	return s
}

// ShmSize sets the size of /dev/shm in bytes.
func (s *ContainerSpec) ShmSize(bytes int64) *ContainerSpec {
	s.x.shmSize = bytes
	return s
}

// MemoryReservation sets a soft memory limit in bytes.
func (s *ContainerSpec) MemoryReservation(bytes int64) *ContainerSpec {
	s.x.memReservation = bytes
	return s
}

// MemorySwap sets memory plus swap in bytes; -1 allows unlimited swap.
func (s *ContainerSpec) MemorySwap(bytes int64) *ContainerSpec {
	s.x.memSwap = bytes
	return s
}

// MemorySwappiness tunes swappiness, 0 to 100.
func (s *ContainerSpec) MemorySwappiness(v int64) *ContainerSpec {
	if v < 0 || v > 100 {
		s.errs.add("MemorySwappiness: %d not in 0-100", v)
		return s
	}
	s.x.memSwappiness = &v
	return s
}

// CPUShares sets the relative CPU weight.
func (s *ContainerSpec) CPUShares(shares int64) *ContainerSpec {
	s.x.cpuShares = shares
	return s
}

// CPUPeriod sets the CFS scheduler period in microseconds.
func (s *ContainerSpec) CPUPeriod(us int64) *ContainerSpec {
	s.x.cpuPeriod = us
	return s
}

// CPUQuota sets the CFS scheduler quota in microseconds per period.
func (s *ContainerSpec) CPUQuota(us int64) *ContainerSpec {
	s.x.cpuQuota = us
	return s
}

// CPUSet pins the container to CPUs, such as "0-3" or "0,2".
func (s *ContainerSpec) CPUSet(cpus string) *ContainerSpec {
	s.x.cpusetCPUs = cpus
	return s
}

// CPUSetMems pins the container to NUMA memory nodes.
func (s *ContainerSpec) CPUSetMems(mems string) *ContainerSpec {
	s.x.cpusetMems = mems
	return s
}

// CPUCount sets the usable CPU count (Windows).
func (s *ContainerSpec) CPUCount(n int64) *ContainerSpec {
	s.x.cpuCount = n
	return s
}

// CPUPercent sets the usable CPU percentage (Windows).
func (s *ContainerSpec) CPUPercent(p int64) *ContainerSpec {
	s.x.cpuPercent = p
	return s
}

// CPURealtime sets the real-time scheduler period and runtime in
// microseconds.
func (s *ContainerSpec) CPURealtime(periodUs, runtimeUs int64) *ContainerSpec {
	s.x.cpuRTPeriod, s.x.cpuRTRuntime = periodUs, runtimeUs
	return s
}

// PidsLimit caps the number of processes; -1 is unlimited.
func (s *ContainerSpec) PidsLimit(n int64) *ContainerSpec {
	s.x.pidsLimit = &n
	return s
}

// OOMScoreAdj tunes the kernel OOM killer preference, -1000 to 1000.
func (s *ContainerSpec) OOMScoreAdj(score int) *ContainerSpec {
	if score < -1000 || score > 1000 {
		s.errs.add("OOMScoreAdj: %d not in -1000..1000", score)
		return s
	}
	s.x.oomScoreAdj = score
	return s
}

// OOMKillDisable stops the OOM killer from killing this container.
func (s *ContainerSpec) OOMKillDisable() *ContainerSpec {
	s.x.oomKillDisable = true
	return s
}

// BlkioWeight sets the relative block IO weight, 10 to 1000.
func (s *ContainerSpec) BlkioWeight(weight uint16) *ContainerSpec {
	s.x.blkioWeight = weight
	return s
}

// BlkioWeightDevice sets the block IO weight for one device.
func (s *ContainerSpec) BlkioWeightDevice(path string, weight uint16) *ContainerSpec {
	s.x.blkioWeightDev = append(s.x.blkioWeightDev, weightDevice{path, weight})
	return s
}

// BlkioReadBps limits reads from a device, in bytes per second.
func (s *ContainerSpec) BlkioReadBps(path string, rate uint64) *ContainerSpec {
	s.x.blkioReadBps = append(s.x.blkioReadBps, throttleDevice{path, rate})
	return s
}

// BlkioWriteBps limits writes to a device, in bytes per second.
func (s *ContainerSpec) BlkioWriteBps(path string, rate uint64) *ContainerSpec {
	s.x.blkioWriteBps = append(s.x.blkioWriteBps, throttleDevice{path, rate})
	return s
}

// BlkioReadIOps limits reads from a device, in operations per second.
func (s *ContainerSpec) BlkioReadIOps(path string, rate uint64) *ContainerSpec {
	s.x.blkioReadIOps = append(s.x.blkioReadIOps, throttleDevice{path, rate})
	return s
}

// BlkioWriteIOps limits writes to a device, in operations per second.
func (s *ContainerSpec) BlkioWriteIOps(path string, rate uint64) *ContainerSpec {
	s.x.blkioWriteIOps = append(s.x.blkioWriteIOps, throttleDevice{path, rate})
	return s
}

// Ulimit sets a resource limit, such as Ulimit("nofile", 65536, 65536).
func (s *ContainerSpec) Ulimit(name string, soft, hard int64) *ContainerSpec {
	if name == "" || soft > hard {
		s.errs.add("Ulimit %q: name required and soft <= hard", name)
		return s
	}
	s.x.ulimits = append(s.x.ulimits, ulimit{name, soft, hard})
	return s
}

// Sysctl sets a namespaced kernel parameter, such as
// Sysctl("net.ipv4.ip_forward", "1").
func (s *ContainerSpec) Sysctl(key, value string) *ContainerSpec {
	if s.x.sysctls == nil {
		s.x.sysctls = map[string]string{}
	}
	s.x.sysctls[key] = value
	return s
}

// SecurityOpt adds security options, such as "no-new-privileges:true" or
// "seccomp=unconfined".
func (s *ContainerSpec) SecurityOpt(opts ...string) *ContainerSpec {
	s.x.securityOpt = append(s.x.securityOpt, opts...)
	return s
}

// StorageOpt sets a storage driver option, such as StorageOpt("size", "10G").
func (s *ContainerSpec) StorageOpt(key, value string) *ContainerSpec {
	if s.x.storageOpt == nil {
		s.x.storageOpt = map[string]string{}
	}
	s.x.storageOpt[key] = value
	return s
}

// Device exposes a host device inside the container. perms is a mix of
// "r", "w" and "m"; empty means "rwm".
func (s *ContainerSpec) Device(hostPath, containerPath, perms string) *ContainerSpec {
	if containerPath == "" {
		containerPath = hostPath
	}
	if perms == "" {
		perms = "rwm"
	}
	s.x.devices = append(s.x.devices, deviceMapping{hostPath, containerPath, perms})
	return s
}

// DeviceCgroupRule adds device cgroup rules, such as "c 1:3 mr".
func (s *ContainerSpec) DeviceCgroupRule(rules ...string) *ContainerSpec {
	s.x.deviceCgroup = append(s.x.deviceCgroup, rules...)
	return s
}

// GPUs requests count GPUs with the "gpu" capability; -1 requests all.
func (s *ContainerSpec) GPUs(count int) *ContainerSpec {
	s.x.gpus = append(s.x.gpus, gpuRequest{count: count, caps: []string{"gpu"}})
	return s
}

// DeviceRequest requests devices from a driver, such as
// DeviceRequest("nvidia", 0, []string{"GPU-3a23c669"}, "gpu", "utility").
// A count of -1 requests all.
func (s *ContainerSpec) DeviceRequest(driver string, count int, ids []string, capabilities ...string) *ContainerSpec {
	s.x.gpus = append(s.x.gpus, gpuRequest{driver: driver, count: count, ids: slices.Clone(ids), caps: slices.Clone(capabilities)})
	return s
}

// IpcMode sets the IPC namespace: "private", "shareable", "host",
// "container:NAME" or "service:NAME" (Compose).
func (s *ContainerSpec) IpcMode(mode string) *ContainerSpec {
	s.x.ipcMode = mode
	return s
}

// PidMode sets the PID namespace: "host", "container:NAME" or
// "service:NAME" (Compose).
func (s *ContainerSpec) PidMode(mode string) *ContainerSpec {
	s.x.pidMode = mode
	return s
}

// UTSMode sets the UTS namespace, such as "host".
func (s *ContainerSpec) UTSMode(mode string) *ContainerSpec {
	s.x.utsMode = mode
	return s
}

// UsernsMode sets the user namespace, such as "host".
func (s *ContainerSpec) UsernsMode(mode string) *ContainerSpec {
	s.x.usernsMode = mode
	return s
}

// CgroupnsMode sets the cgroup namespace: "host" or "private".
func (s *ContainerSpec) CgroupnsMode(mode string) *ContainerSpec {
	s.x.cgroupnsMode = mode
	return s
}

// CgroupParent sets the parent cgroup.
func (s *ContainerSpec) CgroupParent(parent string) *ContainerSpec {
	s.x.cgroupParent = parent
	return s
}

// Isolation sets the isolation technology (Windows): "process" or
// "hyperv".
func (s *ContainerSpec) Isolation(isolation string) *ContainerSpec {
	s.x.isolation = isolation
	return s
}

// Runtime selects an OCI runtime, such as "runc" or "nvidia".
func (s *ContainerSpec) Runtime(runtime string) *ContainerSpec {
	s.x.runtime = runtime
	return s
}

// Annotation sets an OCI annotation passed to the runtime.
func (s *ContainerSpec) Annotation(key, value string) *ContainerSpec {
	if s.x.annotations == nil {
		s.x.annotations = map[string]string{}
	}
	s.x.annotations[key] = value
	return s
}

// Link adds a legacy link to another container (Engine) or service
// (Compose). alias may be empty.
func (s *ContainerSpec) Link(target, alias string) *ContainerSpec {
	if alias != "" {
		target += ":" + alias
	}
	s.x.links = append(s.x.links, target)
	return s
}

// Umask sets the file mode creation mask of the container process.
func (s *ContainerSpec) Umask(mask uint32) *ContainerSpec {
	s.x.umask = &mask
	return s
}

// TmpfsWithOptions mounts an in-memory filesystem at target with mount
// options, such as "size=64m,mode=1777".
func (s *ContainerSpec) TmpfsWithOptions(target, options string) *ContainerSpec {
	if !strings.HasPrefix(target, "/") {
		s.errs.add("TmpfsWithOptions: target %q must be absolute", target)
		return s
	}
	if s.x.tmpfsOpts == nil {
		s.x.tmpfsOpts = map[string]string{}
	}
	s.x.tmpfsOpts[target] = options
	return s
}

// ConsoleSize sets the initial TTY size. Engine only.
func (s *ContainerSpec) ConsoleSize(height, width uint) *ContainerSpec {
	s.x.consoleSize = &[2]uint{height, width}
	return s
}

// ContainerName fixes the Compose container name instead of
// "project-service-N". Compose only; on the Engine the spec name is the
// container name.
func (s *ContainerSpec) ContainerName(name string) *ContainerSpec {
	s.x.containerName = name
	return s
}

// EnvFile reads environment variables from a file. Compose only; on the
// Engine use [ContainerSpec.EnvMap].
func (s *ContainerSpec) EnvFile(paths ...string) *ContainerSpec {
	s.x.envFiles = append(s.x.envFiles, paths...)
	return s
}

// LabelFile reads labels from a file. Compose only.
func (s *ContainerSpec) LabelFile(paths ...string) *ContainerSpec {
	s.x.labelFiles = append(s.x.labelFiles, paths...)
	return s
}

// UseSecret mounts the project secret name at /run/secrets/target (target may
// be empty for the name). Compose only; declare it with
// [Project.SecretFile] or [Project.SecretEnv].
func (s *ContainerSpec) UseSecret(name, target string) *ContainerSpec {
	s.x.secrets = append(s.x.secrets, fileRef{source: name, target: target})
	return s
}

// UseConfig mounts the project config name at target (default /name).
// Compose only; declare it with [Project.ConfigFromFile] or
// [Project.ConfigContent].
func (s *ContainerSpec) UseConfig(name, target string) *ContainerSpec {
	s.x.configs = append(s.x.configs, fileRef{source: name, target: target})
	return s
}

// PullPolicy sets when Compose pulls the image. Compose only.
func (s *ContainerSpec) PullPolicy(policy PullPolicy) *ContainerSpec {
	s.x.pullPolicy = string(policy)
	return s
}

// PullRefreshAfter re-pulls the image when the local copy is older than a
// duration such as "24h". Compose only.
func (s *ContainerSpec) PullRefreshAfter(d string) *ContainerSpec {
	s.x.pullRefreshAfter = d
	return s
}

// Attach controls whether Compose streams this service's logs in an
// attached up. Compose only.
func (s *ContainerSpec) Attach(attach bool) *ContainerSpec {
	s.x.attach = &attach
	return s
}

// Extends inherits configuration from service in file (empty file means
// the same project). Resolved when the project is loaded from YAML.
// Compose only.
func (s *ContainerSpec) Extends(file, service string) *ContainerSpec {
	s.x.extendsFile, s.x.extendsService = file, service
	return s
}

// UseAPISocket mounts the Docker API socket with the caller's credentials.
// Compose only.
func (s *ContainerSpec) UseAPISocket() *ContainerSpec {
	s.x.useAPISocket = true
	return s
}

// PostStart runs command inside the container after it starts. Compose
// only.
func (s *ContainerSpec) PostStart(user string, command ...string) *ContainerSpec {
	s.x.postStart = append(s.x.postStart, hook{command: slices.Clone(command), user: user})
	return s
}

// PreStop runs command inside the container before it stops. Compose only.
func (s *ContainerSpec) PreStop(user string, command ...string) *ContainerSpec {
	s.x.preStop = append(s.x.preStop, hook{command: slices.Clone(command), user: user})
	return s
}

// Watch adds a Compose watch rule: when path changes, do action, syncing to
// target for sync actions. Compose only.
func (s *ContainerSpec) Watch(path string, action WatchAction, target string, ignore ...string) *ContainerSpec {
	s.x.watch = append(s.x.watch, watchRule{path: path, action: string(action), target: target, ignore: slices.Clone(ignore)})
	return s
}

// ExternalLink links to a container outside the project. Compose only.
func (s *ContainerSpec) ExternalLink(container, alias string) *ContainerSpec {
	if alias != "" {
		container += ":" + alias
	}
	s.x.externalLinks = append(s.x.externalLinks, container)
	return s
}

// Scale sets the default container count, outside deploy. Compose only;
// prefer [ContainerSpec.Replicas].
func (s *ContainerSpec) Scale(n int) *ContainerSpec {
	s.x.scale = &n
	return s
}

// DeployGlobal runs one task per node instead of a replica count. Compose
// deploy and swarm only.
func (s *ContainerSpec) DeployGlobal() *ContainerSpec {
	s.x.deployMode = "global"
	return s
}

// Reserve reserves CPU cores and memory bytes for the service. Compose
// deploy and swarm only.
func (s *ContainerSpec) Reserve(cpus float64, memoryBytes int64) *ContainerSpec {
	s.x.reserveCPUs, s.x.reserveMemory = cpus, memoryBytes
	return s
}

// PlacementConstraint adds a placement constraint, such as
// "node.role==manager". Compose deploy and swarm only.
func (s *ContainerSpec) PlacementConstraint(exprs ...string) *ContainerSpec {
	s.x.placement = append(s.x.placement, exprs...)
	return s
}

// UseModel gives the service access to the project model name. Compose
// only; declare it with [Project.Model].
func (s *ContainerSpec) UseModel(names ...string) *ContainerSpec {
	s.x.models = append(s.x.models, names...)
	return s
}

// engineOnlyExtra and composeOnlyExtra name the extra settings one runtime
// cannot honor, for the conversion errors.
func (x *extraSpec) engineOnly() []string {
	var out []string
	if x.consoleSize != nil {
		out = append(out, "ConsoleSize")
	}
	if x.networkDisabled {
		out = append(out, "NetworkDisabled")
	}
	return out
}

func (x *extraSpec) composeOnly() []string {
	var out []string
	add := func(set bool, name string) {
		if set {
			out = append(out, name)
		}
	}
	add(x.containerName != "", "ContainerName")
	add(len(x.envFiles) > 0, "EnvFile")
	add(len(x.labelFiles) > 0, "LabelFile")
	add(len(x.secrets) > 0, "UseSecret")
	add(len(x.configs) > 0, "UseConfig")
	add(x.pullPolicy != "", "PullPolicy")
	add(x.pullRefreshAfter != "", "PullRefreshAfter")
	add(x.attach != nil, "Attach")
	add(x.extendsService != "", "Extends")
	add(x.useAPISocket, "UseAPISocket")
	add(len(x.postStart) > 0, "PostStart")
	add(len(x.preStop) > 0, "PreStop")
	add(len(x.watch) > 0, "Watch")
	add(len(x.externalLinks) > 0, "ExternalLink")
	add(x.scale != nil, "Scale")
	add(x.deployMode != "", "DeployGlobal")
	add(x.reserveCPUs > 0 || x.reserveMemory > 0, "Reserve")
	add(len(x.placement) > 0, "PlacementConstraint")
	add(len(x.models) > 0, "UseModel")
	return out
}
