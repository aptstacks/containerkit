package containerkit

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/moby/moby/api/types/mount"
)

// Relabel is an SELinux relabel option for a bind or volume mount: the
// ":z" and ":Z" suffixes of "docker run -v".
type Relabel string

// SELinux relabel options accepted by [BindMount.Relabel] and
// [VolumeMount.Relabel].
const (
	// RelabelShared relabels the content so every container may share it
	// (":z").
	RelabelShared Relabel = "z"
	// RelabelPrivate relabels the content so only this container may use
	// it (":Z").
	RelabelPrivate Relabel = "Z"
)

// BindPropagation is the mount propagation of a bind mount.
type BindPropagation string

// Bind propagation modes accepted by [BindMount.Propagation].
const (
	PropagateRPrivate BindPropagation = "rprivate"
	PropagatePrivate  BindPropagation = "private"
	PropagateRShared  BindPropagation = "rshared"
	PropagateShared   BindPropagation = "shared"
	PropagateRSlave   BindPropagation = "rslave"
	PropagateSlave    BindPropagation = "slave"
)

const mountImage mountKind = "image"

// mountOpts holds the per-type options of a mount. Only the fields of the
// mount's own kind are set.
type mountOpts struct {
	relabel Relabel

	// Bind.
	propagation            BindPropagation
	nonRecursive           bool
	readOnlyNonRecursive   bool
	readOnlyForceRecursive bool
	createHostPath         bool

	// Volume.
	noCopy     bool
	labels     map[string]string
	driver     string
	driverOpts map[string]string

	// Volume and image.
	subpath string

	// Tmpfs.
	size  int64
	mode  os.FileMode
	flags [][]string
}

func (m mountSpec) clone() mountSpec {
	m.labels = maps.Clone(m.labels)
	m.driverOpts = maps.Clone(m.driverOpts)
	m.flags = slices.Clone(m.flags)
	return m
}

// BindMount is a host path mounted into a container, with every option the
// Engine and Compose support. Start one with [NewBindMount] and add it with
// [ContainerSpec.BindMount]. For a plain bind, [ContainerSpec.Bind] is
// shorter.
type BindMount struct{ m mountSpec }

// NewBindMount mounts hostPath at target. A relative hostPath is resolved
// against the current directory on the Engine, and against the project
// working directory in Compose.
func NewBindMount(hostPath, target string) *BindMount {
	return &BindMount{mountSpec{kind: mountBind, source: hostPath, target: target}}
}

// ReadOnly mounts the path read-only.
func (b *BindMount) ReadOnly() *BindMount { b.m.readOnly = true; return b }

// Relabel has the daemon relabel the host path for SELinux, like ":z" or
// ":Z" on "docker run -v". It cannot be combined with the non-recursive
// options, and swarm services do not support it.
func (b *BindMount) Relabel(r Relabel) *BindMount { b.m.relabel = r; return b }

// Propagation sets the mount propagation, such as [PropagateRShared].
func (b *BindMount) Propagation(p BindPropagation) *BindMount { b.m.propagation = p; return b }

// NonRecursive does not bind the mounts below the host path.
func (b *BindMount) NonRecursive() *BindMount { b.m.nonRecursive = true; return b }

// ReadOnlyNonRecursive makes a [BindMount.ReadOnly] mount read-only only at
// its top: mounts below the host path stay writable.
func (b *BindMount) ReadOnlyNonRecursive() *BindMount {
	b.m.readOnly, b.m.readOnlyNonRecursive = true, true
	return b
}

// ReadOnlyForceRecursive makes a [BindMount.ReadOnly] mount fail unless
// every mount below the host path can be made read-only too.
func (b *BindMount) ReadOnlyForceRecursive() *BindMount {
	b.m.readOnly, b.m.readOnlyForceRecursive = true, true
	return b
}

// CreateHostPath creates the host path when it is missing. Compose always
// does; on the Engine a missing host path is an error without it.
func (b *BindMount) CreateHostPath() *BindMount { b.m.createHostPath = true; return b }

// VolumeMount is a named volume mounted into a container, with every option
// the Engine and Compose support. Start one with [NewVolumeMount] and add it
// with [ContainerSpec.VolumeMount]. For a plain volume,
// [ContainerSpec.Volume] is shorter.
type VolumeMount struct{ m mountSpec }

// NewVolumeMount mounts the named volume at target. In a [Project] the
// volume is declared automatically unless [Project.NamedVolume] configures
// it.
func NewVolumeMount(name, target string) *VolumeMount {
	return &VolumeMount{mountSpec{kind: mountVolume, source: name, target: target}}
}

// ReadOnly mounts the volume read-only.
func (v *VolumeMount) ReadOnly() *VolumeMount { v.m.readOnly = true; return v }

// Relabel has the daemon relabel the volume for SELinux, like ":z" or ":Z"
// on "docker run -v". It cannot be combined with Subpath, Label or Driver
// (or with NoCopy in Compose), and swarm services do not support it.
func (v *VolumeMount) Relabel(r Relabel) *VolumeMount { v.m.relabel = r; return v }

// NoCopy does not copy the image content at target into a new, empty
// volume.
func (v *VolumeMount) NoCopy() *VolumeMount { v.m.noCopy = true; return v }

// Subpath mounts only this path inside the volume.
func (v *VolumeMount) Subpath(path string) *VolumeMount { v.m.subpath = path; return v }

// Label sets a label on the volume when this mount creates it.
func (v *VolumeMount) Label(key, value string) *VolumeMount {
	if v.m.labels == nil {
		v.m.labels = map[string]string{}
	}
	v.m.labels[key] = value
	return v
}

// Driver sets the volume driver used when this mount creates the volume.
// Engine and swarm only: in a [Project] use [Project.NamedVolume].
func (v *VolumeMount) Driver(name string) *VolumeMount { v.m.driver = name; return v }

// DriverOpt sets one option of the volume driver. Engine and swarm only.
func (v *VolumeMount) DriverOpt(key, value string) *VolumeMount {
	if v.m.driverOpts == nil {
		v.m.driverOpts = map[string]string{}
	}
	v.m.driverOpts[key] = value
	return v
}

// TmpfsMount is an in-memory filesystem mounted into a container. Start one
// with [NewTmpfsMount] and add it with [ContainerSpec.TmpfsMount]. For a
// plain tmpfs, [ContainerSpec.Tmpfs] is shorter.
type TmpfsMount struct{ m mountSpec }

// NewTmpfsMount mounts a tmpfs at target.
func NewTmpfsMount(target string) *TmpfsMount {
	return &TmpfsMount{mountSpec{kind: mountTmpfs, target: target}}
}

// ReadOnly mounts the tmpfs read-only.
func (t *TmpfsMount) ReadOnly() *TmpfsMount { t.m.readOnly = true; return t }

// Size caps the tmpfs in bytes, such as 64 * containerkit.MiB.
func (t *TmpfsMount) Size(bytes int64) *TmpfsMount { t.m.size = bytes; return t }

// Mode sets the permission bits of the tmpfs root, such as 0o1777.
func (t *TmpfsMount) Mode(mode os.FileMode) *TmpfsMount { t.m.mode = mode; return t }

// Flag adds a tmpfs mount flag, such as "noexec" or "nosuid". Engine and
// swarm only: Compose has no field for them.
func (t *TmpfsMount) Flag(name string) *TmpfsMount {
	t.m.flags = append(t.m.flags, []string{name})
	return t
}

// Option adds a tmpfs mount option with a value, such as ("nr_inodes",
// "10k"). Engine and swarm only.
func (t *TmpfsMount) Option(key, value string) *TmpfsMount {
	t.m.flags = append(t.m.flags, []string{key, value})
	return t
}

// ImageMount mounts the filesystem of an image into a container, read-only.
// It needs Docker Engine 28 or later. Start one with [NewImageMount] and add
// it with [ContainerSpec.ImageMount].
type ImageMount struct{ m mountSpec }

// NewImageMount mounts the image ref at target.
func NewImageMount(ref, target string) *ImageMount {
	return &ImageMount{mountSpec{kind: mountImage, source: ref, target: target, readOnly: true}}
}

// Subpath mounts only this path inside the image.
func (i *ImageMount) Subpath(path string) *ImageMount { i.m.subpath = path; return i }

// BindMount adds a bind mount built with [NewBindMount]. The spec keeps a
// copy, so later changes to m do not affect it.
func (s *ContainerSpec) BindMount(m *BindMount) *ContainerSpec {
	if m == nil {
		s.errs.add("BindMount: nil mount")
		return s
	}
	return s.addMount(m.m.clone())
}

// VolumeMount adds a volume mount built with [NewVolumeMount]. The spec
// keeps a copy.
func (s *ContainerSpec) VolumeMount(m *VolumeMount) *ContainerSpec {
	if m == nil {
		s.errs.add("VolumeMount: nil mount")
		return s
	}
	return s.addMount(m.m.clone())
}

// TmpfsMount adds a tmpfs mount built with [NewTmpfsMount]. The spec keeps
// a copy.
func (s *ContainerSpec) TmpfsMount(m *TmpfsMount) *ContainerSpec {
	if m == nil {
		s.errs.add("TmpfsMount: nil mount")
		return s
	}
	return s.addMount(m.m.clone())
}

// ImageMount adds an image mount built with [NewImageMount]. The spec keeps
// a copy.
func (s *ContainerSpec) ImageMount(m *ImageMount) *ContainerSpec {
	if m == nil {
		s.errs.add("ImageMount: nil mount")
		return s
	}
	return s.addMount(m.m.clone())
}

// mountErrors reports options that are invalid for the mount on any
// runtime.
func (m mountSpec) mountErrors() []string {
	var errs []string
	add := func(format string, a ...any) { errs = append(errs, fmt.Sprintf(format, a...)) }
	if m.target == "" || !strings.HasPrefix(m.target, "/") {
		add("target %q must be an absolute container path", m.target)
	}
	if m.kind != mountTmpfs && m.source == "" {
		add("source is empty")
	}
	switch m.relabel {
	case "", RelabelShared, RelabelPrivate:
	default:
		add("unknown SELinux relabel %q; use RelabelShared or RelabelPrivate", m.relabel)
	}
	if m.relabel != "" && m.kind != mountBind && m.kind != mountVolume {
		add("Relabel only applies to bind and volume mounts")
	}
	switch m.propagation {
	case "", PropagateRPrivate, PropagatePrivate, PropagateRShared, PropagateShared, PropagateRSlave, PropagateSlave:
	default:
		add("unknown propagation %q", m.propagation)
	}
	if m.readOnlyNonRecursive && m.readOnlyForceRecursive {
		add("ReadOnlyNonRecursive and ReadOnlyForceRecursive cannot be combined")
	}
	if m.relabel != "" && (m.nonRecursive || m.readOnlyNonRecursive || m.readOnlyForceRecursive) {
		add("Relabel cannot be combined with the non-recursive options")
	}
	if m.relabel != "" && (m.subpath != "" || len(m.labels) > 0 || m.driver != "" || len(m.driverOpts) > 0) {
		add("Relabel cannot be combined with Subpath, Label or Driver: the daemon relabels only volumes given in the short form")
	}
	if m.size < 0 {
		add("tmpfs size is negative")
	}
	for _, f := range m.flags {
		if f[0] == "" {
			add("tmpfs option name is empty")
		}
	}
	return errs
}

// bindString renders a relabeled mount in the short "source:target:opts"
// form, the only one the daemon relabels. absSource is the resolved bind
// source.
func (m mountSpec) bindString(source string) string {
	opts := []string{"rw"}
	if m.readOnly {
		opts[0] = "ro"
	}
	if m.relabel != "" {
		opts = append(opts, string(m.relabel))
	}
	if m.propagation != "" {
		opts = append(opts, string(m.propagation))
	}
	if m.noCopy {
		opts = append(opts, "nocopy")
	}
	return source + ":" + m.target + ":" + strings.Join(opts, ",")
}

// engineMount converts the mount for the Engine and swarm Mount API.
// source is the resolved source.
func (m mountSpec) engineMount(source string) mount.Mount {
	mm := mount.Mount{Target: m.target, Source: source, ReadOnly: m.readOnly}
	switch m.kind {
	case mountBind:
		mm.Type = mount.TypeBind
		if m.propagation != "" || m.nonRecursive || m.readOnlyNonRecursive || m.readOnlyForceRecursive || m.createHostPath {
			mm.BindOptions = &mount.BindOptions{
				Propagation:            mount.Propagation(m.propagation),
				NonRecursive:           m.nonRecursive,
				CreateMountpoint:       m.createHostPath,
				ReadOnlyNonRecursive:   m.readOnlyNonRecursive,
				ReadOnlyForceRecursive: m.readOnlyForceRecursive,
			}
		}
	case mountVolume:
		mm.Type = mount.TypeVolume
		if m.noCopy || m.subpath != "" || len(m.labels) > 0 || m.driver != "" || len(m.driverOpts) > 0 {
			mm.VolumeOptions = &mount.VolumeOptions{NoCopy: m.noCopy, Subpath: m.subpath, Labels: maps.Clone(m.labels)}
			if m.driver != "" || len(m.driverOpts) > 0 {
				mm.VolumeOptions.DriverConfig = &mount.Driver{Name: m.driver, Options: maps.Clone(m.driverOpts)}
			}
		}
	case mountTmpfs:
		mm.Type = mount.TypeTmpfs
		if m.size > 0 || m.mode != 0 || len(m.flags) > 0 {
			mm.TmpfsOptions = &mount.TmpfsOptions{SizeBytes: m.size, Mode: m.mode, Options: slices.Clone(m.flags)}
		}
	case mountImage:
		mm.Type = mount.TypeImage
		if m.subpath != "" {
			mm.ImageOptions = &mount.ImageOptions{Subpath: m.subpath}
		}
	}
	return mm
}

// mountFromEngine reads an Engine or swarm mount back. ok is false for a
// mount type the spec does not model.
func mountFromEngine(mm mount.Mount) (m mountSpec, ok bool) {
	m = mountSpec{source: mm.Source, target: mm.Target, readOnly: mm.ReadOnly}
	switch mm.Type {
	case mount.TypeBind:
		m.kind = mountBind
		if o := mm.BindOptions; o != nil {
			m.propagation = BindPropagation(o.Propagation)
			m.nonRecursive, m.createHostPath = o.NonRecursive, o.CreateMountpoint
			m.readOnlyNonRecursive, m.readOnlyForceRecursive = o.ReadOnlyNonRecursive, o.ReadOnlyForceRecursive
		}
	case mount.TypeVolume:
		m.kind = mountVolume
		if o := mm.VolumeOptions; o != nil {
			m.noCopy, m.subpath, m.labels = o.NoCopy, o.Subpath, maps.Clone(o.Labels)
			if d := o.DriverConfig; d != nil {
				m.driver, m.driverOpts = d.Name, maps.Clone(d.Options)
			}
		}
	case mount.TypeTmpfs:
		m.kind = mountTmpfs
		if o := mm.TmpfsOptions; o != nil {
			m.size, m.mode, m.flags = o.SizeBytes, o.Mode, slices.Clone(o.Options)
		}
	case mount.TypeImage:
		m.kind = mountImage
		if o := mm.ImageOptions; o != nil {
			m.subpath = o.Subpath
		}
	default:
		return mountSpec{}, false
	}
	return m, true
}

// mountFromBindString reads a short-form "source:target[:opts]" Engine bind
// back. Sources that are paths become binds; the rest are named volumes.
func mountFromBindString(bind string) (m mountSpec, ok bool) {
	parts := strings.Split(bind, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return mountSpec{}, false
	}
	m = mountSpec{kind: mountVolume, source: parts[0], target: parts[1]}
	if strings.HasPrefix(m.source, "/") || strings.HasPrefix(m.source, ".") {
		m.kind = mountBind
	}
	if len(parts) == 3 {
		for opt := range strings.SplitSeq(parts[2], ",") {
			switch p := BindPropagation(opt); {
			case opt == "ro":
				m.readOnly = true
			case opt == string(RelabelShared) || opt == string(RelabelPrivate):
				m.relabel = Relabel(opt)
			case opt == "nocopy":
				m.noCopy = true
			case p == PropagateRPrivate || p == PropagatePrivate || p == PropagateRShared ||
				p == PropagateShared || p == PropagateRSlave || p == PropagateSlave:
				m.propagation = p
			}
		}
	}
	return m, true
}

// composeVolume converts the mount for compose-go, resolving a relative bind
// source against workingDir.
func (m mountSpec) composeVolume(workingDir string) (types.ServiceVolumeConfig, []string) {
	var errs []string
	v := types.ServiceVolumeConfig{Type: string(m.kind), Source: m.source, Target: m.target, ReadOnly: m.readOnly}
	switch m.kind {
	case mountBind:
		v.Source = absFrom(workingDir, m.source)
		v.Bind = &types.ServiceVolumeBind{
			CreateHostPath: true,
			SELinux:        string(m.relabel),
			Propagation:    string(m.propagation),
		}
		switch {
		case m.nonRecursive:
			v.Bind.Recursive = "disabled"
		case m.readOnlyNonRecursive:
			v.Bind.Recursive = "writable"
		case m.readOnlyForceRecursive:
			v.Bind.Recursive = "readonly"
		}
		if m.relabel != "" && m.propagation != "" {
			// Compose switches to the Mount API for propagation and
			// would drop the relabel without a word.
			errs = append(errs, fmt.Sprintf("bind %q: Compose cannot combine Relabel with Propagation", m.target))
		}
	case mountVolume:
		if m.noCopy || m.subpath != "" || len(m.labels) > 0 {
			v.Volume = &types.ServiceVolumeVolume{NoCopy: m.noCopy, Subpath: m.subpath, Labels: types.Mapping(maps.Clone(m.labels))}
		}
		if m.relabel != "" {
			v.Bind = &types.ServiceVolumeBind{SELinux: string(m.relabel), CreateHostPath: true}
			if m.noCopy {
				errs = append(errs, fmt.Sprintf("volume %q: Compose cannot combine Relabel with NoCopy", m.target))
			}
		}
		if m.driver != "" || len(m.driverOpts) > 0 {
			errs = append(errs, fmt.Sprintf("volume %q: Driver is Engine only; configure it with Project.NamedVolume", m.target))
		}
	case mountTmpfs:
		if m.size > 0 || m.mode != 0 {
			v.Tmpfs = &types.ServiceVolumeTmpfs{Size: types.UnitBytes(m.size), Mode: uint32(m.mode)}
		}
		if len(m.flags) > 0 {
			errs = append(errs, fmt.Sprintf("tmpfs %q: Flag and Option are Engine only", m.target))
		}
	case mountImage:
		if m.subpath != "" {
			v.Image = &types.ServiceVolumeImage{SubPath: m.subpath}
		}
	}
	return v, errs
}

// mountFromCompose reads a compose-go volume back. ok is false for a volume
// the spec does not model, such as an anonymous volume.
func mountFromCompose(v types.ServiceVolumeConfig) (m mountSpec, ok bool) {
	m = mountSpec{source: v.Source, target: v.Target, readOnly: v.ReadOnly}
	if b := v.Bind; b != nil {
		m.relabel = Relabel(b.SELinux)
	}
	switch v.Type {
	case types.VolumeTypeBind:
		m.kind = mountBind
		if b := v.Bind; b != nil {
			m.propagation = BindPropagation(b.Propagation)
			switch b.Recursive {
			case "disabled":
				m.nonRecursive = true
			case "writable":
				m.readOnlyNonRecursive = true
			case "readonly":
				m.readOnlyForceRecursive = true
			}
		}
	case types.VolumeTypeVolume:
		if v.Source == "" {
			return mountSpec{}, false // anonymous volume: nothing to name
		}
		m.kind = mountVolume
		if o := v.Volume; o != nil {
			m.noCopy, m.subpath, m.labels = o.NoCopy, o.Subpath, maps.Clone(map[string]string(o.Labels))
		}
	case types.VolumeTypeImage:
		m.kind = mountImage
		if o := v.Image; o != nil {
			m.subpath = o.SubPath
		}
	default:
		return mountSpec{}, false
	}
	return m, true
}

// formatTmpfsOptions renders a tmpfs size and mode as Engine tmpfs options.
func formatTmpfsOptions(size int64, mode uint32) string {
	var opts []string
	if size > 0 {
		opts = append(opts, "size="+strconv.FormatInt(size, 10))
	}
	if mode != 0 {
		opts = append(opts, "mode="+strconv.FormatUint(uint64(mode), 8))
	}
	return strings.Join(opts, ",")
}
