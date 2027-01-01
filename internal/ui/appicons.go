package ui

import (
	"fmt"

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

// Favicon names: the SVG every page links, and the ICO served at its
// well-known path for clients that ask for it or cannot read SVG icons.
const (
	faviconSVG  = "favicon.svg"
	faviconICO  = "favicon.ico"
	FaviconPath = "/favicon.ico"
)

// appIcon is one generated PNG. mono draws a white silhouette the platform
// tints; purpose lists it in the manifest.
type appIcon struct {
	name    string
	size    int
	shape   appicon.Shape
	mono    bool
	purpose string
}

// appIcons are the install, home-screen and notification icons. Windows and
// Linux draw "any" icons as they are, so those are rounded; Android and
// Chrome on macOS mask the maskable one, and iOS the apple-touch icon.
var appIcons = []appIcon{
	{name: "icons/icon-192.png", size: 192, shape: appicon.Rounded, purpose: "any"},
	{name: "icons/icon-512.png", size: 512, shape: appicon.Rounded, purpose: "any"},
	{name: "icons/icon-maskable-512.png", size: 512, shape: appicon.Square, purpose: "maskable"},
	{name: "icons/icon-monochrome-512.png", size: 512, shape: appicon.Themed, mono: true, purpose: "monochrome"},
	{name: "icons/apple-touch-icon.png", size: 180, shape: appicon.Square},
	{name: "icons/badge-96.png", size: 96, shape: appicon.Bare, mono: true},
}

// devPrefix holds the dev set of every icon under static/.
const devPrefix = "dev/"

// iconAsset is an icon's asset name in the site's set.
func iconAsset(dev bool, name string) string {
	if dev {
		return devPrefix + name
	}
	return name
}

// palette is the site's icon colours.
func palette(dev bool) appicon.Palette {
	if dev {
		return appicon.Dev
	}
	return appicon.Stable
}

// addAppIcons renders both icon sets and their favicons into the asset map so
// they are fingerprinted and served under /static/ like the embedded files.
func addAppIcons(out map[string]asset) error {
	for _, dev := range []bool{false, true} {
		p := palette(dev)
		add := func(name string, data []byte) {
			name = iconAsset(dev, name)
			out[name] = asset{data: data, hash: hashOf(data), contentType: contentType(name)}
		}
		add(faviconSVG, appicon.SVG(p))
		ico, err := appicon.ICO(p)
		if err != nil {
			return fmt.Errorf("ui: rendering %s: %w", faviconICO, err)
		}
		add(faviconICO, ico)
		for _, ic := range appIcons {
			data, err := renderAppIcon(p, ic)
			if err != nil {
				return fmt.Errorf("ui: rendering %s: %w", ic.name, err)
			}
			add(ic.name, data)
		}
	}
	return nil
}

func renderAppIcon(p appicon.Palette, ic appIcon) ([]byte, error) {
	if ic.mono {
		p.Stem, p.Bowl = "#ffffff", "#ffffff"
	}
	return appicon.Render(p, ic.size, ic.shape)
}
