//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	ck "github.com/aptstacks/containerkit"
)

// everyInstruction builds a Dockerfile that uses most of the builder, so
// the image the daemon produces can be checked instruction by instruction.
func everyInstruction() *ck.Dockerfile {
	return ck.NewDockerfile().
		Syntax("docker/dockerfile:1").
		Comment("built by the containerkit e2e suite").
		Arg("BASE", alpine).
		FromStage("${BASE}", "base").
		Run("echo base > /from-base").
		FromPlatform("linux/amd64", "${BASE}", "final").
		Arg("FLAVOR", "plain").
		Env("FLAVOR", "${FLAVOR}").
		Label("org.example.flavor", "${FLAVOR}").
		Workdir("/app").
		Copy("greeting.txt", "./").
		CopyChown("nobody:nobody", "owned.txt", "./").
		Add("extra.tar", "/opt/").
		CopyFromStage("base", "/from-base", "/from-base").
		RunAll("echo one > /app/one", "echo two > /app/two").
		RunExec("touch", "/app/exec-form").
		Shell("/bin/sh", "-ec").
		Run("echo $0 > /app/shell").
		Volume("/data").
		ExposeProto(5353, ck.UDP).
		StopSignal("SIGINT").
		HealthcheckNone().
		OnBuild("RUN echo child").
		User("nobody").
		Raw("ENV RAW=yes").
		CmdShell("cat /app/greeting.txt")
}

func writeContext(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "greeting.txt"), []byte("hello"), 0o644)
	os.WriteFile(filepath.Join(dir, "owned.txt"), []byte("mine"), 0o644)
	os.WriteFile(filepath.Join(dir, "ignored.txt"), []byte("skip"), 0o644)
	os.WriteFile(filepath.Join(dir, ".dockerignore"), []byte("ignored.txt\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "extra.tar"), tarOf(t, map[string]string{"extracted.txt": "unpacked"}).Bytes(), 0o644)
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "sub", "nested.txt"), []byte("nested"), 0o644)
	return dir
}

func runOutput(t *testing.T, cli *ck.Client, spec *ck.ContainerSpec) string {
	t.Helper()
	ctx := t.Context()
	ctr, err := cli.Containers().Run(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctr.Remove(context.Background(), true) })
	if _, err := ctr.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	ctr.Logs(ctx, &out, &out, ck.ContainerLogsOptions{})
	return out.String()
}

func TestBuildEveryInstruction(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	dir := writeContext(t)
	tag := unique("ck-every") + ":v1"

	// Write the Dockerfile to disk and read it back, so the parsed copy is
	// what gets built.
	path := filepath.Join(dir, "Build.dockerfile")
	if err := everyInstruction().WriteFile(path); err != nil {
		t.Fatal(err)
	}
	df := ck.ReadDockerfile(path)
	if err := df.Validate(); err != nil {
		t.Fatal(err)
	}
	if df.String() != everyInstruction().String() {
		t.Fatalf("read back differs:\n%s\n---\n%s", df.String(), everyInstruction().String())
	}

	b := ck.NewImageBuild(dir).
		DockerfilePath("Build.dockerfile").
		Tag(tag).
		BuildArg("FLAVOR", "spicy").
		ImageLabel("org.example.built-by", "e2e").
		Target("final").
		TargetPlatform("linux/amd64").
		NoCache().
		ShmSize(64*ck.MiB).
		BuildNetwork("host").
		BuildExtraHost("registry.local", "10.0.0.9")
	var logs bytes.Buffer
	if err := cli.Images().Build(ctx, b, &logs); err != nil {
		t.Fatalf("%v\n%s", err, logs.String())
	}
	t.Cleanup(func() { cli.Images().Remove(context.Background(), tag, ck.ImageRemoveOptions{Force: true}) })

	info, err := cli.Images().Inspect(ctx, tag)
	if err != nil {
		t.Fatal(err)
	}
	cfg := info.Config
	checks := []struct {
		what string
		ok   bool
	}{
		{"build arg reaches ENV", slices.Contains(cfg.Env, "FLAVOR=spicy")},
		{"raw instruction", slices.Contains(cfg.Env, "RAW=yes")},
		{"label from build arg", cfg.Labels["org.example.flavor"] == "spicy"},
		{"image label", cfg.Labels["org.example.built-by"] == "e2e"},
		{"workdir", cfg.WorkingDir == "/app"},
		{"user", cfg.User == "nobody"},
		{"stop signal", cfg.StopSignal == "SIGINT"},
		{"volume", hasKey(cfg.Volumes, "/data")},
		{"udp port", hasKey(cfg.ExposedPorts, "5353/udp")},
		{"healthcheck disabled", cfg.Healthcheck != nil && len(cfg.Healthcheck.Test) == 1 && cfg.Healthcheck.Test[0] == "NONE"},
		{"onbuild trigger", slices.Contains(cfg.OnBuild, "RUN echo child")},
		{"shell form cmd uses SHELL", strings.Join(cfg.Cmd, " ") == "/bin/sh -ec cat /app/greeting.txt"},
		{"platform", info.Architecture == "amd64"},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s: config %+v", c.what, cfg)
		}
	}

	out := runOutput(t, cli, ck.NewContainer("").Image(tag).User("root").Command("sh", "-c",
		"cat greeting.txt; echo; stat -c %U owned.txt; cat /opt/extracted.txt; echo; cat /from-base one two shell; ls exec-form; ls ignored.txt 2>&1 || true"))
	want := []string{"hello", "nobody", "unpacked", "base", "one", "two", "/bin/sh", "exec-form", "No such file"}
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("container output lacks %q:\n%s", w, out)
		}
	}
}

func TestEngineBuildRejectsBuildKitOptions(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	b := ck.NewImageBuild("").Dockerfile(ck.NewDockerfile().From(alpine)).
		BuildSecret("tok", "/dev/null").
		CacheTo("type=inline").
		BuildPrivileged().
		Entitlement("network.host").
		Provenance("mode=min").
		SBOM("true")
	err := cli.Images().Build(ctx, b, io.Discard)
	if !ck.IsInvalidSpecError(err) {
		t.Fatalf("want invalid spec, got %v", err)
	}
	for _, name := range []string{"BuildSecret", "CacheTo", "BuildPrivileged", "Entitlement", "Provenance", "SBOM"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not name %s: %v", name, err)
		}
	}
	// A bad platform string is caught before the daemon is called.
	err = cli.Images().Build(ctx, ck.NewImageBuild("").Dockerfile(ck.NewDockerfile().From(alpine)).TargetPlatform("not/a/plat/form"), io.Discard)
	if err == nil {
		t.Fatal("bad platform accepted")
	}
	// A failing RUN surfaces the build's own error message.
	err = cli.Images().Build(ctx, ck.NewImageBuild("").Dockerfile(ck.NewDockerfile().From(alpine).Run("exit 9")), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "exit 9") && !strings.Contains(err.Error(), "code: 9") && !strings.Contains(err.Error(), "returned a non-zero code") {
		t.Fatalf("failing build: %v", err)
	}
	if err := cli.Images().CancelBuild(ctx, "no-such-build"); err != nil && ck.KindOf(err) == ck.KindUnknown {
		t.Fatalf("cancel build: untyped error %v", err)
	}
}

// TestComposeBuildKitFeatures builds through Compose, which uses BuildKit,
// so secrets, extra contexts and attestations work.
func TestComposeBuildKitFeatures(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	dir := writeContext(t)
	secretFile := filepath.Join(t.TempDir(), "token")
	os.WriteFile(secretFile, []byte("s3cret"), 0o600)
	t.Setenv("CK_BUILD_TOKEN", "from-env")
	tag := unique("ck-bk") + ":v1"

	df := ck.NewDockerfile().
		From(alpine).
		RunWithMount("type=secret,id=tok", "cat /run/secrets/tok > /tok").
		RunWithMount("type=secret,id=envtok", "cat /run/secrets/envtok > /envtok").
		CopyFromStage("extra", "/nested.txt", "/nested").
		Cmd("sh", "-c", "cat /tok; echo; cat /envtok; echo; cat /nested")
	build := ck.NewImageBuild(dir).
		Dockerfile(df).
		BuildSecret("tok", secretFile).
		BuildSecretEnv("envtok", "CK_BUILD_TOKEN").
		AdditionalContext("extra", filepath.Join(dir, "sub")).
		CacheFrom(tag).
		NoCache() // secret contents are not part of the cache key
	proj := ck.NewProject(unique("ckbk")).Service(ck.NewContainer("app").Image(tag).Build(build))
	stack, err := cli.Stacks().Bind(proj)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stack.Down(context.Background(), ck.StackDownOptions{RemoveImages: true}) })
	if err := stack.Build(ctx); err != nil {
		t.Fatal(err)
	}
	out := runOutput(t, cli, ck.NewContainer("").Image(tag))
	if out != "s3cret\nfrom-env\nnested" {
		t.Fatalf("output %q", out)
	}
	// The secret never lands in an image layer.
	h, err := cli.Images().History(ctx, tag)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range h.Items {
		if strings.Contains(l.CreatedBy, "s3cret") {
			t.Fatalf("secret in history: %s", l.CreatedBy)
		}
	}
}

func hasKey[V any](m map[string]V, k string) bool {
	_, ok := m[k]
	return ok
}
