package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/flexdinesh/arto/internal/localservice"
	"github.com/flexdinesh/arto/internal/releaseartifact"
)

func build(out string, m releaseartifact.Manifest, smoke bool) error {
	m.Name, m.Protocol = "arto", localservice.Protocol
	m.Desktop = m.Platform()
	m.Identity = m.Desktop.Scheme
	entries, err := m.Inventory()
	if err != nil {
		return err
	}
	if _, err := os.Lstat(out); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("release destination must be new: %s", out)
	}
	parent := filepath.Dir(out)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(parent, ".arto-release-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := buildArchives(staging, m, entries); err != nil {
		return err
	}
	m.Artifacts = entries
	if err := writeInventory(staging, m); err != nil {
		return err
	}
	if err := verify(staging, m.Targets == "all", smoke); err != nil {
		return err
	}
	if err := os.Rename(staging, out); err != nil {
		return err
	}
	fmt.Printf("version %s\nout %s\n", m.Version, out)
	return nil
}

// buildArchives writes the supplied archives and updates their inventory entries.
func buildArchives(dir string, m releaseartifact.Manifest, entries []releaseartifact.Artifact) error {
	if css, err := os.Stat("internal/ui/static/css/app.css"); err != nil || !css.Mode().IsRegular() || css.Size() == 0 {
		return fmt.Errorf("missing generated UI CSS; build it before assembling")
	}
	root, err := goCommand("env", "GOROOT").Output()
	if err != nil {
		return fmt.Errorf("locate Go toolchain notices: %w", err)
	}
	goRoot := strings.TrimSpace(string(root))
	work, err := os.MkdirTemp("", "arto-build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	// Build each thin executable once so the bundled and headless copies
	// retain exactly the same bytes, including the linker signatures.
	type buildKey struct {
		kind string
		t    releaseartifact.Target
	}
	built := make(map[buildKey]string)
	notices := make(map[string][]byte)
	for i, a := range entries {
		files := make(map[string]releaseartifact.PayloadFile)
		required := baseNotices(goRoot)
		bundle := func(spec releaseartifact.Executable, kind string) (releaseartifact.Executable, error) {
			t := releaseartifact.Target{OS: a.OS, Arch: a.Arch}
			thin := make(map[string][]byte)
			for _, arch := range t.Architectures() {
				thinTarget := releaseartifact.Target{OS: t.OS, Arch: arch}
				key := buildKey{kind, thinTarget}
				file := built[key]
				if file == "" {
					file = filepath.Join(work, kind+"-"+thinTarget.String())
					fmt.Printf("build %s %s\n", kind, thinTarget)
					if err := compile(file, m, kind, thinTarget); err != nil {
						return releaseartifact.Executable{}, err
					}
					built[key] = file
				}
				data, err := os.ReadFile(file)
				if err != nil {
					return releaseartifact.Executable{}, err
				}
				info, err := releaseartifact.InspectBinary(data, thinTarget, kind, m)
				if err != nil {
					return releaseartifact.Executable{}, fmt.Errorf("%s: %w", file, err)
				}
				addModules(required, info, buildDir(kind))
				thin[arch] = data
			}
			data := thin[t.Arch]
			if t.Arch == "universal" {
				var err error
				data, err = releaseartifact.Universal(thin)
				if err != nil {
					return releaseartifact.Executable{}, err
				}
			}
			files[spec.Path] = releaseartifact.PayloadFile{Data: data, Mode: 0o755}
			spec.SHA256 = releaseartifact.Hash(data)
			return spec, nil
		}

		a.CLI, err = bundle(a.CLI, "cli")
		if err != nil {
			return err
		}
		if a.Shell != nil {
			shell, err := bundle(*a.Shell, "desktop")
			if err != nil {
				return err
			}
			a.Shell = &shell
			name, contents := a.Metadata(m)
			files[name] = releaseartifact.PayloadFile{Data: []byte(contents), Mode: 0o644}
			icon, data, err := a.Icon(m)
			if err != nil {
				return err
			}
			files[icon] = releaseartifact.PayloadFile{Data: data, Mode: 0o644}
		}
		notice, err := makeNotices(required, notices)
		if err != nil {
			return err
		}
		files[a.NoticesPath()] = releaseartifact.PayloadFile{Data: notice, Mode: 0o644}
		file := filepath.Join(dir, a.Name)
		if err := releaseartifact.WriteArchive(file, files); err != nil {
			return err
		}
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		a.Size, a.SHA256, err = releaseartifact.ArchiveDigest(f)
		_ = f.Close()
		if err != nil {
			return err
		}
		entries[i] = a
	}
	return nil
}

func writeInventory(dir string, m releaseartifact.Manifest) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, releaseartifact.ManifestName), append(data, '\n'), 0o644); err != nil {
		return err
	}
	var checksums bytes.Buffer
	if err := releaseartifact.WriteChecksums(&checksums, m.Artifacts); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, releaseartifact.ChecksumName), checksums.Bytes(), 0o644)
}

func goCommand(args ...string) *exec.Cmd {
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), "GOENV=off", "GOFLAGS=", "GOWORK=off", "GOEXPERIMENT=", "GOTOOLCHAIN=local",
		"GODEBUG=", "GOFIPS140=off", "CGO_ENABLED=0")
	return cmd
}

func compile(out string, m releaseartifact.Manifest, kind string, t releaseartifact.Target) error {
	flags := fmt.Sprintf("-s -w -buildid=%s -X main.identity=%s -X main.version=%s -X main.commit=%s",
		m.Stamp(kind, t), m.Identity, m.Version, m.Commit)
	pkg := "./cmd/arto"
	if kind == "desktop" {
		pkg = "."
	}
	cmd := goCommand("build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags", flags, "-o", out, pkg)
	cmd.Dir = buildDir(kind)
	cmd.Env = append(cmd.Env, "GOOS="+t.OS, "GOARCH="+t.Arch, "GOAMD64=v1", "GOARM64=v8.0")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func buildDir(kind string) string {
	if kind == "desktop" {
		return "desktop/app"
	}
	return "."
}

func makeNotices(required map[string]noticeSource, cache map[string][]byte) ([]byte, error) {
	names := make([]string, 0, len(required))
	for name := range required {
		names = append(names, name)
	}
	sort.Strings(names)
	var out bytes.Buffer
	out.WriteString("Arto third-party license and attribution notices\n")
	for _, name := range names {
		data := cache[name]
		if data == nil {
			var err error
			data, err = readNoticeSource(name, required[name])
			if err != nil {
				return nil, err
			}
			cache[name] = data
		}
		fmt.Fprintf(&out, "\n=== %s ===\n", name)
		out.Write(data)
	}
	return out.Bytes(), nil
}

type noticeSource struct {
	path, version string
	module, dir   string
}

func readNoticeSource(name string, source noticeSource) ([]byte, error) {
	if source.version == "" {
		data, err := os.ReadFile(source.path)
		return append(bytes.TrimRight(data, "\n"), '\n'), err
	}
	cmd := goCommand("list", "-m", "-mod=readonly", "-json", source.module)
	cmd.Dir = source.dir
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("find module %s: %w\n%s", name, err, output)
	}
	type moduleInfo struct {
		Path, Version, Dir string
		Replace            *moduleInfo
	}
	var mod moduleInfo
	if err := json.Unmarshal(output, &mod); err != nil {
		return nil, err
	}
	if mod.Replace != nil {
		mod = *mod.Replace
	}
	if mod.Path != source.path || mod.Version != source.version || mod.Dir == "" {
		return nil, fmt.Errorf("source for linked module %s is unavailable in %s", name, source.dir)
	}
	entries, err := os.ReadDir(mod.Dir)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	for _, entry := range entries {
		base, _, _ := strings.Cut(strings.ToLower(entry.Name()), ".")
		switch base {
		case "license", "licence", "copying", "notice", "patents", "copyright":
			if !entry.Type().IsRegular() {
				continue
			}
			data, err := os.ReadFile(filepath.Join(mod.Dir, entry.Name()))
			if err != nil {
				return nil, err
			}
			fmt.Fprintf(&out, "\n--- %s ---\n%s\n", entry.Name(), bytes.TrimRight(data, "\n"))
		}
	}
	if out.Len() == 0 {
		return nil, fmt.Errorf("no license or notice found for %s", name)
	}
	return out.Bytes(), nil
}
