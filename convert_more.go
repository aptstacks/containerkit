package containerkit

import (
	"maps"
	stdnet "net"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/moby/moby/api/types/blkiodev"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/swarm"
)

// applyEngineExtra writes the extra settings onto Engine create structs.
func (x *extraSpec) applyEngine(cfg *container.Config, host *container.HostConfig, net **network.NetworkingConfig, errs *errList) {
	cfg.Domainname = x.domainName
	cfg.NetworkDisabled = x.networkDisabled
	host.VolumesFrom = slices.Clone(x.volumesFrom)
	host.VolumeDriver = x.volumeDriver
	if x.networkMode != "" {
		host.NetworkMode = container.NetworkMode(x.networkMode)
	}
	for _, d := range x.dns {
		addr, err := netip.ParseAddr(d)
		if err != nil {
			errs.add("DNS %q: %v", d, err)
			continue
		}
		host.DNS = append(host.DNS, addr)
	}
	host.DNSOptions, host.DNSSearch, host.GroupAdd = slices.Clone(x.dnsOptions), slices.Clone(x.dnsSearch), slices.Clone(x.groupAdd)
	if x.logDriver != "" {
		host.LogConfig = container.LogConfig{Type: x.logDriver, Config: maps.Clone(x.logOptions)}
	}
	host.ShmSize = x.shmSize
	r := &host.Resources
	r.MemoryReservation, r.MemorySwap, r.MemorySwappiness = x.memReservation, x.memSwap, clonePtr(x.memSwappiness)
	r.CPUShares, r.CPUPeriod, r.CPUQuota = x.cpuShares, x.cpuPeriod, x.cpuQuota
	r.CpusetCpus, r.CpusetMems = x.cpusetCPUs, x.cpusetMems
	r.CPUCount, r.CPUPercent = x.cpuCount, x.cpuPercent
	r.CPURealtimePeriod, r.CPURealtimeRuntime = x.cpuRTPeriod, x.cpuRTRuntime
	r.PidsLimit = clonePtr(x.pidsLimit)
	if x.oomKillDisable {
		t := true
		r.OomKillDisable = &t
	}
	host.OomScoreAdj = x.oomScoreAdj
	r.BlkioWeight = x.blkioWeight
	for _, w := range x.blkioWeightDev {
		r.BlkioWeightDevice = append(r.BlkioWeightDevice, &blkiodev.WeightDevice{Path: w.path, Weight: w.weight})
	}
	r.BlkioDeviceReadBps = engineThrottle(x.blkioReadBps)
	r.BlkioDeviceWriteBps = engineThrottle(x.blkioWriteBps)
	r.BlkioDeviceReadIOps = engineThrottle(x.blkioReadIOps)
	r.BlkioDeviceWriteIOps = engineThrottle(x.blkioWriteIOps)
	for _, u := range x.ulimits {
		r.Ulimits = append(r.Ulimits, &container.Ulimit{Name: u.name, Soft: u.soft, Hard: u.hard})
	}
	host.Sysctls, host.SecurityOpt, host.StorageOpt = maps.Clone(x.sysctls), slices.Clone(x.securityOpt), maps.Clone(x.storageOpt)
	for _, d := range x.devices {
		r.Devices = append(r.Devices, container.DeviceMapping{PathOnHost: d.host, PathInContainer: d.container, CgroupPermissions: d.perms})
	}
	r.DeviceCgroupRules = slices.Clone(x.deviceCgroup)
	for _, g := range x.gpus {
		req := container.DeviceRequest{Driver: g.driver, Count: g.count, DeviceIDs: slices.Clone(g.ids)}
		if len(g.caps) > 0 {
			req.Capabilities = [][]string{slices.Clone(g.caps)}
		}
		r.DeviceRequests = append(r.DeviceRequests, req)
	}
	host.IpcMode = container.IpcMode(x.ipcMode)
	host.PidMode = container.PidMode(x.pidMode)
	host.UTSMode = container.UTSMode(x.utsMode)
	host.UsernsMode = container.UsernsMode(x.usernsMode)
	host.CgroupnsMode = container.CgroupnsMode(x.cgroupnsMode)
	r.CgroupParent = x.cgroupParent
	host.Isolation = container.Isolation(x.isolation)
	host.Runtime = x.runtime
	host.Annotations = maps.Clone(x.annotations)
	host.Links = slices.Clone(x.links)
	host.Umask = clonePtr(x.umask)
	host.Tmpfs = maps.Clone(x.tmpfsOpts)
	if x.consoleSize != nil {
		host.ConsoleSize = *x.consoleSize
	}
	if x.macAddress != "" {
		if *net == nil || len((*net).EndpointsConfig) == 0 {
			// The default bridge network carries the MAC when no network is named.
			*net = &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{"bridge": {}}}
		}
		for _, ep := range (*net).EndpointsConfig {
			mac, err := parseMAC(x.macAddress)
			if err != nil {
				errs.add("MacAddress %q: %v", x.macAddress, err)
			}
			ep.MacAddress = mac
			break
		}
	}
}

func (x *extraSpec) readEngine(cfg *container.Config, host *container.HostConfig, net *network.NetworkingConfig) {
	if cfg != nil {
		x.domainName, x.networkDisabled = cfg.Domainname, cfg.NetworkDisabled
	}
	if host == nil {
		return
	}
	x.volumesFrom, x.volumeDriver = slices.Clone(host.VolumesFrom), host.VolumeDriver
	switch m := string(host.NetworkMode); {
	case m == "host" || m == "none" || strings.HasPrefix(m, "container:"):
		x.networkMode = m
	}
	for _, a := range host.DNS {
		x.dns = append(x.dns, a.String())
	}
	x.dnsOptions, x.dnsSearch, x.groupAdd = slices.Clone(host.DNSOptions), slices.Clone(host.DNSSearch), slices.Clone(host.GroupAdd)
	if host.LogConfig.Type != "" {
		x.logDriver, x.logOptions = host.LogConfig.Type, maps.Clone(host.LogConfig.Config)
	}
	x.shmSize = host.ShmSize
	r := host.Resources
	x.memReservation, x.memSwap, x.memSwappiness = r.MemoryReservation, r.MemorySwap, clonePtr(r.MemorySwappiness)
	x.cpuShares, x.cpuPeriod, x.cpuQuota = r.CPUShares, r.CPUPeriod, r.CPUQuota
	x.cpusetCPUs, x.cpusetMems = r.CpusetCpus, r.CpusetMems
	x.cpuCount, x.cpuPercent = r.CPUCount, r.CPUPercent
	x.cpuRTPeriod, x.cpuRTRuntime = r.CPURealtimePeriod, r.CPURealtimeRuntime
	if r.PidsLimit != nil && *r.PidsLimit != 0 {
		x.pidsLimit = clonePtr(r.PidsLimit)
	}
	x.oomKillDisable = r.OomKillDisable != nil && *r.OomKillDisable
	x.oomScoreAdj = host.OomScoreAdj
	x.blkioWeight = r.BlkioWeight
	for _, w := range r.BlkioWeightDevice {
		x.blkioWeightDev = append(x.blkioWeightDev, weightDevice{w.Path, w.Weight})
	}
	x.blkioReadBps, x.blkioWriteBps = readThrottle(r.BlkioDeviceReadBps), readThrottle(r.BlkioDeviceWriteBps)
	x.blkioReadIOps, x.blkioWriteIOps = readThrottle(r.BlkioDeviceReadIOps), readThrottle(r.BlkioDeviceWriteIOps)
	for _, u := range r.Ulimits {
		x.ulimits = append(x.ulimits, ulimit{u.Name, u.Soft, u.Hard})
	}
	x.sysctls, x.securityOpt, x.storageOpt = maps.Clone(host.Sysctls), slices.Clone(host.SecurityOpt), maps.Clone(host.StorageOpt)
	for _, d := range r.Devices {
		x.devices = append(x.devices, deviceMapping{d.PathOnHost, d.PathInContainer, d.CgroupPermissions})
	}
	x.deviceCgroup = slices.Clone(r.DeviceCgroupRules)
	for _, d := range r.DeviceRequests {
		g := gpuRequest{driver: d.Driver, count: d.Count, ids: slices.Clone(d.DeviceIDs)}
		if len(d.Capabilities) > 0 {
			g.caps = slices.Clone(d.Capabilities[0])
		}
		x.gpus = append(x.gpus, g)
	}
	x.ipcMode = nonDefault(string(host.IpcMode), "private", "shareable")
	x.pidMode, x.utsMode, x.usernsMode = string(host.PidMode), string(host.UTSMode), string(host.UsernsMode)
	x.cgroupnsMode = nonDefault(string(host.CgroupnsMode), "private")
	x.cgroupParent = r.CgroupParent
	x.isolation = nonDefault(string(host.Isolation), "default")
	x.runtime = nonDefault(host.Runtime, "runc")
	x.annotations, x.links, x.umask, x.tmpfsOpts = maps.Clone(host.Annotations), slices.Clone(host.Links), clonePtr(host.Umask), maps.Clone(host.Tmpfs)
	if host.ConsoleSize != [2]uint{} {
		cs := host.ConsoleSize
		x.consoleSize = &cs
	}
	if net != nil {
		for _, ep := range net.EndpointsConfig {
			if ep != nil && len(ep.MacAddress) > 0 {
				x.macAddress = stdnet.HardwareAddr(ep.MacAddress).String()
				break
			}
		}
	}
}

// applyCompose writes the extra settings onto a compose-go service.
func (x *extraSpec) applyCompose(svc *types.ServiceConfig, workingDir string) {
	c := &svc.ContainerSpec
	svc.ContainerName = x.containerName
	c.DomainName, c.MacAddress = x.domainName, x.macAddress
	c.VolumesFrom, c.VolumeDriver = slices.Clone(x.volumesFrom), x.volumeDriver
	if x.networkMode != "" {
		c.NetworkMode = x.networkMode
	}
	c.DNS, c.DNSOpts, c.DNSSearch, c.GroupAdd = slices.Clone(x.dns), slices.Clone(x.dnsOptions), slices.Clone(x.dnsSearch), slices.Clone(x.groupAdd)
	if x.logDriver != "" {
		c.Logging = &types.LoggingConfig{Driver: x.logDriver, Options: maps.Clone(x.logOptions)}
	}
	c.ShmSize = types.UnitBytes(x.shmSize)
	c.MemReservation, c.MemSwapLimit = types.UnitBytes(x.memReservation), types.UnitBytes(x.memSwap)
	if x.memSwappiness != nil {
		c.MemSwappiness = types.UnitBytes(*x.memSwappiness)
	}
	c.CPUShares, c.CPUPeriod, c.CPUQuota = x.cpuShares, x.cpuPeriod, x.cpuQuota
	c.CPUSet = x.cpusetCPUs
	c.CPUCount, c.CPUPercent = x.cpuCount, float32(x.cpuPercent)
	c.CPURTPeriod, c.CPURTRuntime = x.cpuRTPeriod, x.cpuRTRuntime
	if x.pidsLimit != nil {
		c.PidsLimit = *x.pidsLimit
	}
	c.OomScoreAdj, c.OomKillDisable = int64(x.oomScoreAdj), x.oomKillDisable
	if x.blkioWeight > 0 || len(x.blkioWeightDev)+len(x.blkioReadBps)+len(x.blkioWriteBps)+len(x.blkioReadIOps)+len(x.blkioWriteIOps) > 0 {
		b := &types.BlkioConfig{Weight: x.blkioWeight}
		for _, w := range x.blkioWeightDev {
			b.WeightDevice = append(b.WeightDevice, types.WeightDevice{Path: w.path, Weight: w.weight})
		}
		b.DeviceReadBps, b.DeviceWriteBps = composeThrottle(x.blkioReadBps), composeThrottle(x.blkioWriteBps)
		b.DeviceReadIOps, b.DeviceWriteIOps = composeThrottle(x.blkioReadIOps), composeThrottle(x.blkioWriteIOps)
		c.BlkioConfig = b
	}
	if len(x.ulimits) > 0 {
		c.Ulimits = map[string]*types.UlimitsConfig{}
		for _, u := range x.ulimits {
			c.Ulimits[u.name] = &types.UlimitsConfig{Soft: int(u.soft), Hard: int(u.hard)}
		}
	}
	if len(x.sysctls) > 0 {
		c.Sysctls = types.Mapping(maps.Clone(x.sysctls))
	}
	c.SecurityOpt, c.StorageOpt = slices.Clone(x.securityOpt), maps.Clone(x.storageOpt)
	for _, d := range x.devices {
		c.Devices = append(c.Devices, types.DeviceMapping{Source: d.host, Target: d.container, Permissions: d.perms})
	}
	c.DeviceCgroupRules = slices.Clone(x.deviceCgroup)
	for _, g := range x.gpus {
		c.Gpus = append(c.Gpus, types.DeviceRequest{Driver: g.driver, Count: types.DeviceCount(g.count), IDs: slices.Clone(g.ids), Capabilities: slices.Clone(g.caps)})
	}
	c.Ipc, c.Pid, c.Uts, c.UserNSMode = x.ipcMode, x.pidMode, x.utsMode, x.usernsMode
	c.Cgroup, c.CgroupParent = x.cgroupnsMode, x.cgroupParent
	c.Isolation, c.Runtime = x.isolation, x.runtime
	if len(x.annotations) > 0 {
		c.Annotations = types.Mapping(maps.Clone(x.annotations))
	}
	svc.Links = slices.Clone(x.links)
	c.Umask = clonePtr(x.umask)
	for _, target := range slices.Sorted(maps.Keys(x.tmpfsOpts)) {
		v := types.ServiceVolumeConfig{Type: types.VolumeTypeTmpfs, Target: target}
		if size, mode := tmpfsOptions(x.tmpfsOpts[target]); size > 0 || mode != nil {
			v.Tmpfs = &types.ServiceVolumeTmpfs{Size: types.UnitBytes(size)}
			if mode != nil {
				v.Tmpfs.Mode = *mode
			}
		}
		c.Volumes = append(c.Volumes, v)
	}
	for _, f := range x.envFiles {
		c.EnvFiles = append(c.EnvFiles, types.EnvFile{Path: absFrom(workingDir, f), Required: true})
	}
	c.LabelFiles = slices.Clone(x.labelFiles)
	for _, r := range x.secrets {
		c.Secrets = append(c.Secrets, types.ServiceSecretConfig(r.compose()))
	}
	for _, r := range x.configs {
		c.Configs = append(c.Configs, types.ServiceConfigObjConfig(r.compose()))
	}
	c.PullPolicy, c.PullRefreshAfter = x.pullPolicy, x.pullRefreshAfter
	svc.Attach = clonePtr(x.attach)
	if x.extendsService != "" {
		svc.Extends = &types.ExtendsConfig{File: x.extendsFile, Service: x.extendsService}
	}
	c.UseAPISocket = x.useAPISocket
	for _, h := range x.postStart {
		svc.PostStart = append(svc.PostStart, types.ServiceHook{Command: slices.Clone(h.command), User: h.user})
	}
	for _, h := range x.preStop {
		svc.PreStop = append(svc.PreStop, types.ServiceHook{Command: slices.Clone(h.command), User: h.user})
	}
	if len(x.watch) > 0 {
		svc.Develop = &types.DevelopConfig{}
		for _, w := range x.watch {
			svc.Develop.Watch = append(svc.Develop.Watch, types.Trigger{
				Path: absFrom(workingDir, w.path), Action: types.WatchAction(w.action), Target: w.target, Ignore: slices.Clone(w.ignore),
			})
		}
	}
	svc.ExternalLinks = slices.Clone(x.externalLinks)
	svc.Scale = clonePtr(x.scale)
	if x.deployMode != "" || x.reserveCPUs > 0 || x.reserveMemory > 0 || len(x.placement) > 0 {
		if svc.Deploy == nil {
			svc.Deploy = &types.DeployConfig{}
		}
		svc.Deploy.Mode = x.deployMode
		if x.reserveCPUs > 0 || x.reserveMemory > 0 {
			svc.Deploy.Resources.Reservations = &types.Resource{NanoCPUs: types.NanoCPUs(x.reserveCPUs), MemoryBytes: types.UnitBytes(x.reserveMemory)}
		}
		svc.Deploy.Placement.Constraints = slices.Clone(x.placement)
	}
	if len(x.models) > 0 {
		c.Models = map[string]*types.ServiceModelConfig{}
		for _, m := range x.models {
			c.Models[m] = nil
		}
	}
}

func (x *extraSpec) readCompose(svc types.ServiceConfig) {
	c := svc.ContainerSpec
	x.containerName = svc.ContainerName
	x.domainName, x.macAddress = c.DomainName, c.MacAddress
	x.volumesFrom, x.volumeDriver = slices.Clone(c.VolumesFrom), c.VolumeDriver
	x.networkMode = c.NetworkMode
	x.dns, x.dnsOptions, x.dnsSearch, x.groupAdd = slices.Clone(c.DNS), slices.Clone(c.DNSOpts), slices.Clone(c.DNSSearch), slices.Clone(c.GroupAdd)
	if c.Logging != nil {
		x.logDriver, x.logOptions = c.Logging.Driver, maps.Clone(c.Logging.Options)
	} else if c.LogDriver != "" {
		x.logDriver, x.logOptions = c.LogDriver, maps.Clone(c.LogOpt)
	}
	x.shmSize = int64(c.ShmSize)
	x.memReservation, x.memSwap = int64(c.MemReservation), int64(c.MemSwapLimit)
	if c.MemSwappiness != 0 {
		v := int64(c.MemSwappiness)
		x.memSwappiness = &v
	}
	x.cpuShares, x.cpuPeriod, x.cpuQuota = c.CPUShares, c.CPUPeriod, c.CPUQuota
	x.cpusetCPUs = c.CPUSet
	x.cpuCount, x.cpuPercent = c.CPUCount, int64(c.CPUPercent)
	x.cpuRTPeriod, x.cpuRTRuntime = c.CPURTPeriod, c.CPURTRuntime
	if c.PidsLimit != 0 {
		v := c.PidsLimit
		x.pidsLimit = &v
	}
	x.oomScoreAdj, x.oomKillDisable = int(c.OomScoreAdj), c.OomKillDisable
	if b := c.BlkioConfig; b != nil {
		x.blkioWeight = b.Weight
		for _, w := range b.WeightDevice {
			x.blkioWeightDev = append(x.blkioWeightDev, weightDevice{w.Path, w.Weight})
		}
		x.blkioReadBps, x.blkioWriteBps = readComposeThrottle(b.DeviceReadBps), readComposeThrottle(b.DeviceWriteBps)
		x.blkioReadIOps, x.blkioWriteIOps = readComposeThrottle(b.DeviceReadIOps), readComposeThrottle(b.DeviceWriteIOps)
	}
	for _, name := range sortedKeys(c.Ulimits) {
		u := c.Ulimits[name]
		soft, hard := u.Soft, u.Hard
		if u.Single != 0 {
			soft, hard = u.Single, u.Single
		}
		x.ulimits = append(x.ulimits, ulimit{name, int64(soft), int64(hard)})
	}
	if len(c.Sysctls) > 0 {
		x.sysctls = maps.Clone(map[string]string(c.Sysctls))
	}
	x.securityOpt, x.storageOpt = slices.Clone(c.SecurityOpt), maps.Clone(c.StorageOpt)
	for _, d := range c.Devices {
		x.devices = append(x.devices, deviceMapping{d.Source, d.Target, d.Permissions})
	}
	x.deviceCgroup = slices.Clone(c.DeviceCgroupRules)
	for _, g := range c.Gpus {
		x.gpus = append(x.gpus, gpuRequest{driver: g.Driver, count: int(g.Count), ids: slices.Clone(g.IDs), caps: slices.Clone(g.Capabilities)})
	}
	x.ipcMode, x.pidMode, x.utsMode, x.usernsMode = c.Ipc, c.Pid, c.Uts, c.UserNSMode
	x.cgroupnsMode, x.cgroupParent = c.Cgroup, c.CgroupParent
	x.isolation, x.runtime = c.Isolation, c.Runtime
	if len(c.Annotations) > 0 {
		x.annotations = maps.Clone(map[string]string(c.Annotations))
	}
	x.links, x.umask = slices.Clone(svc.Links), clonePtr(c.Umask)
	for _, f := range c.EnvFiles {
		x.envFiles = append(x.envFiles, f.Path)
	}
	x.labelFiles = slices.Clone(c.LabelFiles)
	for _, r := range c.Secrets {
		x.secrets = append(x.secrets, readFileRef(types.FileReferenceConfig(r)))
	}
	for _, r := range c.Configs {
		x.configs = append(x.configs, readFileRef(types.FileReferenceConfig(r)))
	}
	x.pullPolicy, x.pullRefreshAfter = c.PullPolicy, c.PullRefreshAfter
	x.attach = clonePtr(svc.Attach)
	if svc.Extends != nil {
		x.extendsFile, x.extendsService = svc.Extends.File, svc.Extends.Service
	}
	x.useAPISocket = c.UseAPISocket
	for _, h := range svc.PostStart {
		x.postStart = append(x.postStart, hook{command: slices.Clone(h.Command), user: h.User})
	}
	for _, h := range svc.PreStop {
		x.preStop = append(x.preStop, hook{command: slices.Clone(h.Command), user: h.User})
	}
	if svc.Develop != nil {
		for _, w := range svc.Develop.Watch {
			x.watch = append(x.watch, watchRule{path: w.Path, action: string(w.Action), target: w.Target, ignore: slices.Clone(w.Ignore)})
		}
	}
	x.externalLinks = slices.Clone(svc.ExternalLinks)
	x.scale = clonePtr(svc.Scale)
	if d := svc.Deploy; d != nil {
		if d.Mode == "global" {
			x.deployMode = "global"
		}
		if r := d.Resources.Reservations; r != nil {
			x.reserveCPUs, x.reserveMemory = float64(r.NanoCPUs), int64(r.MemoryBytes)
		}
		x.placement = slices.Clone(d.Placement.Constraints)
	}
	x.models = sortedKeys(c.Models)
}

// applySwarm writes the extra settings swarm supports onto a service spec.
func (x *extraSpec) applySwarm(spec *swarm.ServiceSpec) {
	cs := spec.TaskTemplate.ContainerSpec
	cs.Groups = slices.Clone(x.groupAdd)
	cs.Sysctls = maps.Clone(x.sysctls)
	cs.Isolation = container.Isolation(x.isolation)
	cs.OomScoreAdj = int64(x.oomScoreAdj)
	for _, u := range x.ulimits {
		cs.Ulimits = append(cs.Ulimits, &container.Ulimit{Name: u.name, Soft: u.soft, Hard: u.hard})
	}
	if len(x.dns)+len(x.dnsSearch)+len(x.dnsOptions) > 0 {
		cs.DNSConfig = &swarm.DNSConfig{Search: slices.Clone(x.dnsSearch), Options: slices.Clone(x.dnsOptions)}
		for _, d := range x.dns {
			if a, err := netip.ParseAddr(d); err == nil {
				cs.DNSConfig.Nameservers = append(cs.DNSConfig.Nameservers, a)
			}
		}
	}
	if x.logDriver != "" {
		spec.TaskTemplate.LogDriver = &swarm.Driver{Name: x.logDriver, Options: maps.Clone(x.logOptions)}
	}
	if x.pidsLimit != nil || x.reserveCPUs > 0 || x.reserveMemory > 0 {
		if spec.TaskTemplate.Resources == nil {
			spec.TaskTemplate.Resources = &swarm.ResourceRequirements{}
		}
		if x.pidsLimit != nil {
			if spec.TaskTemplate.Resources.Limits == nil {
				spec.TaskTemplate.Resources.Limits = &swarm.Limit{}
			}
			spec.TaskTemplate.Resources.Limits.Pids = *x.pidsLimit
		}
		if x.reserveCPUs > 0 || x.reserveMemory > 0 {
			spec.TaskTemplate.Resources.Reservations = &swarm.Resources{NanoCPUs: int64(x.reserveCPUs * 1e9), MemoryBytes: x.reserveMemory}
		}
	}
	if len(x.placement) > 0 {
		if spec.TaskTemplate.Placement == nil {
			spec.TaskTemplate.Placement = &swarm.Placement{}
		}
		spec.TaskTemplate.Placement.Constraints = slices.Clone(x.placement)
	}
	if x.deployMode == "global" {
		spec.Mode = swarm.ServiceMode{Global: &swarm.GlobalService{}}
	}
}

func (x *extraSpec) readSwarm(spec swarm.ServiceSpec) {
	cs := spec.TaskTemplate.ContainerSpec
	x.groupAdd, x.sysctls, x.isolation = slices.Clone(cs.Groups), maps.Clone(cs.Sysctls), string(cs.Isolation)
	x.oomScoreAdj = int(cs.OomScoreAdj)
	for _, u := range cs.Ulimits {
		x.ulimits = append(x.ulimits, ulimit{u.Name, u.Soft, u.Hard})
	}
	if d := cs.DNSConfig; d != nil {
		for _, a := range d.Nameservers {
			x.dns = append(x.dns, a.String())
		}
		x.dnsSearch, x.dnsOptions = slices.Clone(d.Search), slices.Clone(d.Options)
	}
	if l := spec.TaskTemplate.LogDriver; l != nil {
		x.logDriver, x.logOptions = l.Name, maps.Clone(l.Options)
	}
	if r := spec.TaskTemplate.Resources; r != nil {
		if r.Limits != nil && r.Limits.Pids != 0 {
			p := r.Limits.Pids
			x.pidsLimit = &p
		}
		if r.Reservations != nil {
			x.reserveCPUs, x.reserveMemory = float64(r.Reservations.NanoCPUs)/1e9, r.Reservations.MemoryBytes
		}
	}
	if p := spec.TaskTemplate.Placement; p != nil {
		x.placement = slices.Clone(p.Constraints)
	}
	if spec.Mode.Global != nil {
		x.deployMode = "global"
	}
}

// swarmUnsupported names extra settings a swarm service cannot carry.
func (x *extraSpec) swarmUnsupported() []string {
	var out []string
	add := func(set bool, name string) {
		if set {
			out = append(out, name)
		}
	}
	add(len(x.devices) > 0, "Device")
	add(x.networkMode != "", "NetworkMode")
	add(x.ipcMode != "" || x.pidMode != "" || x.utsMode != "" || x.usernsMode != "", "namespace modes")
	add(len(x.volumesFrom) > 0, "VolumesFrom")
	add(len(x.links) > 0, "Link")
	add(len(x.gpus) > 0, "GPUs/DeviceRequest")
	return out
}

func (r fileRef) compose() types.FileReferenceConfig {
	out := types.FileReferenceConfig{Source: r.source, Target: r.target, UID: r.uid, GID: r.gid}
	if r.mode != nil {
		m := types.FileMode(*r.mode)
		out.Mode = &m
	}
	return out
}

func readFileRef(f types.FileReferenceConfig) fileRef {
	r := fileRef{source: f.Source, target: f.Target, uid: f.UID, gid: f.GID}
	if f.Mode != nil {
		m := uint32(*f.Mode)
		r.mode = &m
	}
	return r
}

func engineThrottle(in []throttleDevice) []*blkiodev.ThrottleDevice {
	var out []*blkiodev.ThrottleDevice
	for _, t := range in {
		out = append(out, &blkiodev.ThrottleDevice{Path: t.path, Rate: t.rate})
	}
	return out
}

func readThrottle(in []*blkiodev.ThrottleDevice) []throttleDevice {
	var out []throttleDevice
	for _, t := range in {
		out = append(out, throttleDevice{t.Path, t.Rate})
	}
	return out
}

func composeThrottle(in []throttleDevice) []types.ThrottleDevice {
	var out []types.ThrottleDevice
	for _, t := range in {
		out = append(out, types.ThrottleDevice{Path: t.path, Rate: types.UnitBytes(t.rate)})
	}
	return out
}

func readComposeThrottle(in []types.ThrottleDevice) []throttleDevice {
	var out []throttleDevice
	for _, t := range in {
		out = append(out, throttleDevice{t.Path, uint64(t.Rate)})
	}
	return out
}

// parseHostPort reads a published host port. Empty means "any port" and
// gives 0. A range such as "8080-8081" or a value above 65535 reports false
// so callers skip it, rather than wrapping it or turning it into port 0,
// which would publish on a random port.
func parseHostPort(v string) (uint16, bool) {
	if v == "" {
		return 0, true
	}
	n, err := strconv.ParseUint(v, 10, 16)
	return uint16(n), err == nil
}

// fitPort narrows a 32-bit port from the Compose or Swarm types, reporting
// false for values that a real port number can't hold.
func fitPort(n uint32) (uint16, bool) {
	if n > 0xFFFF {
		return 0, false
	}
	return uint16(n), true
}

// clonePtr copies the value behind p so the spec and a converted struct
// never share it.
func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func nonDefault(v string, defaults ...string) string {
	if slices.Contains(defaults, v) {
		return ""
	}
	return v
}

// tmpfsOptions pulls size and mode out of Engine tmpfs options such as
// "size=64m,mode=1777" for compose's structured form.
func tmpfsOptions(opts string) (size int64, mode *uint32) {
	for _, o := range strings.Split(opts, ",") {
		k, v, _ := strings.Cut(o, "=")
		switch k {
		case "size":
			size = parseBytes(v)
		case "mode":
			if m, err := strconv.ParseUint(v, 8, 32); err == nil {
				mm := uint32(m)
				mode = &mm
			}
		}
	}
	return size, mode
}

func parseBytes(v string) int64 {
	v = strings.ToLower(strings.TrimSpace(v))
	mult := int64(1)
	switch {
	case strings.HasSuffix(v, "k"):
		mult, v = KiB, strings.TrimSuffix(v, "k")
	case strings.HasSuffix(v, "m"):
		mult, v = MiB, strings.TrimSuffix(v, "m")
	case strings.HasSuffix(v, "g"):
		mult, v = GiB, strings.TrimSuffix(v, "g")
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0
	}
	return n * mult
}

func parseMAC(s string) (network.HardwareAddr, error) {
	hw, err := stdnet.ParseMAC(s)
	return network.HardwareAddr(hw), err
}
