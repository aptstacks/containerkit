package containerkit

import (
	"maps"
	"slices"
	"strings"

	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/swarm"
)

// SwarmServiceSpec converts the spec into a swarm service spec for
// [SwarmServices.Create]. Replicas and the restart policy carry over;
// published ports use the ingress routing mesh. It validates first and
// fails on settings swarm does not support.
func (s *ContainerSpec) SwarmServiceSpec() (swarm.ServiceSpec, error) {
	if err := s.Validate(); err != nil {
		return swarm.ServiceSpec{}, err
	}
	var errs errList
	if s.name == "" {
		errs.add("a swarm service needs a name; pass one to NewContainer")
	}
	if s.build != nil {
		errs.add("Build is not supported by swarm; build and push the image first")
	}
	if s.privileged {
		errs.add("Privileged is not supported by swarm services")
	}
	if s.autoRemove {
		errs.add("AutoRemove is not supported by swarm services")
	}
	if len(s.dependsOn) > 0 {
		errs.add("DependsOn is not supported by swarm services")
	}
	for _, m := range s.mounts {
		if m.relabel != "" {
			errs.add("Relabel on mount %q is not supported by swarm services", m.target)
		}
	}
	for _, name := range s.x.swarmUnsupported() {
		errs.add("%s is not supported by swarm services", name)
	}
	if err := errs.join(s.owner()); err != nil {
		return swarm.ServiceSpec{}, err
	}
	// Reuse the Engine conversion for mounts, health and env.
	eng, err := s.engineParts()
	if err != nil {
		return swarm.ServiceSpec{}, err
	}
	cs := &swarm.ContainerSpec{
		Image:           s.image,
		Labels:          maps.Clone(s.labels),
		Command:         slices.Clone(s.entrypoint),
		Args:            slices.Clone(s.command),
		Hostname:        s.hostname,
		Env:             s.envList(),
		Dir:             s.workDir,
		User:            s.user,
		StopSignal:      s.stopSignal,
		StopGracePeriod: clonePtr(s.stopTimeout),
		TTY:             s.tty,
		OpenStdin:       s.stdinOpen,
		ReadOnly:        s.readOnly,
		Mounts:          eng.HostConfig.Mounts,
		Healthcheck:     eng.Config.Healthcheck,
		Hosts:           swarmHosts(s.extraHosts),
		CapabilityAdd:   slices.Clone(s.capAdd),
		CapabilityDrop:  slices.Clone(s.capDrop),
	}
	if s.init {
		t := true
		cs.Init = &t
	}
	spec := swarm.ServiceSpec{
		Annotations:  swarm.Annotations{Name: s.name},
		TaskTemplate: swarm.TaskSpec{ContainerSpec: cs},
	}
	if s.memory > 0 || s.cpus > 0 {
		spec.TaskTemplate.Resources = &swarm.ResourceRequirements{
			Limits: &swarm.Limit{MemoryBytes: s.memory, NanoCPUs: int64(s.cpus * 1e9)},
		}
	}
	switch s.restart {
	case RestartNo:
		spec.TaskTemplate.RestartPolicy = &swarm.RestartPolicy{Condition: swarm.RestartPolicyConditionNone}
	case RestartOnFailure:
		spec.TaskTemplate.RestartPolicy = &swarm.RestartPolicy{Condition: swarm.RestartPolicyConditionOnFailure}
	case RestartAlways, RestartUnlessStopped:
		spec.TaskTemplate.RestartPolicy = &swarm.RestartPolicy{Condition: swarm.RestartPolicyConditionAny}
	}
	if s.platform != "" {
		os, arch, _ := strings.Cut(s.platform, "/")
		spec.TaskTemplate.Placement = &swarm.Placement{Platforms: []swarm.Platform{{OS: os, Architecture: arch}}}
	}
	for _, n := range s.networks {
		spec.TaskTemplate.Networks = append(spec.TaskTemplate.Networks, swarm.NetworkAttachmentConfig{Target: n.name, Aliases: slices.Clone(n.aliases)})
	}
	if s.replicas != nil {
		n := uint64(*s.replicas)
		spec.Mode = swarm.ServiceMode{Replicated: &swarm.ReplicatedService{Replicas: &n}}
	}
	if len(s.ports) > 0 {
		spec.EndpointSpec = &swarm.EndpointSpec{}
		for _, p := range s.ports {
			spec.EndpointSpec.Ports = append(spec.EndpointSpec.Ports, swarm.PortConfig{
				Protocol:      network.IPProtocol(p.proto),
				TargetPort:    uint32(p.container),
				PublishedPort: uint32(p.host),
				PublishMode:   swarm.PortConfigPublishModeIngress,
			})
		}
	}
	s.x.applySwarm(&spec)
	return spec, nil
}

// ContainerSpecFromSwarm reads a swarm service spec back into a spec, so a
// swarm service can run as a plain container or a Compose service.
func ContainerSpecFromSwarm(spec swarm.ServiceSpec) *ContainerSpec {
	s := NewContainer(spec.Name)
	cs := spec.TaskTemplate.ContainerSpec
	if cs == nil {
		return s
	}
	if cs.Image != "" {
		s.Image(cs.Image)
	}
	s.entrypoint, s.command = slices.Clone(cs.Command), slices.Clone(cs.Args)
	s.hostname, s.workDir, s.user, s.stopSignal = cs.Hostname, cs.Dir, cs.User, cs.StopSignal
	s.tty, s.stdinOpen, s.readOnly = cs.TTY, cs.OpenStdin, cs.ReadOnly
	s.capAdd, s.capDrop = slices.Clone(cs.CapabilityAdd), slices.Clone(cs.CapabilityDrop)
	s.stopTimeout = clonePtr(cs.StopGracePeriod)
	if cs.Init != nil {
		s.init = *cs.Init
	}
	for _, kv := range cs.Env {
		k, v, _ := strings.Cut(kv, "=")
		s.Env(k, v)
	}
	for k, v := range cs.Labels {
		s.Label(k, v)
	}
	for _, h := range cs.Hosts {
		// swarm stores "IP HOST [ALIAS...]"
		f := strings.Fields(h)
		for _, host := range f[min(1, len(f)):] {
			s.ExtraHost(host, f[0])
		}
	}
	s.health = healthFromEngine(cs.Healthcheck)
	for _, mm := range cs.Mounts {
		if m, ok := mountFromEngine(mm); ok {
			s.addMount(m)
		}
	}
	if r := spec.TaskTemplate.Resources; r != nil && r.Limits != nil {
		s.memory = r.Limits.MemoryBytes
		s.cpus = float64(r.Limits.NanoCPUs) / 1e9
	}
	if rp := spec.TaskTemplate.RestartPolicy; rp != nil {
		switch rp.Condition {
		case swarm.RestartPolicyConditionNone:
			s.restart = RestartNo
		case swarm.RestartPolicyConditionOnFailure:
			s.restart = RestartOnFailure
		case swarm.RestartPolicyConditionAny:
			s.restart = RestartAlways
		}
	}
	for _, n := range spec.TaskTemplate.Networks {
		s.Network(n.Target, n.Aliases...)
	}
	if spec.Mode.Replicated != nil && spec.Mode.Replicated.Replicas != nil {
		n := int(*spec.Mode.Replicated.Replicas)
		s.replicas = &n
	}
	if spec.EndpointSpec != nil {
		for _, p := range spec.EndpointSpec.Ports {
			hp, okHost := fitPort(p.PublishedPort)
			cp, okTarget := fitPort(p.TargetPort)
			if !okHost || !okTarget {
				continue
			}
			s.ports = append(s.ports, portSpec{host: hp, container: cp, proto: Protocol(p.Protocol)})
		}
	}
	s.x.readSwarm(spec)
	return s
}

func swarmHosts(extra []string) []string {
	var out []string
	for _, e := range extra {
		host, ip, _ := strings.Cut(e, ":")
		out = append(out, ip+" "+host)
	}
	return out
}
