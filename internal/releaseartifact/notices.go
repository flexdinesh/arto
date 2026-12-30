package releaseartifact

import (
	"debug/buildinfo"
	"path/filepath"
)

func NoticeFiles(goRoot string) map[string]string {
	return map[string]string{
		"Go standard library LICENSE": filepath.Join(goRoot, "LICENSE"),
		"Go standard library PATENTS": filepath.Join(goRoot, "PATENTS"),
		"Web app packages":            "internal/ui/static/spa/licenses.md",
		"Tailwind CSS":                "tools/release/licenses/tailwind.txt",
		"Ondine":                      "internal/diagram/ondine/LICENSE.txt",
		"UI fonts":                    "internal/ui/static/fonts/OFL.txt",
		"Open Graph fonts":            "internal/ogimage/fonts/OFL.txt",
	}
}

type NoticeModule struct {
	OriginalPath string
	Path         string
	Version      string
}

func (m NoticeModule) Heading() string { return m.Path + "@" + m.Version }

func NoticeModules(info *buildinfo.BuildInfo) []NoticeModule {
	var modules []NoticeModule
	for _, dep := range info.Deps {
		if dep.Path == module || dep.Path == module+"/desktop/app" {
			continue
		}
		original := dep.Path
		if dep.Replace != nil {
			dep = dep.Replace
		}
		modules = append(modules, NoticeModule{OriginalPath: original, Path: dep.Path, Version: dep.Version})
	}
	return modules
}
