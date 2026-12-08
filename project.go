package containerkit

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/loader"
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
	secrets    map[string]types.SecretConfig
	configs    map[string]types.ConfigObjConfig
	models     map[string]types.ModelConfig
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
	p.volumes[name] = types.VolumeConfig{Driver: driver, DriverOpts: maps.Clone(driverOpts)}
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

// SecretFile declares a secret read from a file, for
// [ContainerSpec.UseSecret].
func (p *Project) SecretFile(name, path string) *Project {
	p.secret(name, types.SecretConfig{File: path})
	return p
}

// SecretEnv declares a secret read from an environment variable of the
// process that runs Compose.
func (p *Project) SecretEnv(name, envVar string) *Project {
	p.secret(name, types.SecretConfig{Environment: envVar})
	return p
}

// ExternalSecret declares a secret that already exists on the platform.
func (p *Project) ExternalSecret(name string) *Project {
	p.secret(name, types.SecretConfig{Name: name, External: true})
	return p
}

func (p *Project) secret(name string, cfg types.SecretConfig) {
	if p.secrets == nil {
		p.secrets = map[string]types.SecretConfig{}
	}
	p.secrets[name] = cfg
}

// ConfigFromFile declares a config read from a file, for
// [ContainerSpec.UseConfig].
func (p *Project) ConfigFromFile(name, path string) *Project {
	p.config(name, types.ConfigObjConfig{File: path})
	return p
}

// ConfigContent declares a config with inline content.
func (p *Project) ConfigContent(name, content string) *Project {
	p.config(name, types.ConfigObjConfig{Content: content})
	return p
}

// ConfigEnv declares a config read from an environment variable.
func (p *Project) ConfigEnv(name, envVar string) *Project {
	p.config(name, types.ConfigObjConfig{Environment: envVar})
	return p
}

// ExternalConfig declares a config that already exists on the platform.
func (p *Project) ExternalConfig(name string) *Project {
	p.config(name, types.ConfigObjConfig{Name: name, External: true})
	return p
}

func (p *Project) config(name string, cfg types.ConfigObjConfig) {
	if p.configs == nil {
		p.configs = map[string]types.ConfigObjConfig{}
	}
	p.configs[name] = cfg
}

// Model declares an AI model, such as Model("llm", "ai/smollm2"), for
// [ContainerSpec.UseModel].
func (p *Project) Model(name, model string) *Project {
	if p.models == nil {
		p.models = map[string]types.ModelConfig{}
	}
	p.models[name] = types.ModelConfig{Name: name, Model: model}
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
	for name, sec := range p.secrets {
		if sec.File != "" {
			sec.File = absFrom(dir, sec.File)
		}
		if proj.Secrets == nil {
			proj.Secrets = types.Secrets{}
		}
		proj.Secrets[name] = sec
	}
	for name, c := range p.configs {
		if c.File != "" {
			c.File = absFrom(dir, c.File)
		}
		if proj.Configs == nil {
			proj.Configs = types.Configs{}
		}
		proj.Configs[name] = c
	}
	for name, m := range p.models {
		if proj.Models == nil {
			proj.Models = types.Models{}
		}
		proj.Models[name] = m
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
		if spec.build != nil {
			// Build secrets declared on the ImageBuild become project secrets.
			for _, sec := range spec.build.secrets {
				if _, ok := proj.Secrets[sec.id]; ok || (sec.file == "" && sec.env == "") {
					continue
				}
				if proj.Secrets == nil {
					proj.Secrets = types.Secrets{}
				}
				cfg := types.SecretConfig{Environment: sec.env}
				if sec.file != "" {
					cfg.File = absFrom(dir, sec.file)
				}
				proj.Secrets[sec.id] = cfg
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
		for _, v := range spec.x.volumesFrom {
			src, _, _ := strings.Cut(v, ":")
			if _, ok := proj.Services[src]; !ok && !strings.HasPrefix(v, "container:") {
				errs.add("service %q takes volumes from unknown service %q; use \"container:NAME\" for a container outside the project", spec.name, src)
			}
		}
		for _, r := range spec.x.secrets {
			if _, ok := proj.Secrets[r.source]; !ok {
				errs.add("service %q uses undeclared secret %q; add Project.SecretFile or SecretEnv", spec.name, r.source)
			}
		}
		for _, r := range spec.x.configs {
			if _, ok := proj.Configs[r.source]; !ok {
				errs.add("service %q uses undeclared config %q; add Project.ConfigFromFile or ConfigContent", spec.name, r.source)
			}
		}
		for _, m := range spec.x.models {
			if _, ok := proj.Models[m]; !ok {
				errs.add("service %q uses undeclared model %q; add Project.Model", spec.name, m)
			}
		}
	}
	// A service with no explicit network joins the project default network.
	for name, svc := range proj.Services {
		if len(svc.Networks) == 0 && svc.NetworkMode == "" {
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
	return resolveExtends(proj)
}

// resolveExtends merges services that extend a service in another compose
// file. compose-go only does that while loading files, so a project with
// extends is rendered to YAML and loaded back the way the compose CLI
// would load it.
func resolveExtends(proj *types.Project) (*types.Project, error) {
	extends := false
	for _, svc := range proj.Services {
		extends = extends || svc.Extends != nil
	}
	if !extends {
		return proj, nil
	}
	yaml, err := proj.MarshalYAML()
	if err != nil {
		return nil, newError("resolve extends", fmt.Sprintf("project %q", proj.Name), err)
	}
	loaded, err := loader.LoadWithContext(context.Background(), types.ConfigDetails{
		WorkingDir:  proj.WorkingDir,
		ConfigFiles: []types.ConfigFile{{Filename: filepath.Join(proj.WorkingDir, "compose.yaml"), Content: yaml}},
		Environment: types.NewMapping(os.Environ()),
	}, func(o *loader.Options) {
		o.SetProjectName(proj.Name, true)
		o.Profiles = []string{"*"}
	})
	if err != nil {
		return nil, newError("resolve extends", fmt.Sprintf("project %q", proj.Name), err)
	}
	loaded.Profiles = nil
	return loaded, nil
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
	for name, sec := range proj.Secrets {
		p.secret(name, sec)
	}
	for name, c := range proj.Configs {
		p.config(name, c)
	}
	for name, m := range proj.Models {
		if p.models == nil {
			p.models = map[string]types.ModelConfig{}
		}
		p.models[name] = m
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
