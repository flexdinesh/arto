// Package releaseartifact defines and verifies Arto release archives.
package releaseartifact

import (
	"encoding/hex"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	ManifestName = "arto-release.json"
	ChecksumName = "checksums.txt"
	noticeName   = "THIRD-PARTY-NOTICES.txt"
	ArchiveLimit = 192 << 20
	memberLimit  = 128 << 20
	macosMajor   = 13
)

var (
	semver = regexp.MustCompile(`^(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})$`)
	sha    = regexp.MustCompile("^[0-9a-f]{40}$")
)

type Manifest struct {
	Schema    int        `json:"schema"`
	Name      string     `json:"name"`
	Version   string     `json:"version"`
	Commit    string     `json:"commit"`
	Date      string     `json:"date"`
	Identity  string     `json:"identity"`
	Channel   string     `json:"channel"`
	Protocol  int        `json:"protocol"`
	Targets   string     `json:"targets"`
	Desktop   Desktop    `json:"desktop"`
	Artifacts []Artifact `json:"artifacts"`
}

type Desktop struct {
	Name          string   `json:"name"`
	AppID         string   `json:"appId"`
	Scheme        string   `json:"scheme"`
	SystemdUnit   string   `json:"systemdUnit"`
	LaunchdLabel  string   `json:"launchdLabel"`
	MacOSMinimum  string   `json:"macosMinimum"`
	LinuxRequires []string `json:"linuxRequires"`
}

type Artifact struct {
	Name   string      `json:"name"`
	Kind   string      `json:"kind"`
	Format string      `json:"format"`
	OS     string      `json:"os"`
	Arch   string      `json:"arch"`
	Size   int64       `json:"size"`
	SHA256 string      `json:"sha256"`
	CLI    Executable  `json:"cli"`
	Shell  *Executable `json:"shell,omitempty"`
}

type Executable struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type Target struct{ OS, Arch string }

func (t Target) String() string { return t.OS + "-" + t.Arch }

func (t Target) Architectures() []string {
	if t.Arch == "universal" {
		return []string{darwinArches[0], darwinArches[1]}
	}
	return []string{t.Arch}
}

// ValidStableVersion reports whether version is a canonical stable X.Y.Z.
func ValidStableVersion(version string) bool { return semver.MatchString(version) }

// StableArchiveName returns the canonical stable archive name for a host.
func StableArchiveName(version, kind, goos, goarch string) (string, error) {
	if !ValidStableVersion(version) {
		return "", fmt.Errorf("invalid stable version %q", version)
	}
	t, err := hostTarget(kind, goos, goarch)
	if err != nil {
		return "", err
	}
	m := Manifest{Identity: "arto", Version: version}
	m.Desktop = m.Platform()
	return m.asset(kind, t).Name, nil
}

// Select returns the archive for a host. Both macOS architectures use the same desktop archive.
func (m Manifest) Select(kind, goos, goarch string) (Artifact, error) {
	t, err := hostTarget(kind, goos, goarch)
	if err != nil {
		return Artifact{}, err
	}
	if err := m.validate(); err != nil {
		return Artifact{}, err
	}
	for _, a := range m.Artifacts {
		if a.Kind == kind && a.OS == t.OS && a.Arch == t.Arch {
			if a.Shell != nil {
				shell := *a.Shell
				a.Shell = &shell
			}
			return a, nil
		}
	}
	return Artifact{}, fmt.Errorf("release has no %s archive for %s", kind, t)
}

func hostTarget(kind, goos, goarch string) (Target, error) {
	if kind != "cli" && kind != "desktop" {
		return Target{}, fmt.Errorf("unsupported release artifact kind %q", kind)
	}
	if (goos != "linux" && goos != "darwin") || (goarch != "amd64" && goarch != "arm64") {
		return Target{}, fmt.Errorf("unsupported release platform %s/%s", goos, goarch)
	}
	if kind == "desktop" && goos == "darwin" {
		goarch = "universal"
	}
	return Target{OS: goos, Arch: goarch}, nil
}

func (m Manifest) Platform() Desktop {
	id, name := "arto", "Arto"
	if m.Channel == "dev" {
		id, name = "arto-dev", "Arto Dev"
	}
	label := "io.github.flexdinesh." + id
	return Desktop{
		Name: name, AppID: label + ".desktop", Scheme: id, SystemdUnit: id + ".service", LaunchdLabel: label,
		MacOSMinimum: fmt.Sprintf("%d.0", macosMajor), LinuxRequires: []string{"glibc", "GTK 3", "WebKitGTK 4.1"},
	}
}

func (m Manifest) Inventory() ([]Artifact, error) {
	commit := strings.TrimSuffix(m.Commit, "-dirty")
	_, dateErr := time.Parse(time.RFC3339, m.Date)
	if m.Schema != 1 || m.Name != "arto" || m.Protocol < 1 || !sha.MatchString(commit) || dateErr != nil {
		return nil, fmt.Errorf("invalid manifest schema, product, protocol, commit or date")
	}
	switch m.Channel {
	case "stable":
		if m.Targets != "all" || !ValidStableVersion(m.Version) || commit != m.Commit {
			return nil, fmt.Errorf("stable builds need X.Y.Z, a clean commit and all targets")
		}
	case "dev":
		if m.Version != "0.0.0-dev.g"+commit[:12] {
			return nil, fmt.Errorf("dev version must identify the source commit")
		}
	default:
		return nil, fmt.Errorf("unsupported channel %q", m.Channel)
	}

	var entries []Artifact
	switch m.Targets {
	case "all", "darwin", "linux-amd64", "linux-arm64":
	default:
		return nil, fmt.Errorf("unsupported target inventory %q", m.Targets)
	}
	for _, t := range []Target{{"linux", "amd64"}, {"linux", "arm64"}} {
		if m.Targets == "all" || m.Targets == t.String() {
			entries = append(entries, m.asset("cli", t), m.asset("desktop", t))
		}
	}
	if m.Targets == "all" || m.Targets == "darwin" {
		entries = append(entries, m.asset("cli", Target{"darwin", "amd64"}), m.asset("cli", Target{"darwin", "arm64"}), m.asset("desktop", Target{"darwin", "universal"}))
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries, nil
}

func (m Manifest) validate() error {
	if !reflect.DeepEqual(m.Desktop, m.Platform()) || m.Identity != m.Desktop.Scheme {
		return fmt.Errorf("unexpected manifest desktop identity")
	}
	inventory, err := m.Inventory()
	if err != nil {
		return err
	}
	if len(inventory) != len(m.Artifacts) {
		return fmt.Errorf("manifest does not match the %s inventory", m.Targets)
	}
	for i, expected := range inventory {
		a := m.Artifacts[i]
		if a.Name != expected.Name || a.OS != expected.OS || a.Arch != expected.Arch ||
			a.Kind != expected.Kind || a.Format != expected.Format || a.Size < 1 || a.Size > ArchiveLimit ||
			!validHash(a.SHA256) || !executableMatches(&a.CLI, &expected.CLI) ||
			!executableMatches(a.Shell, expected.Shell) {
			return fmt.Errorf("invalid inventory entry for %s", expected.Name)
		}
	}
	return nil
}

func executableMatches(got, want *Executable) bool {
	if want == nil {
		return got == nil
	}
	return got != nil && got.Path == want.Path && validHash(got.SHA256)
}

func (m Manifest) asset(kind string, t Target) Artifact {
	slug := m.Identity
	if kind == "desktop" {
		slug += "-desktop"
	}
	prefix := slug + "-" + m.Version + "-" + t.String()
	a := Artifact{Name: prefix + ".tar.gz", Format: "tar.gz", Kind: kind, OS: t.OS, Arch: t.Arch}
	switch {
	case kind == "cli":
		a.CLI.Path = prefix + "/" + m.Identity
	case t.OS == "darwin":
		base := m.Desktop.Name + ".app/Contents/"
		a.Shell = &Executable{Path: base + "MacOS/" + slug}
		a.CLI.Path = base + "Resources/bin/" + m.Identity
	default:
		a.Shell = &Executable{Path: prefix + "/" + slug}
		a.CLI.Path = prefix + "/bin/" + m.Identity
	}
	return a
}

func (m Manifest) Stamp(kind string, t Target) string {
	return fmt.Sprintf("arto-release/1/%s/%s/%s/%s/%d/%s/%s", m.Identity, m.Channel, m.Version, m.Commit, m.Protocol, kind, t)
}

func validHash(hash string) bool {
	_, err := hex.DecodeString(hash)
	return len(hash) == 64 && strings.ToLower(hash) == hash && err == nil
}

func WriteChecksums(w io.Writer, entries []Artifact) error {
	for _, a := range entries {
		if _, err := fmt.Fprintf(w, "%s  %s\n", a.SHA256, a.Name); err != nil {
			return err
		}
	}
	return nil
}
