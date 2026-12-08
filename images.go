package containerkit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/jsonstream"
)

// Images holds the Engine operations on images. Get it from
// [Client.Images].
type Images struct{ c *Client }

// Images groups image operations: pull, push, build, tag, inspect, save,
// load, prune and the rest.
func (c *Client) Images() *Images { return &Images{c: c} }

// Pull pulls ref and waits for it to finish. Progress lines are written to
// progress when it is not nil.
func (g *Images) Pull(ctx context.Context, ref string, opts ImagePullOptions, progress io.Writer) error {
	resp, err := g.c.engine.ImagePull(ctx, ref, opts)
	if err != nil {
		return wrapOp("pull "+ref, err)
	}
	defer resp.Close()
	return wrapOp("pull "+ref, drainJSONStream(resp, progress))
}

// Push pushes ref and waits for it to finish. Progress lines are written to
// progress when it is not nil.
func (g *Images) Push(ctx context.Context, ref string, opts ImagePushOptions, progress io.Writer) error {
	resp, err := g.c.engine.ImagePush(ctx, ref, opts)
	if err != nil {
		return wrapOp("push "+ref, err)
	}
	defer resp.Close()
	return wrapOp("push "+ref, drainJSONStream(resp, progress))
}

// Build builds b on the Engine and waits for it to finish. Build output is
// written to logs when it is not nil.
func (g *Images) Build(ctx context.Context, b *ImageBuild, logs io.Writer) error {
	if err := b.Validate(); err != nil {
		return err
	}
	var errs errList
	for _, name := range b.composeOnly() {
		errs.add("%s needs BuildKit; build through Compose with ContainerSpec.Build", name)
	}
	if err := errs.join("image build"); err != nil {
		return err
	}
	archive, dockerfile, err := b.contextTar()
	if err != nil {
		return wrapOp("build context", err)
	}
	opts := ImageBuildOptions{
		Tags:        b.tags,
		Dockerfile:  dockerfile,
		NoCache:     b.noCache,
		PullParent:  b.pull,
		Target:      b.target,
		Labels:      b.labels,
		ShmSize:     b.shmSize,
		Remove:      true,
		ForceRemove: true,
		CacheFrom:   b.cacheFrom,
		NetworkMode: b.network,
		ExtraHosts:  b.extraHosts,
		Squash:      b.squash,
		Isolation:   container.Isolation(b.isolation),
	}
	if len(b.args) > 0 {
		opts.BuildArgs = map[string]*string{}
		for k, v := range b.args {
			opts.BuildArgs[k] = &v
		}
	}
	for _, p := range b.platforms {
		plat, err := parsePlatform(p)
		if err != nil {
			return err
		}
		opts.Platforms = append(opts.Platforms, plat)
	}
	res, err := g.c.engine.ImageBuild(ctx, archive, opts)
	if err != nil {
		return wrapOp("build", err)
	}
	defer res.Body.Close()
	return wrapOp("build", drainJSONStream(res.Body, logs))
}

// Exists reports whether the daemon has ref locally.
func (g *Images) Exists(ctx context.Context, ref string) (bool, error) {
	_, err := g.c.engine.ImageInspect(ctx, ref)
	if err == nil {
		return true, nil
	}
	if cerrdefs.IsNotFound(err) {
		return false, nil
	}
	return false, wrapOp("inspect image "+ref, err)
}

// Inspect returns the daemon's description of an image.
func (g *Images) Inspect(ctx context.Context, ref string) (ImageInspectResult, error) {
	res, err := g.c.engine.ImageInspect(ctx, ref)
	return res, wrapOp("inspect image "+ref, err)
}

// List lists local images.
func (g *Images) List(ctx context.Context, opts ImageListOptions) (ImageListResult, error) {
	res, err := g.c.engine.ImageList(ctx, opts)
	return res, wrapOp("list images", err)
}

// Remove removes an image. Set Force to untag it from containers too.
func (g *Images) Remove(ctx context.Context, ref string, opts ImageRemoveOptions) (ImageRemoveResult, error) {
	res, err := g.c.engine.ImageRemove(ctx, ref, opts)
	return res, wrapOp("remove image "+ref, err)
}

// Tag adds the reference target to the image source.
func (g *Images) Tag(ctx context.Context, source, target string) error {
	_, err := g.c.engine.ImageTag(ctx, ImageTagOptions{Source: source, Target: target})
	return wrapOp("tag "+source, err)
}

// History returns the layers an image was built from.
func (g *Images) History(ctx context.Context, ref string) (ImageHistoryResult, error) {
	res, err := g.c.engine.ImageHistory(ctx, ref)
	return res, wrapOp("image history "+ref, err)
}

// Attestations returns the attestations attached to an image.
func (g *Images) Attestations(ctx context.Context, ref string) (ImageAttestationsResult, error) {
	res, err := g.c.engine.ImageAttestations(ctx, ref)
	return res, wrapOp("image attestations "+ref, err)
}

// Save exports images as a tar archive. The caller must close the reader.
func (g *Images) Save(ctx context.Context, refs ...string) (io.ReadCloser, error) {
	res, err := g.c.engine.ImageSave(ctx, refs)
	if err != nil {
		return nil, wrapOp("save images", err)
	}
	return res, nil
}

// Load imports images from a tar archive made by [Images.Save] or
// docker save.
func (g *Images) Load(ctx context.Context, archive io.Reader) error {
	res, err := g.c.engine.ImageLoad(ctx, archive)
	if err != nil {
		return wrapOp("load images", err)
	}
	defer res.Close()
	return wrapOp("load images", drainJSONStream(res, nil))
}

// Import creates an image from a filesystem tarball and tags it ref.
func (g *Images) Import(ctx context.Context, source ImageImportSource, ref string, opts ImageImportOptions) error {
	res, err := g.c.engine.ImageImport(ctx, source, ref, opts)
	if err != nil {
		return wrapOp("import image", err)
	}
	defer res.Close()
	return wrapOp("import image", drainJSONStream(res, nil))
}

// Search searches the registry for images matching term.
func (g *Images) Search(ctx context.Context, term string, opts ImageSearchOptions) (ImageSearchResult, error) {
	res, err := g.c.engine.ImageSearch(ctx, term, opts)
	return res, wrapOp("search images", err)
}

// Prune removes unused images. By default only dangling ones.
func (g *Images) Prune(ctx context.Context, opts ImagePruneOptions) (ImagePruneResult, error) {
	res, err := g.c.engine.ImagePrune(ctx, opts)
	return res, wrapOp("prune images", err)
}

// InspectRemote returns the registry's manifest and platforms for ref
// without pulling it.
func (g *Images) InspectRemote(ctx context.Context, ref string, opts DistributionInspectOptions) (DistributionInspectResult, error) {
	res, err := g.c.engine.DistributionInspect(ctx, ref, opts)
	return res, wrapOp("inspect remote image "+ref, err)
}

// PruneBuildCache removes build cache.
func (g *Images) PruneBuildCache(ctx context.Context, opts BuildCachePruneOptions) (BuildCachePruneResult, error) {
	res, err := g.c.engine.BuildCachePrune(ctx, opts)
	return res, wrapOp("prune build cache", err)
}

// CancelBuild cancels a running build by its build ID.
func (g *Images) CancelBuild(ctx context.Context, buildID string) error {
	_, err := g.c.engine.BuildCancel(ctx, buildID, BuildCancelOptions{})
	return wrapOp("cancel build", err)
}

func (g *Images) ensure(ctx context.Context, ref string) error {
	ok, err := g.Exists(ctx, ref)
	if err != nil || ok {
		return err
	}
	return g.Pull(ctx, ref, ImagePullOptions{}, nil)
}

// drainJSONStream reads a pull, push, load or build progress stream to the
// end, writing text to logs and returning the first error in the stream.
func drainJSONStream(r io.Reader, logs io.Writer) error {
	dec := newJSONDecoder(r)
	for {
		var m jsonstream.Message
		if err := dec.Decode(&m); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if m.Error != nil {
			return errors.New(strings.TrimSpace(m.Error.Message))
		}
		if logs == nil {
			continue
		}
		switch {
		case m.Stream != "":
			io.WriteString(logs, m.Stream)
		case m.Status != "" && m.ID != "":
			fmt.Fprintf(logs, "%s: %s\n", m.ID, m.Status)
		case m.Status != "":
			fmt.Fprintln(logs, m.Status)
		}
	}
}
