package containerkit

import (
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
)

// ContainerResources is the resource block of [ContainerUpdateOptions].
type ContainerResources = container.Resources

// Swarm API types that the swarm option structs embed, aliased so callers
// can fill them without importing the moby API module.
type (
	SwarmSpec        = swarm.Spec
	SwarmVersion     = swarm.Version
	SwarmAnnotations = swarm.Annotations
	NodeSpec         = swarm.NodeSpec
	SecretSpec       = swarm.SecretSpec
	ConfigSpec       = swarm.ConfigSpec
)

// Filters narrows a List call, as in Filters{}.Add("label", "app=web").
type Filters = client.Filters
