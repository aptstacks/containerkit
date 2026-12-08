package containerkit

import (
	"context"
)

// Volumes holds the Engine operations on volumes. Get it from
// [Client.Volumes].
type Volumes struct{ c *Client }

// Volumes groups volume operations.
func (c *Client) Volumes() *Volumes { return &Volumes{c: c} }

// Create creates a volume. Creating one that exists returns it unchanged.
func (g *Volumes) Create(ctx context.Context, opts VolumeCreateOptions) (VolumeCreateResult, error) {
	res, err := g.c.engine.VolumeCreate(ctx, opts)
	return res, wrapOp("create volume "+opts.Name, err)
}

// Inspect returns the daemon's description of a volume.
func (g *Volumes) Inspect(ctx context.Context, name string) (VolumeInspectResult, error) {
	res, err := g.c.engine.VolumeInspect(ctx, name, VolumeInspectOptions{})
	return res, wrapOp("inspect volume "+name, err)
}

// List lists volumes.
func (g *Volumes) List(ctx context.Context, opts VolumeListOptions) (VolumeListResult, error) {
	res, err := g.c.engine.VolumeList(ctx, opts)
	return res, wrapOp("list volumes", err)
}

// Update updates a cluster volume.
func (g *Volumes) Update(ctx context.Context, name string, opts VolumeUpdateOptions) error {
	_, err := g.c.engine.VolumeUpdate(ctx, name, opts)
	return wrapOp("update volume "+name, err)
}

// Remove removes a volume. force removes it even if it is in use.
func (g *Volumes) Remove(ctx context.Context, name string, force bool) error {
	_, err := g.c.engine.VolumeRemove(ctx, name, VolumeRemoveOptions{Force: force})
	return wrapOp("remove volume "+name, err)
}

// Prune removes unused volumes.
func (g *Volumes) Prune(ctx context.Context, opts VolumePruneOptions) (VolumePruneResult, error) {
	res, err := g.c.engine.VolumePrune(ctx, opts)
	return res, wrapOp("prune volumes", err)
}
