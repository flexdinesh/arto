package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/flexdinesh/arto/internal/releaseartifact"
)

func verify(dir string, all, smoke bool) error {
	var scratch string
	var stage func(releaseartifact.Artifact) string
	var native []releaseartifact.Artifact
	if smoke {
		var err error
		scratch, err = smokeDir()
		if err != nil {
			return err
		}
		defer os.RemoveAll(scratch)
		for _, kind := range []string{"cli", "desktop"} {
			if err := os.Mkdir(filepath.Join(scratch, kind), 0o700); err != nil {
				return err
			}
		}
		stage = func(a releaseartifact.Artifact) string {
			if a.OS == runtime.GOOS && (a.Arch == runtime.GOARCH || a.Arch == "universal") {
				native = append(native, a)
				return filepath.Join(scratch, a.Kind)
			}
			return ""
		}
	}
	m, err := releaseartifact.Verify(dir, all, stage)
	if err != nil {
		return err
	}
	fmt.Printf("verified %d %s archives for %s %s (%s)\n", len(m.Artifacts), m.Targets, m.Identity, m.Version, m.Commit)
	if smoke {
		if len(native) != 2 {
			return fmt.Errorf("manifest has no native desktop and headless pair for %s/%s", runtime.GOOS, runtime.GOARCH)
		}
		for _, entry := range native {
			if err := runSmoke(scratch, entry, m); err != nil {
				return fmt.Errorf("%s: %w", entry.Name, err)
			}
		}
		fmt.Printf("native smoke passed on %s/%s\n", runtime.GOOS, runtime.GOARCH)
	}
	return nil
}
