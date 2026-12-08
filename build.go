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
	errs           errList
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
