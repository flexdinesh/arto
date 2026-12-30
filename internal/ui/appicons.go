package ui

import (
	"fmt"
	"image/color"

	"github.com/flexdinesh/arto/internal/appicon"
)

// App icon colours: the dark theme's a on its ground. Raster icons cannot
// follow the theme, so they take the dark pair. Keep in step with the
// primitives in css/tokens.css (TestAppIconColoursMatchTokens checks).
const (
	iconGround = appicon.StableGround
	iconStem   = appicon.StableStem
	iconBowl   = appicon.StableBowl
)

// appIcon is one generated PNG under static/icons/. mark is the a's height
// as a fraction of the icon's side; the a is centred on its 32-unit grid.
type appIcon struct {
	name    string
	size    int
	mark    float64
	ground  bool // opaque pine square; false leaves it transparent
	mono    bool // white silhouette (notification badge)
	purpose string
}

// appIcons are the install, home-screen and notification icons. The
// maskable mark keeps its farthest corner (the stem's, 17.8 grid units
// from the centre) inside the 80% safe-zone circle; "any" icons leave a
// comfortable margin; the badge is the favicon's own 22/32 scale.
var appIcons = []appIcon{
	{name: "icons/icon-192.png", size: 192, mark: 0.5, ground: true, purpose: "any"},
	{name: "icons/icon-512.png", size: 512, mark: 0.5, ground: true, purpose: "any"},
	{name: "icons/icon-maskable-512.png", size: 512, mark: 0.48, ground: true, purpose: "maskable"},
	{name: "icons/apple-touch-icon.png", size: 180, mark: 0.48, ground: true},
	{name: "icons/badge-96.png", size: 96, mark: 22.0 / 32, mono: true},
}

// addAppIcons renders appIcons into the asset map so they are fingerprinted
// and served under /static/ like the embedded files.
func addAppIcons(out map[string]asset) error {
	for _, ic := range appIcons {
		data, err := renderAppIcon(ic)
		if err != nil {
			return fmt.Errorf("ui: rendering %s: %w", ic.name, err)
		}
		out[ic.name] = asset{data: data, hash: hashOf(data), contentType: contentType(ic.name)}
	}
	return nil
}

func renderAppIcon(ic appIcon) ([]byte, error) {
	p := appicon.Stable
	if ic.mono {
		p.Stem, p.Bowl = "#ffffff", "#ffffff"
	}
	return appicon.Square(p, ic.size, ic.mark, ic.ground)
}

// hexColour parses an opaque #rrggbb colour.
func hexColour(s string) (color.NRGBA, error) { return appicon.Hex(s) }
