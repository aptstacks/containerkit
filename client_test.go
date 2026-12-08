package containerkit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// writeContext adds a docker CLI context named name whose endpoint is host
// to the config directory dir, in the CLI's on-disk layout.
func writeContext(t *testing.T, dir, name, host string) {
	t.Helper()
	sum := sha256.Sum256([]byte(name))
	meta := filepath.Join(dir, "contexts", "meta", hex.EncodeToString(sum[:]))
	if err := os.MkdirAll(meta, 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{
		"Name":      name,
		"Metadata":  map[string]any{},
		"Endpoints": map[string]any{"docker": map[string]any{"Host": host, "SkipTLSVerify": false}},
	})
	if err := os.WriteFile(filepath.Join(meta, "meta.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

var (
	configOnce sync.Once
	configDir  string
)

// dockerConfig points the process at a docker config directory holding two
// contexts, with current as the current context. The docker CLI reads
// DOCKER_CONFIG once per process, so every test shares one directory.
func dockerConfig(t *testing.T, current string) string {
	t.Helper()
	configOnce.Do(func() {
		dir, err := os.MkdirTemp("", "ck-docker-config")
		if err != nil {
			t.Fatal(err)
		}
		writeContext(t, dir, "desktop-linux", "unix:///Users/me/.docker/run/docker.sock")
		writeContext(t, dir, "remote", "tcp://10.1.2.3:2375")
		configDir = dir
	})
	dir := configDir
	cfg, _ := json.Marshal(map[string]any{"currentContext": current})
	os.WriteFile(filepath.Join(dir, "config.json"), cfg, 0o644)
	t.Setenv("DOCKER_CONFIG", dir)
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_CONTEXT", "")
	return dir
}

func daemonHost(t *testing.T, d *Dialer) string {
	t.Helper()
	cli, err := d.Connect()
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	return cli.Engine().DaemonHost()
}

func TestConnectFollowsDockerContext(t *testing.T) {
	cases := []struct {
		name, current, envContext, envHost, dialHost, want string
	}{
		{name: "current context from config", current: "desktop-linux", want: "unix:///Users/me/.docker/run/docker.sock"},
		{name: "DOCKER_CONTEXT beats config", current: "desktop-linux", envContext: "remote", want: "tcp://10.1.2.3:2375"},
		{name: "DOCKER_HOST beats contexts", current: "desktop-linux", envContext: "remote", envHost: "tcp://10.9.9.9:2375", want: "tcp://10.9.9.9:2375"},
		{name: "Dialer.Host beats everything", current: "remote", envHost: "tcp://10.9.9.9:2375", dialHost: "unix:///tmp/explicit.sock", want: "unix:///tmp/explicit.sock"},
		{name: "no context uses the default socket", want: "unix:///var/run/docker.sock"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dockerConfig(t, tc.current)
			if tc.envContext != "" {
				t.Setenv("DOCKER_CONTEXT", tc.envContext)
			}
			if tc.envHost != "" {
				t.Setenv("DOCKER_HOST", tc.envHost)
			}
			d := NewDialer()
			if tc.dialHost != "" {
				d.Host(tc.dialHost)
			}
			if got := daemonHost(t, d); got != tc.want {
				t.Fatalf("daemon host = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestConnectUnknownContextIsAnError(t *testing.T) {
	dockerConfig(t, "desktop-linux")
	t.Setenv("DOCKER_CONTEXT", "does-not-exist")
	_, err := Connect()
	if err == nil || !strings.Contains(err.Error(), "does-not-exist") {
		t.Fatalf("unknown context: %v", err)
	}
}
