package containerkit

import (
	"context"
)

// Containers holds the Engine operations on containers as a group. Get it
// from [Client.Containers]. Operations on one container are methods on
// [Container], from [Client.Container].
type Containers struct{ c *Client }

// Containers groups container operations: run, create, list, prune.
func (c *Client) Containers() *Containers { return &Containers{c: c} }

// Container returns a handle to an existing container by ID or name. It
// does not contact the daemon.
func (c *Client) Container(idOrName string) *Container {
	return &Container{id: idOrName, engine: c.engine}
}

// Run creates and starts a container from spec, pulling the image first if
// the daemon does not have it. On a start failure the created container is
// returned with the error so the caller can inspect or remove it.
func (g *Containers) Run(ctx context.Context, spec *ContainerSpec) (*Container, error) {
	ctr, err := g.Create(ctx, spec)
	if err != nil {
		return nil, err
	}
	if err := ctr.Start(ctx); err != nil {
		return ctr, err
	}
	return ctr, nil
}

// Create creates a container from spec without starting it, pulling the
// image first if the daemon does not have it.
func (g *Containers) Create(ctx context.Context, spec *ContainerSpec) (*Container, error) {
	opts, err := spec.EngineConfig()
	if err != nil {
		return nil, err
	}
	if err := g.c.Images().ensure(ctx, opts.Config.Image); err != nil {
		return nil, err
	}
	res, err := g.c.engine.ContainerCreate(ctx, opts)
	if err != nil {
		return nil, newError("create", spec.owner(), err)
	}
	return &Container{id: res.ID, engine: g.c.engine, Warnings: res.Warnings}, nil
}

// List lists containers. Set All to include stopped ones.
func (g *Containers) List(ctx context.Context, opts ContainerListOptions) (ContainerListResult, error) {
	res, err := g.c.engine.ContainerList(ctx, opts)
	return res, wrapOp("list containers", err)
}

// Prune removes stopped containers.
func (g *Containers) Prune(ctx context.Context, opts ContainerPruneOptions) (ContainerPruneResult, error) {
	res, err := g.c.engine.ContainerPrune(ctx, opts)
	return res, wrapOp("prune containers", err)
}
