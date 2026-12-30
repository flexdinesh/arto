package main

import (
	"debug/buildinfo"
	"fmt"
	"os"
	"strings"

	"github.com/flexdinesh/arto/internal/releaseartifact"
)

func baseNotices(goRoot string) map[string]noticeSource {
	notices := make(map[string]noticeSource)
	for name, path := range releaseartifact.NoticeFiles(goRoot) {
		notices[name] = noticeSource{path: path}
	}
	return notices
}

// writeNotices writes the third-party notices of a built CLI binary, for
// images that ship the binary alone.
func writeNotices(out, binary string) error {
	info, err := buildinfo.ReadFile(binary)
	if err != nil {
		return err
	}
	root, err := goCommand("env", "GOROOT").Output()
	if err != nil {
		return fmt.Errorf("locate Go toolchain notices: %w", err)
	}
	required := baseNotices(strings.TrimSpace(string(root)))
	addModules(required, info, buildDir("cli"))
	data, err := makeNotices(required, make(map[string][]byte))
	if err != nil {
		return err
	}
	return os.WriteFile(out, data, 0o644)
}

func addModules(required map[string]noticeSource, info *buildinfo.BuildInfo, dir string) {
	for _, dep := range releaseartifact.NoticeModules(info) {
		required[dep.Heading()] = noticeSource{path: dep.Path, version: dep.Version, module: dep.OriginalPath, dir: dir}
	}
}
