package containerkit

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
)

// ServiceConfig converts the spec into a compose-go service. Relative bind
// sources are resolved against workingDir (the current directory when
// empty). It validates first and fails on Engine-only settings.
func (s *ContainerSpec) ServiceConfig(workingDir string) (types.ServiceConfig, error) {
	if err := s.Validate(); err != nil {
		return types.ServiceConfig{}, err
	}
	var errs errList
	if s.name == "" {
		errs.add("a service needs a name; pass one to NewContainer")
	}
	if s.autoRemove {
		errs.add("AutoRemove is Engine only; Compose manages container lifetime")
	}
	if s.build != nil && s.build.squash {
		errs.add("Squash is Engine only; Compose builds with BuildKit")
	}
	for _, name := range s.x.engineOnly() {
		errs.add("%s is Engine only", name)
	}
	if s.x.networkMode != "" && len(s.networks) > 0 {
		errs.add("NetworkMode and Network cannot be combined")
	}
	if s.x.memReservation > 0 && s.x.reserveMemory > 0 && s.x.memReservation != s.x.reserveMemory {
		errs.add("MemoryReservation and Reserve set different memory reservations")
	}
	if err := errs.join(s.owner()); err != nil {
		return types.ServiceConfig{}, err
	}

	svc := types.ServiceConfig{
		Name:     s.name,
		Profiles: slices.Clone(s.profiles),
		Restart:  string(s.restart),
	}
	c := &svc.ContainerSpec
	c.Image = s.image
	c.Command = slices.Clone(s.command)
	c.Entrypoint = slices.Clone(s.entrypoint)
	c.WorkingDir = s.workDir
	c.User = s.user
	c.Hostname = s.hostname
	c.Privileged = s.privileged
	c.ReadOnly = s.readOnly
	c.CapAdd = slices.Clone(s.capAdd)
	c.CapDrop = slices.Clone(s.capDrop)
	c.ExtraHosts = hostsList(s.extraHosts)
	c.StopSignal = s.stopSignal
	c.Platform = s.platform
	if s.init {
		t := true
		c.Init = &t
	}
	if len(s.labels) > 0 {
		c.Labels = types.Labels{}
		for k, v := range s.labels {
			c.Labels[k] = v
		}
	}
	if len(s.envOrder) > 0 {
		c.Environment = types.MappingWithEquals{}
		for _, k := range s.envOrder {
			v := s.env[k]
			c.Environment[k] = &v
		}
	}
	if s.memory > 0 {
		c.MemLimit = types.UnitBytes(s.memory)
	}
	if s.cpus > 0 {
		c.CPUS = float32(s.cpus)
	}
	if s.stopTimeout != nil {
		d := types.Duration(*s.stopTimeout)
		c.StopGracePeriod = &d
	}

	for _, m := range s.mounts {
		v, mountErrs := m.composeVolume(workingDir)
		for _, e := range mountErrs {
			errs.add("%s", e)
		}
		c.Volumes = append(c.Volumes, v)
	}
	if err := errs.join(s.owner()); err != nil {
		return types.ServiceConfig{}, err
	}
	if len(s.networks) > 0 {
		c.Networks = map[string]*types.ServiceNetworkConfig{}
		for _, n := range s.networks {
			var cfg *types.ServiceNetworkConfig
			if len(n.aliases) > 0 {
				cfg = &types.ServiceNetworkConfig{Aliases: slices.Clone(n.aliases)}
			}
			c.Networks[n.name] = cfg
		}
	}

	w := &svc.WorkloadSpec
	w.Tty = s.tty
	w.StdinOpen = s.stdinOpen
	for _, p := range s.ports {
		pc := types.ServicePortConfig{
			Mode:     "ingress",
			Target:   uint32(p.container),
			Protocol: string(p.proto),
			HostIP:   p.hostIP,
		}
		if p.host != 0 {
			pc.Published = strconv.Itoa(int(p.host))
		}
		w.Ports = append(w.Ports, pc)
	}
	for _, p := range s.expose {
		w.Expose = append(w.Expose, strconv.Itoa(int(p.container))+"/"+string(p.proto))
	}
	if s.health != nil {
		test, _ := s.health.test()
		hc := &types.HealthCheckConfig{Test: test}
		hc.Interval = durPtr(s.health.Interval)
		hc.Timeout = durPtr(s.health.Timeout)
		hc.StartPeriod = durPtr(s.health.StartPeriod)
		hc.StartInterval = durPtr(s.health.StartInterval)
		if s.health.Retries > 0 {
			r := uint64(s.health.Retries)
			hc.Retries = &r
		}
		w.HealthCheck = hc
	}
	if len(s.dependsOn) > 0 {
		w.DependsOn = types.DependsOnConfig{}
		for _, d := range s.dependsOn {
			w.DependsOn[d.service] = types.ServiceDependency{Condition: d.condition, Required: true}
		}
	}
	if s.build != nil {
		w.Build = s.build.buildConfig(workingDir)
	}
	if s.replicas != nil {
		n := *s.replicas
		svc.Deploy = &types.DeployConfig{Replicas: &n}
	}
	s.x.applyCompose(&svc, workingDir)
	return svc, nil
}

// ContainerSpecFromService reads a compose-go service back into a spec, so a
// service loaded from a compose file can run as a standalone Engine
// container or be edited and re-added to a [Project]. Settings that have no
// spec method are dropped.
func ContainerSpecFromService(svc types.ServiceConfig) *ContainerSpec {
	s := NewContainer(svc.Name)
	c := svc.ContainerSpec
	if c.Image != "" {
		s.Image(c.Image)
	}
	s.command = slices.Clone([]string(c.Command))
	s.entrypoint = slices.Clone([]string(c.Entrypoint))
	s.workDir, s.user, s.hostname = c.WorkingDir, c.User, c.Hostname
	s.privileged, s.readOnly = c.Privileged, c.ReadOnly
	s.capAdd, s.capDrop = slices.Clone(c.CapAdd), slices.Clone(c.CapDrop)
	s.stopSignal, s.platform = c.StopSignal, c.Platform
	if c.Init != nil {
		s.init = *c.Init
	}
	if len(c.ExtraHosts) > 0 {
		s.extraHosts = c.ExtraHosts.AsList(":")
		slices.Sort(s.extraHosts)
	}
	for k, v := range c.Labels {
		s.Label(k, v)
	}
	for _, k := range sortedKeys(c.Environment) {
		if v := c.Environment[k]; v != nil {
			s.Env(k, *v)
		}
	}
	if svc.Restart != "" {
		policy, _, _ := strings.Cut(svc.Restart, ":")
		s.restart = RestartPolicy(policy)
	}
	if c.MemLimit > 0 {
		s.memory = int64(c.MemLimit)
	}
	if c.CPUS > 0 {
		s.cpus = float64(c.CPUS)
	}
	if c.StopGracePeriod != nil {
		d := time.Duration(*c.StopGracePeriod)
		s.stopTimeout = &d
	}
	for _, v := range c.Volumes {
		if t := v.Tmpfs; v.Type == types.VolumeTypeTmpfs {
			if t != nil && (t.Size > 0 || t.Mode != 0) {
				s.TmpfsWithOptions(v.Target, formatTmpfsOptions(int64(t.Size), t.Mode))
			} else {
				s.Tmpfs(v.Target)
			}
			continue
		}
		if m, ok := mountFromCompose(v); ok {
			s.addMount(m)
		}
	}
	for _, name := range sortedKeys(c.Networks) {
		var aliases []string
		if n := c.Networks[name]; n != nil {
			aliases = n.Aliases
		}
		s.Network(name, aliases...)
	}

	w := svc.WorkloadSpec
	s.tty, s.stdinOpen = w.Tty, w.StdinOpen
	for _, p := range w.Ports {
		hp, okHost := parseHostPort(p.Published)
		cp, okTarget := fitPort(p.Target)
		if !okHost || !okTarget {
			continue // ranges have no spec equivalent
		}
		proto := Protocol(p.Protocol)
		if proto == "" {
			proto = TCP
		}
		s.ports = append(s.ports, portSpec{host: hp, container: cp, proto: proto, hostIP: p.HostIP})
	}
	for _, e := range w.Expose {
		num, proto, _ := strings.Cut(e, "/")
		n, err := strconv.ParseUint(num, 10, 16)
		if err != nil {
			continue // ranges and out-of-range numbers have no spec equivalent
		}
		if proto == "" {
			proto = string(TCP)
		}
		s.expose = append(s.expose, portSpec{container: uint16(n), proto: Protocol(proto)})
	}
	if hc := w.HealthCheck; hc != nil && !hc.Disable && len(hc.Test) > 1 {
		h := HealthCheck{}
		switch hc.Test[0] {
		case "CMD":
			h.Cmd = slices.Clone([]string(hc.Test[1:]))
		case "CMD-SHELL":
			h.Shell = hc.Test[1]
		}
		h.Interval, h.Timeout = durVal(hc.Interval), durVal(hc.Timeout)
		h.StartPeriod, h.StartInterval = durVal(hc.StartPeriod), durVal(hc.StartInterval)
		if hc.Retries != nil {
			h.Retries = int(*hc.Retries)
		}
		if h.Cmd != nil || h.Shell != "" {
			s.health = &h
		}
	}
	for _, name := range sortedKeys(w.DependsOn) {
		s.dependsOn = append(s.dependsOn, dependency{service: name, condition: w.DependsOn[name].Condition})
	}
	if w.Build != nil {
		s.build = imageBuildFromCompose(w.Build)
	}
	if svc.Deploy != nil && svc.Deploy.Replicas != nil {
		n := *svc.Deploy.Replicas
		s.replicas = &n
	}
	s.profiles = slices.Clone(svc.Profiles)
	s.x.readCompose(svc)
	return s
}

func absFrom(dir, path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	if dir == "" {
		if abs, err := filepath.Abs(path); err == nil {
			return abs
		}
		return path
	}
	return filepath.Join(dir, path)
}

func hostsList(entries []string) types.HostsList {
	if len(entries) == 0 {
		return nil
	}
	out := types.HostsList{}
	for _, e := range entries {
		host, ip, _ := strings.Cut(e, ":")
		out[host] = append(out[host], ip)
	}
	return out
}

func durPtr(d time.Duration) *types.Duration {
	if d == 0 {
		return nil
	}
	v := types.Duration(d)
	return &v
}

func durVal(d *types.Duration) time.Duration {
	if d == nil {
		return 0
	}
	return time.Duration(*d)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
