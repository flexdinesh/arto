package ui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"testing/fstest"
)

func TestReactAssets(t *testing.T) {
	t.Parallel()
	entry, err := ReactEntry()
	if err != nil {
		t.Fatal(err)
	}
	if len(entry.CSS) == 0 {
		t.Fatal("missing pilot stylesheet")
	}
	manifest := serve(t, "/static/spa/manifest.json", nil)
	if manifest.Code != http.StatusOK || manifest.Header().Get("Cache-Control") != cacheShort {
		t.Fatalf("manifest: %d %v", manifest.Code, manifest.Header())
	}
	var chunks map[string]struct {
		File string
		CSS  []string
	}
	if err := json.Unmarshal(manifest.Body.Bytes(), &chunks); err != nil {
		t.Fatal(err)
	}
	for _, chunk := range chunks {
		for _, file := range append(chunk.CSS, chunk.File) {
			url := "/static/spa/" + file
			rec := serve(t, url, nil)
			if AssetURL("spa/"+file) != url || rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != cacheImmutable {
				t.Errorf("asset %s: %d %v", url, rec.Code, rec.Header())
			}
			data, err := staticFS.ReadFile("static/spa/" + file)
			if err != nil || !bytes.Equal(rec.Body.Bytes(), data) {
				t.Errorf("missing or rewritten chunk %q: %v", file, err)
			}
		}
	}
}

func TestReactManifestValidation(t *testing.T) {
	t.Parallel()
	const css = "body { background: url(./image-abcd1234.png) }"
	all, err := load(fstest.MapFS{
		"static/spa/assets/style-abcd1234.css": {Data: []byte(css)},
		"static/spa/assets/image-abcd1234.png": {},
		"static/spa/assets/main-abcd1234.js":   {},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(all["spa/assets/style-abcd1234.css"].data); got != css {
		t.Errorf("Vite CSS rewritten to %q", got)
	}
	for _, invalid := range []string{"", "{}", "bad json", `{"src/main.tsx":{"file":"https://other.example/app.js"}}`,
		`{"src/main.tsx":{"file":"assets/main-abcd1234.js","imports":["missing"]}}`,
		`{"src/main.tsx":{"file":"assets/main-abcd1234.js","dynamicImports":["reader"]},"reader":{"file":"assets/missing.js"}}`,
		`{"src/main.tsx":{"file":"assets/main-abcd1234.js","dynamicImports":["reader"]},"reader":{"file":"assets/main-abcd1234.js","css":["assets/missing.css"]}}`,
		`{"src/main.tsx":{"file":"assets/main-abcd1234.js","css":["assets/missing.css"]}}`} {
		if invalid != "" {
			all["spa/manifest.json"] = asset{data: []byte(invalid)}
		}
		if _, err := readReactEntry(all); err == nil {
			t.Errorf("invalid manifest %q: %v", invalid, err)
		}
	}
}
