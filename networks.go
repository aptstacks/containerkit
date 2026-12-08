package containerkit

import (
	"context"
)

// Networks holds the Engine operations on networks. Get it from
// [Client.Networks].
type Networks struct{ c *Client }

// Networks groups network operations.
func (c *Client) Networks() *Networks { return &Networks{c: c} }

// Create creates a network. An empty Driver means bridge.
func (g *Networks) Create(ctx context.Context, name string, opts NetworkCreateOptions) (NetworkCreateResult, error) {
	res, err := g.c.engine.NetworkCreate(ctx, name, opts)
	return res, wrapOp("create network "+name, err)
}

// Ensure creates a bridge network unless one with that name exists.
func (g *Networks) Ensure(ctx context.Context, name string) error {
	if _, err := g.c.engine.NetworkInspect(ctx, name, NetworkInspectOptions{}); err == nil {
		return nil
	}
	_, err := g.Create(ctx, name, NetworkCreateOptions{})
	return err
}

// Inspect returns the daemon's description of a network.
func (g *Networks) Inspect(ctx context.Context, name string, opts NetworkInspectOptions) (NetworkInspectResult, error) {
	res, err := g.c.engine.NetworkInspect(ctx, name, opts)
	return res, wrapOp("inspect network "+name, err)
}

// List lists networks.
func (g *Networks) List(ctx context.Context, opts NetworkListOptions) (NetworkListResult, error) {
	res, err := g.c.engine.NetworkList(ctx, opts)
	return res, wrapOp("list networks", err)
}

// Remove removes a network.
func (g *Networks) Remove(ctx context.Context, name string) error {
	_, err := g.c.engine.NetworkRemove(ctx, name, NetworkRemoveOptions{})
	return wrapOp("remove network "+name, err)
}

// Connect attaches a running or created container to a network.
func (g *Networks) Connect(ctx context.Context, network string, opts NetworkConnectOptions) error {
	_, err := g.c.engine.NetworkConnect(ctx, network, opts)
	return wrapOp("connect network "+network, err)
}

// Disconnect detaches a container from a network.
func (g *Networks) Disconnect(ctx context.Context, network string, opts NetworkDisconnectOptions) error {
	_, err := g.c.engine.NetworkDisconnect(ctx, network, opts)
	return wrapOp("disconnect network "+network, err)
}

// Prune removes unused networks.
func (g *Networks) Prune(ctx context.Context, opts NetworkPruneOptions) (NetworkPruneResult, error) {
	res, err := g.c.engine.NetworkPrune(ctx, opts)
	return res, wrapOp("prune networks", err)
}
