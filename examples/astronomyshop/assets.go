package main

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// The collector, flagd, Postgres, Jaeger, Prometheus and Grafana configs are
// compiled into the binary, so the example runs from anywhere with no
// checkout of the OpenTelemetry demo.
//
//go:embed all:assets
var assets embed.FS

// writeAssets copies the embedded configs to dir, replacing older copies, and
// returns a function that gives the host path of one of them.
//
// Files are world-readable and directories world-writable because the
// containers run as many different users, and flagd-ui writes feature-flag
// changes back to the flagd directory.
func writeAssets(dir string) (func(rel string) string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	root, err := fs.Sub(assets, "assets")
	if err != nil {
		return nil, err
	}
	err = fs.WalkDir(root, ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		dest := filepath.Join(dir, filepath.FromSlash(rel))
		if d.IsDir() {
			if err := os.MkdirAll(dest, 0o777); err != nil {
				return err
			}
			return os.Chmod(dest, 0o777) // MkdirAll is subject to the umask
		}
		data, err := fs.ReadFile(root, rel)
		if err != nil {
			return err
		}
		if err := os.WriteFile(dest, data, 0o666); err != nil {
			return err
		}
		return os.Chmod(dest, 0o666)
	})
	if err != nil {
		return nil, fmt.Errorf("write configs to %s: %w", dir, err)
	}
	return func(rel string) string { return filepath.Join(dir, filepath.FromSlash(rel)) }, nil
}
