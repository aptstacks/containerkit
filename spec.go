package containerkit

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// RestartPolicy is a container restart policy, valid on the Engine and in
// Compose.
type RestartPolicy string

// Restart policies accepted by [ContainerSpec.Restart].
const (
	RestartNo            RestartPolicy = "no"
	RestartAlways        RestartPolicy = "always"
	RestartOnFailure     RestartPolicy = "on-failure"
	RestartUnlessStopped RestartPolicy = "unless-stopped"
)

// Protocol is the transport of a published or exposed port.
type Protocol string

// Port protocols accepted by [ContainerSpec.PortProto].
const (
	TCP  Protocol = "tcp"
	UDP  Protocol = "udp"
	SCTP Protocol = "sctp"
)

type portSpec struct {
	host      uint16
	container uint16
	proto     Protocol
	hostIP    string
}

type mountKind string

const (
	mountBind   mountKind = "bind"
	mountVolume mountKind = "volume"
	mountTmpfs  mountKind = "tmpfs"
)

type mountSpec struct {
	kind     mountKind
	source   string
	target   string
	readOnly bool
	mountOpts
}

type networkSpec struct {
	name    string
	aliases []string
}

type dependency struct {
	service   string
	condition string
}

// ContainerSpec describes one container. The same spec runs on the Engine
// ([Containers.Run], [Containers.Create]) and becomes a Compose service
// ([Project.Service]).
//
// Settings are chained methods that return the spec. A few settings only
// mean something in one runtime; their doc says so, and the runtime that
// cannot honor them reports an error instead of ignoring them silently.
//
// A ContainerSpec is not safe for concurrent mutation.
type ContainerSpec struct {
	name        string
	image       string
	command     []string
	entrypoint  []string
	env         map[string]string
	envOrder    []string
	workDir     string
	user        string
	hostname    string
	labels      map[string]string
	ports       []portSpec
	expose      []portSpec
	mounts      []mountSpec
	networks    []networkSpec
	restart     RestartPolicy
	memory      int64
	cpus        float64
	privileged  bool
	readOnly    bool
	init        bool
	tty         bool
	stdinOpen   bool
	capAdd      []string
	capDrop     []string
	extraHosts  []string
	stopSignal  string
	stopTimeout *time.Duration
	health      *HealthCheck
	platform    string

	// Engine only.
	autoRemove bool

	// Compose only.
	dependsOn []dependency
	replicas  *int
	profiles  []string
	build     *ImageBuild

	x extraSpec

	errs errList
}

// NewContainer starts a spec. name is the container name on the Engine and
// the service name in Compose. It may be empty for an Engine container that
// should get a generated name.
func NewContainer(name string) *ContainerSpec {
	return &ContainerSpec{name: name}
}

// Name returns the name given to [NewContainer].
func (s *ContainerSpec) Name() string { return s.name }

// Image sets the image reference, such as "nginx:alpine". Required unless
// [ContainerSpec.Build] is set.
func (s *ContainerSpec) Image(ref string) *ContainerSpec {
	if strings.TrimSpace(ref) == "" {
		s.errs.add("Image: reference is empty")
	}
	s.image = ref
	return s
}

// Command overrides the image CMD with an exec-form argument list.
func (s *ContainerSpec) Command(args ...string) *ContainerSpec {
	s.command = slices.Clone(args)
	return s
}

// Entrypoint overrides the image ENTRYPOINT with an exec-form argument list.
func (s *ContainerSpec) Entrypoint(args ...string) *ContainerSpec {
	s.entrypoint = slices.Clone(args)
	return s
}

// Env sets one environment variable. A later call with the same key wins.
func (s *ContainerSpec) Env(key, value string) *ContainerSpec {
	if key == "" || strings.Contains(key, "=") {
		s.errs.add("Env: invalid key %q", key)
		return s
	}
	if s.env == nil {
		s.env = map[string]string{}
	}
	if _, ok := s.env[key]; !ok {
		s.envOrder = append(s.envOrder, key)
	}
	s.env[key] = value
	return s
}

// EnvMap sets every entry of vars, in sorted key order.
func (s *ContainerSpec) EnvMap(vars map[string]string) *ContainerSpec {
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		s.Env(k, vars[k])
	}
	return s
}

// WorkDir sets the working directory inside the container.
func (s *ContainerSpec) WorkDir(dir string) *ContainerSpec {
	s.workDir = dir
	return s
}

// User sets the user (and optional group) the process runs as, such as
// "1000:1000" or "nobody".
func (s *ContainerSpec) User(user string) *ContainerSpec {
	s.user = user
	return s
}

// Hostname sets the container hostname.
func (s *ContainerSpec) Hostname(name string) *ContainerSpec {
	s.hostname = name
	return s
}

// Label sets one container label.
func (s *ContainerSpec) Label(key, value string) *ContainerSpec {
	if key == "" {
		s.errs.add("Label: key is empty")
		return s
	}
	if s.labels == nil {
		s.labels = map[string]string{}
	}
	s.labels[key] = value
	return s
}

// Port publishes containerPort/tcp on hostPort on every host interface.
// A hostPort of 0 lets the daemon pick a free port.
func (s *ContainerSpec) Port(hostPort, containerPort uint16) *ContainerSpec {
	return s.PortProto(hostPort, containerPort, TCP)
}

// PortProto publishes containerPort with the given protocol on hostPort.
func (s *ContainerSpec) PortProto(hostPort, containerPort uint16, proto Protocol) *ContainerSpec {
	return s.addPort(portSpec{host: hostPort, container: containerPort, proto: proto})
}

// PortOnIP publishes containerPort/tcp on hostPort bound to one host
// address, such as "127.0.0.1".
func (s *ContainerSpec) PortOnIP(hostIP string, hostPort, containerPort uint16) *ContainerSpec {
	return s.addPort(portSpec{host: hostPort, container: containerPort, proto: TCP, hostIP: hostIP})
}

func (s *ContainerSpec) addPort(p portSpec) *ContainerSpec {
	if p.container == 0 {
		s.errs.add("Port: container port is 0")
		return s
	}
	if !validProto(p.proto) {
		s.errs.add("Port: unknown protocol %q", p.proto)
		return s
	}
	s.ports = append(s.ports, p)
	return s
}

// Expose declares a container port/tcp without publishing it on the host.
func (s *ContainerSpec) Expose(containerPort uint16) *ContainerSpec {
	if containerPort == 0 {
		s.errs.add("Expose: port is 0")
		return s
	}
	s.expose = append(s.expose, portSpec{container: containerPort, proto: TCP})
	return s
}

// Bind mounts a host path at target. A relative hostPath is resolved against
// the current directory on the Engine, and against the project working
// directory in Compose.
func (s *ContainerSpec) Bind(hostPath, target string, readOnly bool) *ContainerSpec {
	return s.addMount(mountSpec{kind: mountBind, source: hostPath, target: target, readOnly: readOnly})
}

// Volume mounts the named volume at target. In a [Project] the volume is
// declared automatically unless [Project.NamedVolume] configures it.
func (s *ContainerSpec) Volume(name, target string) *ContainerSpec {
	return s.addMount(mountSpec{kind: mountVolume, source: name, target: target})
}

// VolumeReadOnly mounts the named volume at target, read-only.
func (s *ContainerSpec) VolumeReadOnly(name, target string) *ContainerSpec {
	return s.addMount(mountSpec{kind: mountVolume, source: name, target: target, readOnly: true})
}

// Tmpfs mounts an in-memory filesystem at target.
func (s *ContainerSpec) Tmpfs(target string) *ContainerSpec {
	return s.addMount(mountSpec{kind: mountTmpfs, target: target})
}

func (s *ContainerSpec) addMount(m mountSpec) *ContainerSpec {
	if errs := m.mountErrors(); len(errs) > 0 {
		for _, e := range errs {
			s.errs.add("%s mount %q: %s", m.kind, m.target, e)
		}
		return s
	}
	s.mounts = append(s.mounts, m)
	return s
}

// Network attaches the container to a network with optional DNS aliases.
// The first network becomes the Engine network mode. In a [Project] the
// network is declared automatically unless [Project.NamedNetwork] configures
// it.
func (s *ContainerSpec) Network(name string, aliases ...string) *ContainerSpec {
	if name == "" {
		s.errs.add("Network: name is empty")
		return s
	}
	s.networks = append(s.networks, networkSpec{name: name, aliases: slices.Clone(aliases)})
	return s
}

// Restart sets the restart policy.
func (s *ContainerSpec) Restart(policy RestartPolicy) *ContainerSpec {
	switch policy {
	case RestartNo, RestartAlways, RestartOnFailure, RestartUnlessStopped:
		s.restart = policy
	default:
		s.errs.add("Restart: unknown policy %q", policy)
	}
	return s
}

// MemoryLimit caps memory in bytes. Use the [MiB] and [GiB] constants:
// MemoryLimit(512 * containerkit.MiB).
func (s *ContainerSpec) MemoryLimit(bytes int64) *ContainerSpec {
	if bytes <= 0 {
		s.errs.add("MemoryLimit: must be positive")
		return s
	}
	s.memory = bytes
	return s
}

// CPULimit caps CPU in cores, such as 0.5 or 2.
func (s *ContainerSpec) CPULimit(cores float64) *ContainerSpec {
	if cores <= 0 {
		s.errs.add("CPULimit: must be positive")
		return s
	}
	s.cpus = cores
	return s
}

// Privileged gives the container extended host privileges.
func (s *ContainerSpec) Privileged() *ContainerSpec {
	s.privileged = true
	return s
}

// ReadOnlyRootfs mounts the container root filesystem read-only.
func (s *ContainerSpec) ReadOnlyRootfs() *ContainerSpec {
	s.readOnly = true
	return s
}

// Init runs an init process as PID 1 that reaps zombies and forwards signals.
func (s *ContainerSpec) Init() *ContainerSpec {
	s.init = true
	return s
}

// TTY allocates a pseudo-terminal.
func (s *ContainerSpec) TTY() *ContainerSpec {
	s.tty = true
	return s
}

// StdinOpen keeps stdin open.
func (s *ContainerSpec) StdinOpen() *ContainerSpec {
	s.stdinOpen = true
	return s
}

// CapAdd adds Linux capabilities, such as [CapNetAdmin].
func (s *ContainerSpec) CapAdd(caps ...Capability) *ContainerSpec {
	s.capAdd = s.addCaps("CapAdd", s.capAdd, caps)
	return s
}

// CapDrop drops Linux capabilities, such as [CapAll].
func (s *ContainerSpec) CapDrop(caps ...Capability) *ContainerSpec {
	s.capDrop = s.addCaps("CapDrop", s.capDrop, caps)
	return s
}

func (s *ContainerSpec) addCaps(method string, list []string, caps []Capability) []string {
	for _, c := range caps {
		if !c.valid() {
			s.errs.add("%s: invalid capability %q", method, c)
			continue
		}
		list = append(list, string(c))
	}
	return list
}

// ExtraHost adds an /etc/hosts entry mapping host to ip. Use
// "host-gateway" as ip for the daemon host.
func (s *ContainerSpec) ExtraHost(host, ip string) *ContainerSpec {
	if host == "" || ip == "" {
		s.errs.add("ExtraHost: host and ip are required")
		return s
	}
	s.extraHosts = append(s.extraHosts, host+":"+ip)
	return s
}

// StopSignal sets the signal sent to stop the container, such as "SIGINT".
func (s *ContainerSpec) StopSignal(signal string) *ContainerSpec {
	s.stopSignal = signal
	return s
}

// StopTimeout sets how long a stop waits before killing the container.
func (s *ContainerSpec) StopTimeout(d time.Duration) *ContainerSpec {
	if d < 0 {
		s.errs.add("StopTimeout: negative duration")
		return s
	}
	s.stopTimeout = &d
	return s
}

// Healthcheck sets the health probe.
func (s *ContainerSpec) Healthcheck(h HealthCheck) *ContainerSpec {
	if _, err := h.test(); err != nil {
		s.errs = append(s.errs, err)
		return s
	}
	h.Cmd = slices.Clone(h.Cmd)
	s.health = &h
	return s
}

// Platform pins the image platform, such as "linux/amd64". Compose honors
// it on pull and build; the Engine honors it on create.
func (s *ContainerSpec) Platform(platform string) *ContainerSpec {
	s.platform = platform
	return s
}

// AutoRemove removes the container when it exits. Engine only: a
// [Project] reports an error for a service that sets it.
func (s *ContainerSpec) AutoRemove() *ContainerSpec {
	s.autoRemove = true
	return s
}

// DependsOn starts after the named services have started. Compose only.
func (s *ContainerSpec) DependsOn(services ...string) *ContainerSpec {
	for _, svc := range services {
		s.dependsOn = append(s.dependsOn, dependency{service: svc, condition: "service_started"})
	}
	return s
}

// DependsOnHealthy starts after the named services report healthy. Compose
// only.
func (s *ContainerSpec) DependsOnHealthy(services ...string) *ContainerSpec {
	for _, svc := range services {
		s.dependsOn = append(s.dependsOn, dependency{service: svc, condition: "service_healthy"})
	}
	return s
}

// DependsOnCompleted starts after the named services exit with status 0.
// Compose only.
func (s *ContainerSpec) DependsOnCompleted(services ...string) *ContainerSpec {
	for _, svc := range services {
		s.dependsOn = append(s.dependsOn, dependency{service: svc, condition: "service_completed_successfully"})
	}
	return s
}

// Replicas runs n copies of the service. Compose only.
func (s *ContainerSpec) Replicas(n int) *ContainerSpec {
	if n < 0 {
		s.errs.add("Replicas: negative count")
		return s
	}
	s.replicas = &n
	return s
}

// Profiles puts the service in Compose profiles, so it only starts when one
// of them is active. Compose only.
func (s *ContainerSpec) Profiles(profiles ...string) *ContainerSpec {
	s.profiles = append(s.profiles, profiles...)
	return s
}

// Build has Compose build the service image with b before starting it.
// When [ContainerSpec.Image] is also set, the built image is tagged with
// that reference. Compose only: on the Engine, call [Images.Build]
// first and run the tag.
func (s *ContainerSpec) Build(b *ImageBuild) *ContainerSpec {
	if b == nil {
		s.errs.add("Build: nil ImageBuild")
		return s
	}
	s.build = b
	return s
}

// Validate reports every configuration error collected so far, plus a
// missing image. Errors wrap [ErrInvalidSpec].
func (s *ContainerSpec) Validate() error {
	errs := slices.Clone(s.errs)
	if s.image == "" && s.build == nil && s.x.extendsService == "" {
		errs.add("Image, Build or Extends is required")
	}
	if s.build != nil {
		if err := s.build.Validate(); err != nil {
			errs = append(errs, err)
		}
	}
	return errs.join(s.owner())
}

func (s *ContainerSpec) owner() string {
	if s.name == "" {
		return "container"
	}
	return fmt.Sprintf("container %q", s.name)
}

// envList returns KEY=VALUE pairs in insertion order.
func (s *ContainerSpec) envList() []string {
	if len(s.envOrder) == 0 {
		return nil
	}
	out := make([]string, 0, len(s.envOrder))
	for _, k := range s.envOrder {
		out = append(out, k+"="+s.env[k])
	}
	return out
}

func validProto(p Protocol) bool {
	return p == TCP || p == UDP || p == SCTP
}

// Byte sizes for [ContainerSpec.MemoryLimit] and [ImageBuild.ShmSize].
const (
	KiB int64 = 1 << 10
	MiB int64 = 1 << 20
	GiB int64 = 1 << 30
)
