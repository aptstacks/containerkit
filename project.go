package containerkit

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/compose-spec/compose-go/v2/types"
)

// Project is a Compose project built in Go: services from
// [ContainerSpec] values plus optional network and volume settings. Export
// it as YAML with [Project.YAML], or bind it to a daemon with [Stacks.Bind].
type Project struct {
	name       string
	workingDir string
	services   []*ContainerSpec
	networks   map[string]types.NetworkConfig
	volumes    map[string]types.VolumeConfig
	errs       errList
}

// NewProject starts a project. name is the Compose project name and the
// prefix of every resource Compose creates.
func NewProject(name string) *Project {
	p := &Project{name: name}
	if name == "" {
		p.errs.add("NewProject: name is empty")
	}
	return p
}

// Name returns the project name.
func (p *Project) Name() string { return p.name }

// WorkingDir sets the directory relative bind mounts and build contexts are
// resolved against. The default is the current directory.
func (p *Project) WorkingDir(dir string) *Project {
	p.workingDir = dir
	return p
}

// Service adds spec as a service. The spec's name is the service name.
// Later changes to spec are seen by the project until it is converted.
func (p *Project) Service(spec *ContainerSpec) *Project {
	if spec == nil {
		p.errs.add("Service: nil spec")
		return p
	}
	if slices.ContainsFunc(p.services, func(s *ContainerSpec) bool { return s.name == spec.name }) {
		p.errs.add("Service: %q added twice", spec.name)
		return p
	}
	p.services = append(p.services, spec)
	return p
}

// NamedVolume declares a volume with a driver and driver options. Volumes a
// service mounts with [ContainerSpec.Volume] are declared automatically
// with the local driver, so this is only needed for other settings. driver
// may be empty for the default.
func (p *Project) NamedVolume(name, driver string, driverOpts map[string]string) *Project {
	if p.volumes == nil {
		p.volumes = map[string]types.VolumeConfig{}
	}
	p.volumes[name] = types.VolumeConfig{Driver: driver, DriverOpts: driverOpts}
	return p
}

// ExternalVolume declares a volume that already exists and that Compose
// must not create or remove.
func (p *Project) ExternalVolume(name string) *Project {
	if p.volumes == nil {
		p.volumes = map[string]types.VolumeConfig{}
	}
	p.volumes[name] = types.VolumeConfig{Name: name, External: true}
	return p
}

// NamedNetwork declares a network with a driver. Networks a service joins
// with [ContainerSpec.Network] are declared automatically as bridge
// networks, so this is only needed for other settings. internal cuts the
// network off from outside traffic.
func (p *Project) NamedNetwork(name, driver string, internal bool) *Project {
	if p.networks == nil {
		p.networks = map[string]types.NetworkConfig{}
	}
	p.networks[name] = types.NetworkConfig{Driver: driver, Internal: internal}
	return p
}

// ExternalNetwork declares a network that already exists and that Compose
// must not create or remove.
func (p *Project) ExternalNetwork(name string) *Project {
	if p.networks == nil {
		p.networks = map[string]types.NetworkConfig{}
	}
	p.networks[name] = types.NetworkConfig{Name: name, External: true}
	return p
}

// Validate reports project errors and every service's errors, including
// dependencies on services that are not in the project.
func (p *Project) Validate() error {
	_, err := p.ComposeProject()
	return err
}

// ComposeProject converts the project into compose-go's model, the form the
// Compose SDK consumes. It validates first.
func (p *Project) ComposeProject() (*types.Project, error) {
	errs := slices.Clone(p.errs)
	dir := p.workingDir
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		dir = wd
	}
	dir, _ = filepath.Abs(dir)
	proj := &types.Project{
		Name:       p.name,
		WorkingDir: dir,
		Services:   types.Services{},
		Networks:   types.Networks{},
		Volumes:    types.Volumes{},
	}
	for name, n := range p.networks {
		proj.Networks[name] = n
	}
	for name, v := range p.volumes {
		proj.Volumes[name] = v
	}
	if len(p.services) == 0 {
		errs.add("no services")
	}
	for _, spec := range p.services {
		svc, err := spec.ServiceConfig(dir)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, n := range spec.networks {
			if _, ok := proj.Networks[n.name]; !ok {
				proj.Networks[n.name] = types.NetworkConfig{}
			}
		}
		for _, m := range spec.mounts {
			if _, ok := proj.Volumes[m.source]; m.kind == mountVolume && !ok {
				proj.Volumes[m.source] = types.VolumeConfig{}
			}
		}
		proj.Services[svc.Name] = svc
	}
	for _, spec := range p.services {
		for _, d := range spec.dependsOn {
			if _, ok := proj.Services[d.service]; !ok {
				errs.add("service %q depends on unknown service %q", spec.name, d.service)
			}
		}
	}
	// A service with no explicit network joins the project default network.
	for name, svc := range proj.Services {
		if len(svc.Networks) == 0 {
			svc.Networks = map[string]*types.ServiceNetworkConfig{"default": nil}
			proj.Services[name] = svc
			if _, ok := proj.Networks["default"]; !ok {
				proj.Networks["default"] = types.NetworkConfig{}
			}
		}
	}
	if err := errs.join(fmt.Sprintf("project %q", p.name)); err != nil {
		return nil, err
	}
	resolveResourceNames(proj)
	return proj, nil
}

// YAML renders the project as a compose file.
func (p *Project) YAML() ([]byte, error) {
	proj, err := p.ComposeProject()
	if err != nil {
		return nil, err
	}
	return proj.MarshalYAML()
}

// WriteYAML renders the project as a compose file at path.
func (p *Project) WriteYAML(path string) error {
	b, err := p.YAML()
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// ProjectFromCompose reads a compose-go project back into a [Project], each
// service as a [ContainerSpec]. Settings without a spec method are dropped,
// so prefer [Stacks.Load] and [Stack] to run a compose file unchanged.
func ProjectFromCompose(proj *types.Project) *Project {
	p := NewProject(proj.Name).WorkingDir(proj.WorkingDir)
	for _, name := range sortedKeys(proj.Services) {
		p.Service(ContainerSpecFromService(proj.Services[name]))
	}
	for name, n := range proj.Networks {
		if name == "default" && n.Driver == "" && !bool(n.External) {
			continue
		}
		if p.networks == nil {
			p.networks = map[string]types.NetworkConfig{}
		}
		p.networks[name] = n
	}
	for name, v := range proj.Volumes {
		if p.volumes == nil {
			p.volumes = map[string]types.VolumeConfig{}
		}
		p.volumes[name] = v
	}
	return p
}

// resolveResourceNames gives networks and volumes the project-scoped names
// the compose loader would, so a Go-built project and the same YAML loaded
// from disk create identical resources.
func resolveResourceNames(proj *types.Project) {
	for name, n := range proj.Networks {
		if n.Name == "" {
			n.Name = proj.Name + "_" + name
		}
		proj.Networks[name] = n
	}
	for name, v := range proj.Volumes {
		if v.Name == "" {
			v.Name = proj.Name + "_" + name
		}
		proj.Volumes[name] = v
	}
}
