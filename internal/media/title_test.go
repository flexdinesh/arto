package media

import (
	"strings"
	"testing"
)

func TestTitle(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		img  Image
		want string
	}{
		"filename wins": {Image{Filename: "topology.png", Alt: "Service topology"}, "topology.png"},
		"first clause":  {Image{Alt: "The React UI connects to the Go server, which connects to the database."}, "The React UI connects to the Go server"},
		"short clause":  {Image{Alt: "Red, green and blue bars"}, "Red, green and blue bars"},
		"decimal":       {Image{Alt: "Latency drops to 1.5 ms"}, "Latency drops to 1.5 ms"},
		"long clause": {Image{Alt: "Architecture diagram: four publishers on the left publish events into a central event bus"},
			"Architecture diagram: four publishers on the left publish…"},
		"stored name": {Image{ID: "abc", Ext: "png"}, "abc.png"},
	} {
		if got := tc.img.Title(); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestCleanFilename(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		" topology.png ":               "topology.png",
		"/home/ada/secret/a b.png":     "a b.png",
		`C:\Users\ada\diagram.png`:     "diagram.png",
		"..":                           "",
		"dir/":                         "",
		"a\nb.png":                     "",
		"gpj.\u202egnp":                "",
		"\xff.png":                     "",
		strings.Repeat("a", 256):       "",
		"CleanShot at 11.56.33 PM.png": "CleanShot at 11.56.33 PM.png",
	} {
		if got := cleanFilename(in); got != want {
			t.Errorf("cleanFilename(%q) = %q, want %q", in, got, want)
		}
	}
}
