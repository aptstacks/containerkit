package containerkit

import (
	"context"
	"io"
)

// Plugins holds the Engine operations on managed plugins. Get it from
// [Client.Plugins].
type Plugins struct{ c *Client }

// Plugins groups plugin operations.
func (c *Client) Plugins() *Plugins { return &Plugins{c: c} }

// Install pulls and installs a plugin, then waits for the install to finish.
func (g *Plugins) Install(ctx context.Context, name string, opts PluginInstallOptions) error {
	res, err := g.c.engine.PluginInstall(ctx, name, opts)
	if err != nil {
		return wrapOp("install plugin "+name, err)
	}
	defer res.Close()
	return wrapOp("install plugin "+name, drainJSONStream(res, nil))
}

// Create creates a plugin from a tar context holding config.json and rootfs.
func (g *Plugins) Create(ctx context.Context, archive io.Reader, opts PluginCreateOptions) error {
	_, err := g.c.engine.PluginCreate(ctx, archive, opts)
	return wrapOp("create plugin", err)
}

// Inspect returns a plugin's description.
func (g *Plugins) Inspect(ctx context.Context, name string) (PluginInspectResult, error) {
	res, err := g.c.engine.PluginInspect(ctx, name, PluginInspectOptions{})
	return res, wrapOp("inspect plugin "+name, err)
}

// List lists installed plugins.
func (g *Plugins) List(ctx context.Context, opts PluginListOptions) (PluginListResult, error) {
	res, err := g.c.engine.PluginList(ctx, opts)
	return res, wrapOp("list plugins", err)
}

// Enable enables a plugin.
func (g *Plugins) Enable(ctx context.Context, name string, opts PluginEnableOptions) error {
	_, err := g.c.engine.PluginEnable(ctx, name, opts)
	return wrapOp("enable plugin "+name, err)
}

// Disable disables a plugin.
func (g *Plugins) Disable(ctx context.Context, name string, opts PluginDisableOptions) error {
	_, err := g.c.engine.PluginDisable(ctx, name, opts)
	return wrapOp("disable plugin "+name, err)
}

// Remove removes a plugin.
func (g *Plugins) Remove(ctx context.Context, name string, opts PluginRemoveOptions) error {
	_, err := g.c.engine.PluginRemove(ctx, name, opts)
	return wrapOp("remove plugin "+name, err)
}

// Upgrade upgrades a disabled plugin to a new remote reference and waits for
// it to finish.
func (g *Plugins) Upgrade(ctx context.Context, name string, opts PluginUpgradeOptions) error {
	res, err := g.c.engine.PluginUpgrade(ctx, name, opts)
	if err != nil {
		return wrapOp("upgrade plugin "+name, err)
	}
	defer res.Close()
	return wrapOp("upgrade plugin "+name, drainJSONStream(res, nil))
}

// Push pushes a plugin to a registry and waits for it to finish.
func (g *Plugins) Push(ctx context.Context, name string, opts PluginPushOptions) error {
	res, err := g.c.engine.PluginPush(ctx, name, opts)
	if err != nil {
		return wrapOp("push plugin "+name, err)
	}
	defer res.Close()
	return wrapOp("push plugin "+name, drainJSONStream(res, nil))
}

// Set changes plugin settings, given as "KEY=VALUE" strings.
func (g *Plugins) Set(ctx context.Context, name string, settings ...string) error {
	_, err := g.c.engine.PluginSet(ctx, name, PluginSetOptions{Args: settings})
	return wrapOp("set plugin "+name, err)
}
