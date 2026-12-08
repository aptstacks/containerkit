package containerkit

import (
	"maps"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/containerd/platforms"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// EngineConfig is the Engine SDK form of a [ContainerSpec]: the exact
// options [Containers.Create] passes to the Engine's container create call.
type EngineConfig = ContainerCreateOptions

// EngineConfig converts the spec into Engine SDK create options. It
// validates first and fails on Compose-only settings.
func (s *ContainerSpec) EngineConfig() (EngineConfig, error) {
	if err := s.Validate(); err != nil {
		return EngineConfig{}, err
	}
	var errs errList
	if len(s.dependsOn) > 0 {
		errs.add("DependsOn is Compose only; add the spec to a Project")
	}
	for _, name := range s.x.composeOnly() {
		errs.add("%s is Compose only; add the spec to a Project", name)
	}
	if s.replicas != nil {
		errs.add("Replicas is Compose only; add the spec to a Project")
	}
	if len(s.profiles) > 0 {
		errs.add("Profiles is Compose only; add the spec to a Project")
	}
	if s.build != nil {
		errs.add("Build is Compose only; call Images().Build and run the tag")
	}
	if err := errs.join(s.owner()); err != nil {
		return EngineConfig{}, err
	}
	return s.engineParts()
}

// engineParts converts every setting the Engine understands, ignoring
// Compose-only ones. The caller validates.
func (s *ContainerSpec) engineParts() (EngineConfig, error) {
	var errs errList
	cfg := &container.Config{
		Image:      s.image,
		Cmd:        slices.Clone(s.command),
		Entrypoint: slices.Clone(s.entrypoint),
		Env:        s.envList(),
		WorkingDir: s.workDir,
		User:       s.user,
		Hostname:   s.hostname,
		Labels:     maps.Clone(s.labels),
		Tty:        s.tty,
		OpenStdin:  s.stdinOpen,
		StopSignal: s.stopSignal,
	}
	host := &container.HostConfig{
		AutoRemove:     s.autoRemove,
		Privileged:     s.privileged,
		ReadonlyRootfs: s.readOnly,
		CapAdd:         slices.Clone(s.capAdd),
		CapDrop:        slices.Clone(s.capDrop),
		ExtraHosts:     slices.Clone(s.extraHosts),
	}
	if s.init {
		t := true
		host.Init = &t
	}
	if s.restart != "" {
		host.RestartPolicy = container.RestartPolicy{Name: container.RestartPolicyMode(s.restart)}
	}
	if s.memory > 0 {
		host.Memory = s.memory
	}
	if s.cpus > 0 {
		host.NanoCPUs = int64(s.cpus * 1e9)
	}
	if s.stopTimeout != nil {
		secs := int(s.stopTimeout.Seconds())
		cfg.StopTimeout = &secs
	}
	if s.health != nil {
		test, _ := s.health.test()
		cfg.Healthcheck = &container.HealthConfig{
			Test:          test,
			Interval:      s.health.Interval,
			Timeout:       s.health.Timeout,
			StartPeriod:   s.health.StartPeriod,
			StartInterval: s.health.StartInterval,
			Retries:       s.health.Retries,
		}
	}

	for _, p := range append(append([]portSpec(nil), s.ports...), s.expose...) {
		port, ok := network.PortFrom(p.container, network.IPProtocol(p.proto))
		if !ok {
			errs.add("port %d/%s is invalid", p.container, p.proto)
			continue
		}
		if cfg.ExposedPorts == nil {
			cfg.ExposedPorts = network.PortSet{}
		}
		cfg.ExposedPorts[port] = struct{}{}
	}
	for _, p := range s.ports {
		port, ok := network.PortFrom(p.container, network.IPProtocol(p.proto))
		if !ok {
			continue
		}
		b := network.PortBinding{}
		if p.host != 0 {
			b.HostPort = strconv.Itoa(int(p.host))
		}
		if p.hostIP != "" {
			addr, err := netip.ParseAddr(p.hostIP)
			if err != nil {
				errs.add("port host IP %q: %v", p.hostIP, err)
				continue
			}
			b.HostIP = addr
		}
		if host.PortBindings == nil {
			host.PortBindings = network.PortMap{}
		}
		host.PortBindings[port] = append(host.PortBindings[port], b)
	}

	for _, m := range s.mounts {
		src := m.source
		if m.kind == mountBind {
			abs, err := filepath.Abs(m.source)
			if err != nil {
				errs.add("bind %q: %v", m.source, err)
				continue
			}
			src = abs
		}
		if m.relabel != "" {
			// The daemon relabels only binds given in the short form.
			host.Binds = append(host.Binds, m.bindString(src))
			continue
		}
		host.Mounts = append(host.Mounts, m.engineMount(src))
	}

	var netCfg *network.NetworkingConfig
	if len(s.networks) > 0 {
		host.NetworkMode = container.NetworkMode(s.networks[0].name)
		netCfg = &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{}}
		for _, n := range s.networks {
			netCfg.EndpointsConfig[n.name] = &network.EndpointSettings{Aliases: slices.Clone(n.aliases)}
		}
	}

	if s.x.networkMode != "" && len(s.networks) > 0 {
		errs.add("NetworkMode and Network cannot be combined")
	}
	s.x.applyEngine(cfg, host, &netCfg, &errs)

	var plat *ocispec.Platform
	if s.platform != "" {
		p, err := platforms.Parse(s.platform)
		if err != nil {
			errs.add("Platform %q: %v", s.platform, err)
		} else {
			plat = &p
		}
	}
	if err := errs.join(s.owner()); err != nil {
		return EngineConfig{}, err
	}
	return EngineConfig{
		Config:           cfg,
		HostConfig:       host,
		NetworkingConfig: netCfg,
		Platform:         plat,
		Name:             s.name,
	}, nil
}

// ContainerSpecFromEngine reads Engine container settings back into a spec,
// so an existing container can be re-run or added to a [Project]. Settings
// that have no spec method are dropped. name may be empty.
func ContainerSpecFromEngine(name string, cfg *container.Config, host *container.HostConfig, net *network.NetworkingConfig) *ContainerSpec {
	s := NewContainer(strings.TrimPrefix(name, "/"))
	if cfg != nil {
		if cfg.Image != "" {
			s.Image(cfg.Image)
		}
		s.command = slices.Clone(cfg.Cmd)
		s.entrypoint = slices.Clone(cfg.Entrypoint)
		for _, kv := range cfg.Env {
			k, v, _ := strings.Cut(kv, "=")
			s.Env(k, v)
		}
		s.workDir, s.user, s.hostname = cfg.WorkingDir, cfg.User, cfg.Hostname
		s.tty, s.stdinOpen, s.stopSignal = cfg.Tty, cfg.OpenStdin, cfg.StopSignal
		for k, v := range cfg.Labels {
			s.Label(k, v)
		}
		s.health = healthFromEngine(cfg.Healthcheck)
		if cfg.StopTimeout != nil {
			s.StopTimeout(secondsDuration(*cfg.StopTimeout))
		}
	}
	published := map[network.Port]bool{}
	if host != nil {
		s.autoRemove, s.privileged, s.readOnly = host.AutoRemove, host.Privileged, host.ReadonlyRootfs
		s.capAdd, s.capDrop, s.extraHosts = slices.Clone(host.CapAdd), slices.Clone(host.CapDrop), slices.Clone(host.ExtraHosts)
		if host.Init != nil {
			s.init = *host.Init
		}
		if host.RestartPolicy.Name != "" {
			s.restart = RestartPolicy(host.RestartPolicy.Name)
		}
		s.memory = host.Memory
		if host.NanoCPUs > 0 {
			s.cpus = float64(host.NanoCPUs) / 1e9
		}
		for port, binds := range host.PortBindings {
			published[port] = true
			for _, b := range binds {
				hp, ok := parseHostPort(b.HostPort)
				if !ok {
					continue // ranges have no spec equivalent
				}
				p := portSpec{host: hp, container: port.Num(), proto: Protocol(port.Proto())}
				if b.HostIP.IsValid() && !b.HostIP.IsUnspecified() {
					p.hostIP = b.HostIP.String()
				}
				s.ports = append(s.ports, p)
			}
		}
		for _, b := range host.Binds {
			if m, ok := mountFromBindString(b); ok {
				s.addMount(m)
			}
		}
		for _, mm := range host.Mounts {
			if m, ok := mountFromEngine(mm); ok {
				s.addMount(m)
			}
		}
	}
	if cfg != nil {
		for port := range cfg.ExposedPorts {
			if !published[port] {
				s.expose = append(s.expose, portSpec{container: port.Num(), proto: Protocol(port.Proto())})
			}
		}
	}
	if net != nil {
		names := slices.Sorted(maps.Keys(net.EndpointsConfig))
		if host != nil {
			// The network mode is the primary network; keep it first.
			if i := slices.Index(names, string(host.NetworkMode)); i > 0 {
				names = append(append([]string{names[i]}, names[:i]...), names[i+1:]...)
			}
		}
		for _, name := range names {
			var aliases []string
			if ep := net.EndpointsConfig[name]; ep != nil {
				aliases = ep.Aliases
			}
			s.Network(name, aliases...)
		}
	}
	s.x.readEngine(cfg, host, net)
	if s.x.networkMode != "" {
		s.networks = nil // host, none and container: modes have no named networks
	}
	return s
}

func secondsDuration(n int) time.Duration { return time.Duration(n) * time.Second }

func healthFromEngine(hc *container.HealthConfig) *HealthCheck {
	if hc == nil || len(hc.Test) < 2 {
		return nil
	}
	h := HealthCheck{
		Interval: hc.Interval, Timeout: hc.Timeout,
		StartPeriod: hc.StartPeriod, StartInterval: hc.StartInterval,
		Retries: hc.Retries,
	}
	switch hc.Test[0] {
	case "CMD":
		h.Cmd = slices.Clone(hc.Test[1:])
	case "CMD-SHELL":
		h.Shell = hc.Test[1]
	default:
		return nil
	}
	return &h
}
