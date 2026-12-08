package main

import (
	"os"
	"testing"
)

// Every combination of parts must produce a valid project whose bind mounts
// all point at files the embedded assets provide.
func TestBuildProject(t *testing.T) {
	cfg, err := writeAssets(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for flag, services := range map[string]int{
		"":                    19,
		"observability":       22,
		"kafka":               22,
		"kafka,observability": 25,
	} {
		parts, err := parseParts(flag)
		if err != nil {
			t.Fatal(err)
		}
		proj, err := buildProject(cfg, parts).ComposeProject()
		if err != nil {
			t.Fatalf("-with %q: %v", flag, err)
		}
		if len(proj.Services) != services {
			t.Errorf("-with %q: %d services, want %d", flag, len(proj.Services), services)
		}
		for _, svc := range proj.Services {
			for _, v := range svc.Volumes {
				if v.Type != "bind" {
					continue
				}
				if _, err := os.Stat(v.Source); err != nil {
					t.Errorf("%s mounts a missing file: %v", svc.Name, err)
				}
			}
		}
	}
}

func TestParsePartsRejectsUnknown(t *testing.T) {
	if _, err := parseParts("kafka,nope"); err == nil {
		t.Fatal("want an error for an unknown part")
	}
}
