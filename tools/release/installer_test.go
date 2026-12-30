package main

import (
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/flexdinesh/arto/internal/localservice"
	"github.com/flexdinesh/arto/internal/releaseartifact"
)

var installerFixtures = flag.String("installer-fixtures", "", "write native Linux installer acceptance fixtures under this directory")

func TestBuildInstallerFixtures(t *testing.T) {
	if *installerFixtures == "" {
		t.Skip("invoked by installer validation")
	}
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Fatalf("installer fixtures require linux/amd64 or linux/arm64, got %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	t.Chdir("../..")
	if err := os.MkdirAll(*installerFixtures, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"0.0.0", "0.0.1"} {
		t.Run(version, func(t *testing.T) {
			buildInstallerFixture(t, filepath.Join(*installerFixtures, version), version)
		})
	}
}

func buildInstallerFixture(t *testing.T, dir, version string) {
	t.Helper()
	m := releaseartifact.Manifest{
		Schema: 1, Name: "arto", Version: version, Channel: "stable", Targets: "all",
		Commit: "0123456789abcdef0123456789abcdef01234567", Date: "2026-01-01T00:00:00Z",
		Protocol: localservice.Protocol,
	}
	m.Desktop = m.Platform()
	m.Identity = m.Desktop.Scheme
	entries, err := m.Inventory()
	if err != nil {
		t.Fatal(err)
	}
	var native []releaseartifact.Artifact
	var nativeIndices []int
	for i, entry := range entries {
		if entry.OS == runtime.GOOS && entry.Arch == runtime.GOARCH {
			native = append(native, entry)
			nativeIndices = append(nativeIndices, i)
			continue
		}
		// Stable manifests must describe every target. Only the installer host's
		// archives are present, as with the selected downloads from a release.
		digest := releaseartifact.Hash([]byte("unbuilt installer fixture: " + entry.Name))
		entry.Size, entry.SHA256, entry.CLI.SHA256 = 1, digest, digest
		if entry.Shell != nil {
			entry.Shell.SHA256 = digest
		}
		entries[i] = entry
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := buildArchives(dir, m, native); err != nil {
		t.Fatal(err)
	}
	for i, index := range nativeIndices {
		entries[index] = native[i]
	}
	m.Artifacts = entries
	if err := writeInventory(dir, m); err != nil {
		t.Fatal(err)
	}
}
