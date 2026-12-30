package web

import (
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/flexdinesh/arto/internal/design"
)

// designIcons are the icons js/design-viewer.js draws its controls with.
var designIcons = []string{"check", "chevrons-up-down", "copy", "layout-grid", "monitor", "moon", "phone", "sun", "tablet", "x"}

// designView is the design preview for a reader who is not signed in. Its
// links and single frame work without JavaScript; js/design-page.js replaces
// them with the viewer the app uses.
type designView struct {
	postView
	Screens []designLink
	Frame   string // the selected screen's sandboxed document
	Data    string // js/design-viewer.js options as JSON
}

type designLink struct {
	Label, URL string
	Current    bool
}

func (h *Handler) designPage(w http.ResponseWriter, r *http.Request, v postView) {
	screens := v.Post.Screens()
	data, err := json.Marshal(struct {
		ID      string          `json:"id"`
		Title   string          `json:"title"`
		Version int             `json:"version"`
		Screens []design.Screen `json:"screens"`
	}{v.Post.ID, v.Heading, v.Post.Version, screens})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	q := r.URL.Query()
	out := designView{postView: v, Data: string(data)}
	// As in design.Document, an unknown key means the first.
	current, best := 0, 0
	add := func(label, screen, option string) {
		query := url.Values{"screen": {screen}}
		if option != "" {
			query.Set("option", option)
		}
		match := 0
		if q.Get("screen") == screen {
			match = 1
			if q.Get("option") == option {
				match = 2
			}
		}
		if match > best {
			current, best = len(out.Screens), match
		}
		out.Screens = append(out.Screens, designLink{Label: label, URL: v.Path + "?" + query.Encode()})
	}
	for _, s := range screens {
		if len(s.Options) == 0 {
			add(s.Name, s.Key, "")
		}
		for _, o := range s.Options {
			add(s.Name+", "+o.Label+": "+o.Name, s.Key, o.Key)
		}
	}
	if len(out.Screens) > 0 {
		out.Screens[current].Current = true
	}
	frame := url.Values{"screen": {q.Get("screen")}, "option": {q.Get("option")}}
	out.Frame = "/_/artifacts/" + v.Post.ID + "?" + frame.Encode()
	h.render(w, r, http.StatusOK, "design", out)
}
