package containerkit

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Dockerfile builds Dockerfile text one instruction per method. Pass it to
// [ImageBuild.Dockerfile] to build it on the Engine or through Compose, or
// read it with [Dockerfile.String].
//
// Exec-form instructions (Cmd, Entrypoint, RunExec, Shell) are written as
// JSON arrays, so arguments never need shell quoting. Errors collect on the
// builder; [Dockerfile.Validate] reports them.
type Dockerfile struct {
	syntax string
	lines  []string
	stages map[string]bool
	from   bool
	errs   errList
}

// NewDockerfile starts an empty Dockerfile.
func NewDockerfile() *Dockerfile {
	return &Dockerfile{stages: map[string]bool{}}
}

// ParseDockerfile wraps existing Dockerfile text so it can be passed to
// [ImageBuild.Dockerfile] or extended with more instructions.
func ParseDockerfile(text string) *Dockerfile {
	d := NewDockerfile()
	if strings.TrimSpace(text) == "" {
		d.errs.add("ParseDockerfile: text is empty")
		return d
	}
	d.lines = append(d.lines, strings.TrimRight(text, "\n"))
	d.from = true
	return d
}

// ReadDockerfile reads a Dockerfile from disk. A read error is reported by
// [Dockerfile.Validate].
func ReadDockerfile(path string) *Dockerfile {
	data, err := os.ReadFile(path)
	if err != nil {
		d := NewDockerfile()
		d.errs.add("ReadDockerfile: %v", err)
		return d
	}
	return ParseDockerfile(string(data))
}

// Syntax sets the "# syntax=" parser directive, such as
// "docker/dockerfile:1". It is always written first.
func (d *Dockerfile) Syntax(frontend string) *Dockerfile {
	d.syntax = frontend
	return d
}

// From starts a build stage from image.
func (d *Dockerfile) From(image string) *Dockerfile {
	return d.addFrom("", image, "")
}

// FromStage starts a named build stage from image, so later
// [Dockerfile.CopyFromStage] calls can refer to it as stage.
func (d *Dockerfile) FromStage(image, stage string) *Dockerfile {
	return d.addFrom("", image, stage)
}

// FromPlatform starts a build stage from image for one platform, such as
// "linux/amd64" or "$BUILDPLATFORM". stage may be empty.
func (d *Dockerfile) FromPlatform(platform, image, stage string) *Dockerfile {
	return d.addFrom(platform, image, stage)
}

func (d *Dockerfile) addFrom(platform, image, stage string) *Dockerfile {
	if strings.TrimSpace(image) == "" {
		d.errs.add("FROM: image is empty")
		return d
	}
	line := "FROM "
	if platform != "" {
		line += "--platform=" + platform + " "
	}
	line += image
	if stage != "" {
		if d.stages[stage] {
			d.errs.add("FROM: stage %q is defined twice", stage)
		}
		d.stages[stage] = true
		line += " AS " + stage
	}
	d.from = true
	return d.emit(line)
}

// Arg declares a build argument. defaultValue may be empty for none.
func (d *Dockerfile) Arg(name, defaultValue string) *Dockerfile {
	if name == "" {
		d.errs.add("ARG: name is empty")
		return d
	}
	if defaultValue == "" {
		return d.emit("ARG " + name)
	}
	return d.emit("ARG " + name + "=" + quote(defaultValue))
}

// Env sets an environment variable in the image.
func (d *Dockerfile) Env(key, value string) *Dockerfile {
	if key == "" {
		d.errs.add("ENV: key is empty")
		return d
	}
	return d.emit("ENV " + key + "=" + quote(value))
}

// Label sets image metadata.
func (d *Dockerfile) Label(key, value string) *Dockerfile {
	if key == "" {
		d.errs.add("LABEL: key is empty")
		return d
	}
	return d.emit("LABEL " + quote(key) + "=" + quote(value))
}

// Workdir sets the working directory for later instructions and the image.
func (d *Dockerfile) Workdir(dir string) *Dockerfile {
	return d.emit("WORKDIR " + dir)
}

// User sets the user later instructions and the container run as.
func (d *Dockerfile) User(user string) *Dockerfile {
	return d.emit("USER " + user)
}

// Run runs a shell command in a new layer.
func (d *Dockerfile) Run(command string) *Dockerfile {
	if strings.TrimSpace(command) == "" {
		d.errs.add("RUN: command is empty")
		return d
	}
	return d.emit("RUN " + command)
}

// RunAll joins commands with "&&" into one layer, one command per line.
func (d *Dockerfile) RunAll(commands ...string) *Dockerfile {
	if len(commands) == 0 {
		d.errs.add("RUN: no commands")
		return d
	}
	return d.emit("RUN " + strings.Join(commands, " \\\n    && "))
}

// RunExec runs an exec-form command (no shell) in a new layer.
func (d *Dockerfile) RunExec(args ...string) *Dockerfile {
	return d.exec("RUN", args)
}

// RunWithMount runs a shell command with a BuildKit --mount flag, such as
// "type=cache,target=/root/.cache/go-build".
func (d *Dockerfile) RunWithMount(mount, command string) *Dockerfile {
	if mount == "" || strings.TrimSpace(command) == "" {
		d.errs.add("RUN --mount: mount and command are required")
		return d
	}
	return d.emit("RUN --mount=" + mount + " " + command)
}

// Copy copies src from the build context to dest.
func (d *Dockerfile) Copy(src, dest string) *Dockerfile {
	return d.addCopy("COPY", "", "", src, dest)
}

// CopyChown copies src to dest and sets its owner, such as "app:app".
func (d *Dockerfile) CopyChown(owner, src, dest string) *Dockerfile {
	return d.addCopy("COPY", "--chown="+owner, "", src, dest)
}

// CopyFromStage copies src out of an earlier stage, or out of an image, to
// dest.
func (d *Dockerfile) CopyFromStage(stage, src, dest string) *Dockerfile {
	if stage == "" {
		d.errs.add("COPY --from: stage is empty")
		return d
	}
	return d.addCopy("COPY", "", "--from="+stage, src, dest)
}

// Add copies src, which may be a URL or a local archive to extract, to dest.
func (d *Dockerfile) Add(src, dest string) *Dockerfile {
	return d.addCopy("ADD", "", "", src, dest)
}

func (d *Dockerfile) addCopy(instr, chown, from, src, dest string) *Dockerfile {
	if src == "" || dest == "" {
		d.errs.add("%s: src and dest are required", instr)
		return d
	}
	parts := []string{instr}
	for _, f := range []string{from, chown} {
		if f != "" {
			parts = append(parts, f)
		}
	}
	if strings.ContainsAny(src+dest, " \t") {
		b, _ := json.Marshal([]string{src, dest})
		parts = append(parts, string(b))
	} else {
		parts = append(parts, src, dest)
	}
	return d.emit(strings.Join(parts, " "))
}

// Expose documents that the image listens on port/tcp.
func (d *Dockerfile) Expose(port uint16) *Dockerfile {
	return d.ExposeProto(port, TCP)
}

// ExposeProto documents that the image listens on port with proto.
func (d *Dockerfile) ExposeProto(port uint16, proto Protocol) *Dockerfile {
	if port == 0 || !validProto(proto) {
		d.errs.add("EXPOSE: invalid port %d/%s", port, proto)
		return d
	}
	return d.emit("EXPOSE " + strconv.Itoa(int(port)) + "/" + string(proto))
}

// Volume declares mount points in the image.
func (d *Dockerfile) Volume(paths ...string) *Dockerfile {
	return d.exec("VOLUME", paths)
}

// Entrypoint sets the exec-form ENTRYPOINT.
func (d *Dockerfile) Entrypoint(args ...string) *Dockerfile {
	return d.exec("ENTRYPOINT", args)
}

// Cmd sets the exec-form CMD.
func (d *Dockerfile) Cmd(args ...string) *Dockerfile {
	return d.exec("CMD", args)
}

// CmdShell sets CMD in shell form.
func (d *Dockerfile) CmdShell(command string) *Dockerfile {
	return d.emit("CMD " + command)
}

// Shell sets the shell used by later shell-form instructions.
func (d *Dockerfile) Shell(args ...string) *Dockerfile {
	return d.exec("SHELL", args)
}

// StopSignal sets the signal that stops the container, such as "SIGTERM".
func (d *Dockerfile) StopSignal(signal string) *Dockerfile {
	return d.emit("STOPSIGNAL " + signal)
}

// Healthcheck sets the image health probe.
func (d *Dockerfile) Healthcheck(h HealthCheck) *Dockerfile {
	if _, err := h.test(); err != nil {
		d.errs = append(d.errs, err)
		return d
	}
	var flags []string
	for _, f := range []struct {
		name string
		v    time.Duration
	}{{"interval", h.Interval}, {"timeout", h.Timeout}, {"start-period", h.StartPeriod}, {"start-interval", h.StartInterval}} {
		if f.v > 0 {
			flags = append(flags, "--"+f.name+"="+f.v.String())
		}
	}
	if h.Retries > 0 {
		flags = append(flags, "--retries="+strconv.Itoa(h.Retries))
	}
	cmd := "CMD " + h.Shell
	if len(h.Cmd) > 0 {
		b, _ := json.Marshal(h.Cmd)
		cmd = "CMD " + string(b)
	}
	return d.emit(strings.TrimSpace("HEALTHCHECK " + strings.Join(flags, " ") + " " + cmd))
}

// HealthcheckNone disables any health probe inherited from the base image.
func (d *Dockerfile) HealthcheckNone() *Dockerfile {
	return d.emit("HEALTHCHECK NONE")
}

// OnBuild adds a trigger instruction run when the image is used as a base,
// such as OnBuild("RUN make").
func (d *Dockerfile) OnBuild(instruction string) *Dockerfile {
	return d.emit("ONBUILD " + instruction)
}

// Comment writes a "# text" line.
func (d *Dockerfile) Comment(text string) *Dockerfile {
	d.lines = append(d.lines, "# "+strings.ReplaceAll(text, "\n", "\n# "))
	return d
}

// Raw writes one instruction verbatim, for syntax this builder does not
// cover.
func (d *Dockerfile) Raw(instruction string) *Dockerfile {
	return d.emit(instruction)
}

// Validate reports every error collected while building, plus a missing
// FROM. Errors wrap [ErrInvalidSpec].
func (d *Dockerfile) Validate() error {
	errs := append(errList(nil), d.errs...)
	if !d.from {
		errs.add("no FROM instruction")
	}
	return errs.join("dockerfile")
}

// String returns the Dockerfile text.
func (d *Dockerfile) String() string {
	var b strings.Builder
	if d.syntax != "" {
		fmt.Fprintf(&b, "# syntax=%s\n", d.syntax)
	}
	for _, l := range d.lines {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return b.String()
}

// WriteFile validates, then writes the Dockerfile to path.
func (d *Dockerfile) WriteFile(path string) error {
	if err := d.Validate(); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(d.String()), 0o644)
}

func (d *Dockerfile) emit(line string) *Dockerfile {
	if !d.from && !strings.HasPrefix(line, "FROM ") && !strings.HasPrefix(line, "ARG ") {
		d.errs.add("%s: must come after FROM", strings.SplitN(line, " ", 2)[0])
	}
	d.lines = append(d.lines, line)
	return d
}

func (d *Dockerfile) exec(instr string, args []string) *Dockerfile {
	if len(args) == 0 {
		d.errs.add("%s: no arguments", instr)
		return d
	}
	b, _ := json.Marshal(args)
	return d.emit(instr + " " + string(b))
}

// quote wraps a value in double quotes when it has characters the
// Dockerfile parser would split on.
func quote(v string) string {
	if v != "" && !strings.ContainsAny(v, " \t\"'\\$=") {
		return v
	}
	return strconv.Quote(v)
}
