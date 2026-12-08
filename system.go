package containerkit

import (
	"context"
)

// System holds daemon-wide Engine operations. Get it from [Client.System].
type System struct{ c *Client }

// System groups daemon-wide operations: info, version, disk usage, events,
// registry login.
func (c *Client) System() *System { return &System{c: c} }

// Info returns daemon information, the same as docker info.
func (g *System) Info(ctx context.Context) (SystemInfoResult, error) {
	res, err := g.c.engine.Info(ctx, InfoOptions{})
	return res, wrapOp("info", err)
}

// Version returns the daemon and API versions.
func (g *System) Version(ctx context.Context) (ServerVersionResult, error) {
	res, err := g.c.engine.ServerVersion(ctx, ServerVersionOptions{})
	return res, wrapOp("version", err)
}

// DiskUsage reports space used by images, containers, volumes and build
// cache.
func (g *System) DiskUsage(ctx context.Context, opts DiskUsageOptions) (DiskUsageResult, error) {
	res, err := g.c.engine.DiskUsage(ctx, opts)
	return res, wrapOp("disk usage", err)
}

// Events streams daemon events until ctx ends. Read Messages and Err from
// the result.
func (g *System) Events(ctx context.Context, opts EventsListOptions) EventsResult {
	return g.c.engine.Events(ctx, opts)
}

// Login checks registry credentials against a registry.
func (g *System) Login(ctx context.Context, opts RegistryLoginOptions) (RegistryLoginResult, error) {
	res, err := g.c.engine.RegistryLogin(ctx, opts)
	return res, wrapOp("login", err)
}
