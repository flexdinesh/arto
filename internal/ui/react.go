package ui

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"sync"
)

// ReactAssets are the module and stylesheets for a React document.
// Vite's own content hashes also cover lazy chunks and imported assets.
type ReactAssets struct {
	Module string
	CSS    []string
}

var viteAsset = regexp.MustCompile(`^spa/assets/[^/]+-[A-Za-z0-9_-]{8,}\.[A-Za-z0-9]+$`)

// ReactEntry resolves the embedded Vite manifest.
func ReactEntry() (ReactAssets, error) {
	return reactEntry()
}

var reactEntry = sync.OnceValues(func() (ReactAssets, error) {
	return readReactEntry(assets)
})

func readReactEntry(all map[string]asset) (ReactAssets, error) {
	const entry = "src/main.tsx"
	manifest, ok := all["spa/manifest.json"]
	if !ok {
		return ReactAssets{}, fmt.Errorf("the embedded frontend is missing: run mise run frontend before building Arto")
	}
	var chunks map[string]struct {
		File           string   `json:"file"`
		CSS            []string `json:"css"`
		Imports        []string `json:"imports"`
		DynamicImports []string `json:"dynamicImports"`
	}
	if err := json.Unmarshal(manifest.data, &chunks); err != nil {
		return ReactAssets{}, fmt.Errorf("read spa/manifest.json: %w", err)
	}
	valid := func(file, ext string) bool {
		_, ok := all["spa/"+file]
		return ok && fs.ValidPath(file) && strings.HasPrefix(file, "assets/") && path.Ext(file) == ext
	}
	// A lazy route may import the entry again. Visit each reachable chunk once.
	seen := make(map[string]bool)
	pending := []string{entry}
	for len(pending) > 0 {
		key := pending[0]
		pending = pending[1:]
		if seen[key] {
			continue
		}
		seen[key] = true
		chunk := chunks[key]
		if !valid(chunk.File, ".js") {
			return ReactAssets{}, fmt.Errorf("spa/manifest.json: missing or invalid module for %s", key)
		}
		for _, file := range chunk.CSS {
			if !valid(file, ".css") {
				return ReactAssets{}, fmt.Errorf("spa/manifest.json: missing or invalid stylesheet %q", file)
			}
		}
		pending = append(pending, chunk.Imports...)
		pending = append(pending, chunk.DynamicImports...)
	}
	main := chunks[entry]
	out := ReactAssets{Module: "/static/spa/" + main.File}
	for _, file := range main.CSS {
		out.CSS = append(out.CSS, "/static/spa/"+file)
	}
	return out, nil
}
