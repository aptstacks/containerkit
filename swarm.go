package containerkit

import (
	"context"
)

// Swarm holds swarm-mode operations. Get it from [Client.Swarm]. Nodes,
// services, tasks, secrets and configs hang off it as their own groups.
type Swarm struct{ c *Client }

// Swarm groups swarm-mode operations.
func (c *Client) Swarm() *Swarm { return &Swarm{c: c} }

// Init makes this daemon the first manager of a new swarm and returns the
// node ID.
func (g *Swarm) Init(ctx context.Context, opts SwarmInitOptions) (SwarmInitResult, error) {
	res, err := g.c.engine.SwarmInit(ctx, opts)
	return res, wrapOp("swarm init", err)
}

// Join joins this daemon to an existing swarm.
func (g *Swarm) Join(ctx context.Context, opts SwarmJoinOptions) error {
	_, err := g.c.engine.SwarmJoin(ctx, opts)
	return wrapOp("swarm join", err)
}

// Leave leaves the swarm. force is required for the last manager.
func (g *Swarm) Leave(ctx context.Context, force bool) error {
	_, err := g.c.engine.SwarmLeave(ctx, SwarmLeaveOptions{Force: force})
	return wrapOp("swarm leave", err)
}

// Inspect returns the swarm's description, including join tokens.
func (g *Swarm) Inspect(ctx context.Context) (SwarmInspectResult, error) {
	res, err := g.c.engine.SwarmInspect(ctx, SwarmInspectOptions{})
	return res, wrapOp("swarm inspect", err)
}

// Update changes swarm settings.
func (g *Swarm) Update(ctx context.Context, opts SwarmUpdateOptions) error {
	_, err := g.c.engine.SwarmUpdate(ctx, opts)
	return wrapOp("swarm update", err)
}

// UnlockKey returns the key that unlocks an autolocked manager.
func (g *Swarm) UnlockKey(ctx context.Context) (SwarmGetUnlockKeyResult, error) {
	res, err := g.c.engine.SwarmGetUnlockKey(ctx)
	return res, wrapOp("swarm unlock key", err)
}

// Unlock unlocks a locked manager with its unlock key.
func (g *Swarm) Unlock(ctx context.Context, key string) error {
	_, err := g.c.engine.SwarmUnlock(ctx, SwarmUnlockOptions{Key: key})
	return wrapOp("swarm unlock", err)
}

// Nodes groups operations on swarm nodes.
func (g *Swarm) Nodes() *SwarmNodes { return &SwarmNodes{c: g.c} }

// Services groups operations on swarm services.
func (g *Swarm) Services() *SwarmServices { return &SwarmServices{c: g.c} }

// Tasks groups operations on swarm tasks.
func (g *Swarm) Tasks() *SwarmTasks { return &SwarmTasks{c: g.c} }

// Secrets groups operations on swarm secrets.
func (g *Swarm) Secrets() *SwarmSecrets { return &SwarmSecrets{c: g.c} }

// Configs groups operations on swarm configs.
func (g *Swarm) Configs() *SwarmConfigs { return &SwarmConfigs{c: g.c} }

// SwarmNodes holds operations on swarm nodes. Get it from [Swarm.Nodes].
type SwarmNodes struct{ c *Client }

// List lists nodes.
func (g *SwarmNodes) List(ctx context.Context, opts NodeListOptions) (NodeListResult, error) {
	res, err := g.c.engine.NodeList(ctx, opts)
	return res, wrapOp("list nodes", err)
}

// Inspect returns a node's description.
func (g *SwarmNodes) Inspect(ctx context.Context, id string) (NodeInspectResult, error) {
	res, err := g.c.engine.NodeInspect(ctx, id, NodeInspectOptions{})
	return res, wrapOp("inspect node "+id, err)
}

// Update changes a node's spec at the given version.
func (g *SwarmNodes) Update(ctx context.Context, id string, opts NodeUpdateOptions) error {
	_, err := g.c.engine.NodeUpdate(ctx, id, opts)
	return wrapOp("update node "+id, err)
}

// Remove removes a node from the swarm.
func (g *SwarmNodes) Remove(ctx context.Context, id string, force bool) error {
	_, err := g.c.engine.NodeRemove(ctx, id, NodeRemoveOptions{Force: force})
	return wrapOp("remove node "+id, err)
}

// SwarmServices holds operations on swarm services. Get it from
// [Swarm.Services].
type SwarmServices struct{ c *Client }

// Create creates a service. Build the spec with
// [ContainerSpec.SwarmServiceSpec] or by hand.
func (g *SwarmServices) Create(ctx context.Context, opts ServiceCreateOptions) (ServiceCreateResult, error) {
	res, err := g.c.engine.ServiceCreate(ctx, opts)
	return res, wrapOp("create service "+opts.Spec.Name, err)
}

// Inspect returns a service's description.
func (g *SwarmServices) Inspect(ctx context.Context, id string) (ServiceInspectResult, error) {
	res, err := g.c.engine.ServiceInspect(ctx, id, ServiceInspectOptions{})
	return res, wrapOp("inspect service "+id, err)
}

// List lists services.
func (g *SwarmServices) List(ctx context.Context, opts ServiceListOptions) (ServiceListResult, error) {
	res, err := g.c.engine.ServiceList(ctx, opts)
	return res, wrapOp("list services", err)
}

// Update replaces a service's spec at the given version.
func (g *SwarmServices) Update(ctx context.Context, id string, opts ServiceUpdateOptions) (ServiceUpdateResult, error) {
	res, err := g.c.engine.ServiceUpdate(ctx, id, opts)
	return res, wrapOp("update service "+id, err)
}

// Remove removes a service.
func (g *SwarmServices) Remove(ctx context.Context, id string) error {
	_, err := g.c.engine.ServiceRemove(ctx, id, ServiceRemoveOptions{})
	return wrapOp("remove service "+id, err)
}

// Logs returns a service's multiplexed log stream. The caller must close it.
func (g *SwarmServices) Logs(ctx context.Context, id string, opts ServiceLogsOptions) (ServiceLogsResult, error) {
	res, err := g.c.engine.ServiceLogs(ctx, id, opts)
	return res, wrapOp("service logs "+id, err)
}

// SwarmTasks holds operations on swarm tasks. Get it from [Swarm.Tasks].
type SwarmTasks struct{ c *Client }

// List lists tasks.
func (g *SwarmTasks) List(ctx context.Context, opts TaskListOptions) (TaskListResult, error) {
	res, err := g.c.engine.TaskList(ctx, opts)
	return res, wrapOp("list tasks", err)
}

// Inspect returns a task's description.
func (g *SwarmTasks) Inspect(ctx context.Context, id string) (TaskInspectResult, error) {
	res, err := g.c.engine.TaskInspect(ctx, id, TaskInspectOptions{})
	return res, wrapOp("inspect task "+id, err)
}

// Logs returns a task's multiplexed log stream. The caller must close it.
func (g *SwarmTasks) Logs(ctx context.Context, id string, opts TaskLogsOptions) (TaskLogsResult, error) {
	res, err := g.c.engine.TaskLogs(ctx, id, opts)
	return res, wrapOp("task logs "+id, err)
}

// SwarmSecrets holds operations on swarm secrets. Get it from
// [Swarm.Secrets].
type SwarmSecrets struct{ c *Client }

// Create creates a secret.
func (g *SwarmSecrets) Create(ctx context.Context, opts SecretCreateOptions) (SecretCreateResult, error) {
	res, err := g.c.engine.SecretCreate(ctx, opts)
	return res, wrapOp("create secret", err)
}

// Inspect returns a secret's description, without its data.
func (g *SwarmSecrets) Inspect(ctx context.Context, id string) (SecretInspectResult, error) {
	res, err := g.c.engine.SecretInspect(ctx, id, SecretInspectOptions{})
	return res, wrapOp("inspect secret "+id, err)
}

// List lists secrets.
func (g *SwarmSecrets) List(ctx context.Context, opts SecretListOptions) (SecretListResult, error) {
	res, err := g.c.engine.SecretList(ctx, opts)
	return res, wrapOp("list secrets", err)
}

// Update changes a secret's labels at the given version.
func (g *SwarmSecrets) Update(ctx context.Context, id string, opts SecretUpdateOptions) error {
	_, err := g.c.engine.SecretUpdate(ctx, id, opts)
	return wrapOp("update secret "+id, err)
}

// Remove removes a secret.
func (g *SwarmSecrets) Remove(ctx context.Context, id string) error {
	_, err := g.c.engine.SecretRemove(ctx, id, SecretRemoveOptions{})
	return wrapOp("remove secret "+id, err)
}

// SwarmConfigs holds operations on swarm configs. Get it from
// [Swarm.Configs].
type SwarmConfigs struct{ c *Client }

// Create creates a config.
func (g *SwarmConfigs) Create(ctx context.Context, opts ConfigCreateOptions) (ConfigCreateResult, error) {
	res, err := g.c.engine.ConfigCreate(ctx, opts)
	return res, wrapOp("create config", err)
}

// Inspect returns a config's description.
func (g *SwarmConfigs) Inspect(ctx context.Context, id string) (ConfigInspectResult, error) {
	res, err := g.c.engine.ConfigInspect(ctx, id, ConfigInspectOptions{})
	return res, wrapOp("inspect config "+id, err)
}

// List lists configs.
func (g *SwarmConfigs) List(ctx context.Context, opts ConfigListOptions) (ConfigListResult, error) {
	res, err := g.c.engine.ConfigList(ctx, opts)
	return res, wrapOp("list configs", err)
}

// Update changes a config's labels at the given version.
func (g *SwarmConfigs) Update(ctx context.Context, id string, opts ConfigUpdateOptions) error {
	_, err := g.c.engine.ConfigUpdate(ctx, id, opts)
	return wrapOp("update config "+id, err)
}

// Remove removes a config.
func (g *SwarmConfigs) Remove(ctx context.Context, id string) error {
	_, err := g.c.engine.ConfigRemove(ctx, id, ConfigRemoveOptions{})
	return wrapOp("remove config "+id, err)
}
