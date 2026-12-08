// Package containerkit is one Go API over the Docker Engine SDK and the
// Docker Compose SDK.
//
// Describe a container once with [NewContainer]. The same [ContainerSpec]
// runs on the Engine ([Containers.Run]), becomes a Compose service in a
// [Project] ([Project.Service]), and becomes a swarm service
// ([ContainerSpec.SwarmServiceSpec]). The mapping goes both ways:
// [ContainerSpecFromEngine], [ContainerSpecFromService] and
// [ContainerSpecFromSwarm] read SDK types back into a spec, and
// [Container.Spec] and [Stack.ServiceSpec] do it for live objects.
//
// Images are described with [NewDockerfile] and built with [NewImageBuild],
// on the Engine ([Images.Build]) or by Compose as part of a service
// ([ContainerSpec.Build]).
//
// Every operation hangs off [Client] in a resource group, so an editor's
// completion list walks you to it:
//
//	cli.Containers()  run, create, list, prune
//	cli.Container(id) start, stop, logs, exec, inspect, stats, copy, ...
//	cli.Images()      pull, push, build, tag, save, load, prune, ...
//	cli.Networks()    create, connect, disconnect, ...
//	cli.Volumes()     create, inspect, prune, ...
//	cli.Stacks()      bind a Project, load compose files, list projects
//	  *Stack          up, down, ps, logs, run, exec, scale, watch, ...
//	cli.Swarm()       init, join, Nodes(), Services(), Tasks(), Secrets(), Configs()
//	cli.Plugins()     install, enable, disable, ...
//	cli.System()      info, version, disk usage, events, login
//
// Specs are chained builders whose settings are methods. Operation options
// are plain structs, mostly the SDK's own types aliased into this package,
// so field completion works and no SDK import is needed. Specs collect
// configuration errors as they are built; Validate reports them, and every
// operation that consumes a spec validates it first.
//
//	cli, err := containerkit.Connect()
//	if err != nil {
//		return err
//	}
//	defer cli.Close()
//
//	web := containerkit.NewContainer("web").
//		Image("nginx:alpine").
//		Port(8080, 80)
//
//	ctr, err := cli.Containers().Run(ctx, web)
//
// The raw SDK clients stay reachable through [Client.Engine] and
// [Client.Compose].
package containerkit
