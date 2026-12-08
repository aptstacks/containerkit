package containerkit

import (
	"archive/tar"
	"bytes"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/moby/patternmatcher"
	"github.com/moby/patternmatcher/ignorefile"
)

// inlineDockerfileName is the context path an inline Dockerfile is written
// to for an Engine build.
const inlineDockerfileName = ".containerkit.Dockerfile"

// ImageBuild describes one image build: a context directory, a Dockerfile,
// and build settings. The same value builds on the Engine
// ([Images.Build]) and through Compose ([ContainerSpec.Build]).
type ImageBuild struct {
	contextDir     string
	dockerfilePath string
	dockerfile     *Dockerfile
	tags           []string
	args           map[string]string
	labels         map[string]string
	target         string
	noCache        bool
	pull           bool
	platforms      []string
	shmSize        int64
	secrets        []buildSecret
	ssh            []types.SSHKey
	cacheFrom      []string
	cacheTo        []string
	contexts       map[string]string
	network        string
	extraHosts     []string
	privileged     bool
	squash         bool
	isolation      string
	entitlements   []string
	provenance     string
	sbom           string
	errs           errList
}

type buildSecret struct {
	id, file, env string
}

// NewImageBuild starts a build with contextDir as the build context. An
// empty contextDir means no context: only an inline [Dockerfile] is sent.
func NewImageBuild(contextDir string) *ImageBuild {
	return &ImageBuild{contextDir: contextDir}
}

// Dockerfile builds with an inline Dockerfile instead of one on disk.
func (b *ImageBuild) Dockerfile(d *Dockerfile) *ImageBuild {
	if d == nil {
		b.errs.add("Dockerfile: nil")
		return b
	}
	b.dockerfile = d
	return b
}

// DockerfilePath builds with the Dockerfile at path, relative to the context
// directory. The default is "Dockerfile".
func (b *ImageBuild) DockerfilePath(path string) *ImageBuild {
	b.dockerfilePath = path
	return b
}

// Tag names the built image. Call it more than once for several tags.
func (b *ImageBuild) Tag(ref string) *ImageBuild {
	if strings.TrimSpace(ref) == "" {
		b.errs.add("Tag: empty reference")
		return b
	}
	b.tags = append(b.tags, ref)
	return b
}

// BuildArg sets a Dockerfile ARG value.
func (b *ImageBuild) BuildArg(key, value string) *ImageBuild {
	if key == "" {
		b.errs.add("BuildArg: key is empty")
		return b
	}
	if b.args == nil {
		b.args = map[string]string{}
	}
	b.args[key] = value
	return b
}

// ImageLabel sets a label on the built image.
func (b *ImageBuild) ImageLabel(key, value string) *ImageBuild {
	if key == "" {
		b.errs.add("ImageLabel: key is empty")
		return b
	}
	if b.labels == nil {
		b.labels = map[string]string{}
	}
	b.labels[key] = value
	return b
}

// Target builds only up to the named stage.
func (b *ImageBuild) Target(stage string) *ImageBuild {
	b.target = stage
	return b
}

// NoCache builds without the layer cache.
func (b *ImageBuild) NoCache() *ImageBuild {
	b.noCache = true
	return b
}

// PullBase always pulls a newer base image.
func (b *ImageBuild) PullBase() *ImageBuild {
	b.pull = true
	return b
}

// TargetPlatform builds for a platform, such as "linux/arm64".
func (b *ImageBuild) TargetPlatform(platform string) *ImageBuild {
	b.platforms = append(b.platforms, platform)
	return b
}

// ShmSize sets the /dev/shm size for RUN steps, in bytes.
func (b *ImageBuild) ShmSize(bytes int64) *ImageBuild {
	b.shmSize = bytes
	return b
}

// BuildSecret exposes the file at path to RUN --mount=type=secret,id=id.
// Compose only: the Engine's classic builder has no secrets.
func (b *ImageBuild) BuildSecret(id, path string) *ImageBuild {
	b.secrets = append(b.secrets, buildSecret{id: id, file: path})
	return b
}

// BuildSecretEnv exposes the environment variable env to
// RUN --mount=type=secret,id=id. Compose only.
func (b *ImageBuild) BuildSecretEnv(id, env string) *ImageBuild {
	b.secrets = append(b.secrets, buildSecret{id: id, env: env})
	return b
}

// SSH forwards an SSH agent socket or key to RUN --mount=type=ssh. Use
// "default" as id and an empty path for the local agent. Compose only.
func (b *ImageBuild) SSH(id, path string) *ImageBuild {
	b.ssh = append(b.ssh, types.SSHKey{ID: id, Path: path})
	return b
}

// CacheFrom imports build cache from refs, such as "type=registry,ref=x".
func (b *ImageBuild) CacheFrom(refs ...string) *ImageBuild {
	b.cacheFrom = append(b.cacheFrom, refs...)
	return b
}

// CacheTo exports build cache to refs. Compose only.
func (b *ImageBuild) CacheTo(refs ...string) *ImageBuild {
	b.cacheTo = append(b.cacheTo, refs...)
	return b
}

// AdditionalContext names another build context, usable as
// COPY --from=name. path may be a directory, an image ("docker-image://x")
// or a URL. Compose only.
func (b *ImageBuild) AdditionalContext(name, path string) *ImageBuild {
	if b.contexts == nil {
		b.contexts = map[string]string{}
	}
	b.contexts[name] = path
	return b
}

// BuildNetwork sets the network mode for RUN steps, such as "host" or
// "none".
func (b *ImageBuild) BuildNetwork(mode string) *ImageBuild {
	b.network = mode
	return b
}

// BuildExtraHost adds an /etc/hosts entry for RUN steps.
func (b *ImageBuild) BuildExtraHost(host, ip string) *ImageBuild {
	b.extraHosts = append(b.extraHosts, host+":"+ip)
	return b
}

// BuildPrivileged runs RUN steps privileged. Compose only.
func (b *ImageBuild) BuildPrivileged() *ImageBuild {
	b.privileged = true
	return b
}

// Squash squashes new layers into one. Engine only (classic builder).
func (b *ImageBuild) Squash() *ImageBuild {
	b.squash = true
	return b
}

// BuildIsolation sets the build isolation (Windows).
func (b *ImageBuild) BuildIsolation(isolation string) *ImageBuild {
	b.isolation = isolation
	return b
}

// Entitlement grants a BuildKit entitlement, such as "network.host".
// Compose only.
func (b *ImageBuild) Entitlement(names ...string) *ImageBuild {
	b.entitlements = append(b.entitlements, names...)
	return b
}

// Provenance sets the provenance attestation mode, such as "mode=max".
// Compose only.
func (b *ImageBuild) Provenance(mode string) *ImageBuild {
	b.provenance = mode
	return b
}

// SBOM sets the SBOM attestation, such as "true". Compose only.
func (b *ImageBuild) SBOM(mode string) *ImageBuild {
	b.sbom = mode
	return b
}

// composeOnly names settings the Engine's classic builder cannot honor.
func (b *ImageBuild) composeOnly() []string {
	var out []string
	add := func(set bool, name string) {
		if set {
			out = append(out, name)
		}
	}
	add(len(b.secrets) > 0, "BuildSecret")
	add(len(b.ssh) > 0, "SSH")
	add(len(b.cacheTo) > 0, "CacheTo")
	add(len(b.contexts) > 0, "AdditionalContext")
	add(b.privileged, "BuildPrivileged")
	add(len(b.entitlements) > 0, "Entitlement")
	add(b.provenance != "", "Provenance")
	add(b.sbom != "", "SBOM")
	return out
}

// Validate reports collected errors, including the inline Dockerfile's.
func (b *ImageBuild) Validate() error {
	errs := append(errList(nil), b.errs...)
	if b.dockerfile != nil {
		if err := b.dockerfile.Validate(); err != nil {
			errs = append(errs, err)
		}
		if b.dockerfilePath != "" {
			errs.add("set Dockerfile or DockerfilePath, not both")
		}
	}
	if b.dockerfile == nil && b.contextDir == "" {
		errs.add("a context directory or an inline Dockerfile is required")
	}
	return errs.join("image build")
}

// buildConfig converts the build into compose-go's form.
func (b *ImageBuild) buildConfig(workingDir string) *types.BuildConfig {
	ctx := b.contextDir
	if ctx == "" {
		ctx = "."
	}
	cfg := &types.BuildConfig{
		Context:    absFrom(workingDir, ctx),
		Dockerfile: b.dockerfilePath,
		Target:     b.target,
		NoCache:    b.noCache,
		Pull:       b.pull,
		Tags:       slices.Clone(b.tags),
		Platforms:  slices.Clone(b.platforms),
		ShmSize:    types.UnitBytes(b.shmSize),
	}
	if b.dockerfile != nil {
		cfg.DockerfileInline = b.dockerfile.String()
	}
	for _, sec := range b.secrets {
		cfg.Secrets = append(cfg.Secrets, types.ServiceSecretConfig{Source: sec.id})
	}
	cfg.SSH = slices.Clone(b.ssh)
	cfg.CacheFrom, cfg.CacheTo = slices.Clone(b.cacheFrom), slices.Clone(b.cacheTo)
	if len(b.contexts) > 0 {
		cfg.AdditionalContexts = types.Mapping{}
		for k, v := range b.contexts {
			cfg.AdditionalContexts[k] = absContext(workingDir, v)
		}
	}
	cfg.Network, cfg.ExtraHosts = b.network, hostsList(b.extraHosts)
	cfg.Privileged, cfg.Isolation = b.privileged, b.isolation
	cfg.Entitlements, cfg.Provenance, cfg.SBOM = b.entitlements, b.provenance, b.sbom
	if len(b.args) > 0 {
		cfg.Args = types.MappingWithEquals{}
		for k, v := range b.args {
			cfg.Args[k] = &v
		}
	}
	if len(b.labels) > 0 {
		cfg.Labels = types.Labels(maps.Clone(b.labels))
	}
	return cfg
}

func imageBuildFromCompose(cfg *types.BuildConfig) *ImageBuild {
	b := NewImageBuild(cfg.Context)
	if cfg.DockerfileInline != "" {
		b.dockerfile = ParseDockerfile(cfg.DockerfileInline)
	} else {
		b.dockerfilePath = cfg.Dockerfile
	}
	b.tags = slices.Clone([]string(cfg.Tags))
	b.target, b.noCache, b.pull = cfg.Target, cfg.NoCache, cfg.Pull
	b.platforms = slices.Clone([]string(cfg.Platforms))
	b.shmSize = int64(cfg.ShmSize)
	for k, v := range cfg.Args {
		if v != nil {
			b.BuildArg(k, *v)
		}
	}
	for k, v := range cfg.Labels {
		b.ImageLabel(k, v)
	}
	for _, sec := range cfg.Secrets {
		b.secrets = append(b.secrets, buildSecret{id: sec.Source})
	}
	b.ssh = slices.Clone(cfg.SSH)
	b.cacheFrom, b.cacheTo = slices.Clone([]string(cfg.CacheFrom)), slices.Clone([]string(cfg.CacheTo))
	for k, v := range cfg.AdditionalContexts {
		b.AdditionalContext(k, v)
	}
	b.network = cfg.Network
	if len(cfg.ExtraHosts) > 0 {
		b.extraHosts = cfg.ExtraHosts.AsList(":")
		slices.Sort(b.extraHosts)
	}
	b.privileged, b.isolation = cfg.Privileged, cfg.Isolation
	b.entitlements, b.provenance, b.sbom = cfg.Entitlements, cfg.Provenance, cfg.SBOM
	return b
}

// contextTar packs the build context, honoring .dockerignore, and adds the
// inline Dockerfile. It returns the archive and the Dockerfile path inside it.
func (b *ImageBuild) contextTar() (io.Reader, string, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	dockerfile := b.dockerfilePath
	if dockerfile == "" {
		dockerfile = "Dockerfile"
	}
	if b.contextDir != "" {
		if err := addDirToTar(tw, b.contextDir, dockerfile); err != nil {
			return nil, "", err
		}
	}
	if b.dockerfile != nil {
		dockerfile = inlineDockerfileName
		body := []byte(b.dockerfile.String())
		if err := tw.WriteHeader(&tar.Header{Name: dockerfile, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			return nil, "", err
		}
		if _, err := tw.Write(body); err != nil {
			return nil, "", err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, "", err
	}
	return &buf, dockerfile, nil
}

func addDirToTar(tw *tar.Writer, root, dockerfile string) error {
	var patterns []string
	if f, err := os.Open(filepath.Join(root, ".dockerignore")); err == nil {
		patterns, err = ignorefile.ReadAll(f)
		f.Close()
		if err != nil {
			return err
		}
	}
	pm, err := patternmatcher.New(patterns)
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		// The Dockerfile and .dockerignore are always sent, as the docker CLI does.
		keep := rel == dockerfile || rel == ".dockerignore"
		if !keep {
			skip, err := pm.MatchesOrParentMatches(rel)
			if err != nil {
				return err
			}
			if skip {
				if d.IsDir() && !pm.Exclusions() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		link := ""
		if info.Mode()&fs.ModeSymlink != 0 {
			if link, err = os.Readlink(path); err != nil {
				return err
			}
		}
		hdr, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		hdr.Name = rel
		hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname = 0, 0, "", ""
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
}

// absContext resolves a local additional context against dir, leaving
// image and URL contexts alone.
func absContext(dir, v string) string {
	if strings.Contains(v, "://") {
		return v
	}
	return absFrom(dir, v)
}
