package account

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/localnotify"
)

type spaPushDevice struct {
	ID            string    `json:"id"`
	Label         string    `json:"label"`
	Current       bool      `json:"current"`
	CreatedAt     time.Time `json:"createdAt"`
	LastSuccessAt time.Time `json:"lastSuccessAt,omitzero"`
}

type spaPushNotifications struct {
	Mode      string          `json:"mode"`
	SiteName  string          `json:"siteName"`
	PublicKey string          `json:"publicKey"`
	Notice    string          `json:"notice"`
	Devices   []spaPushDevice `json:"devices"`
}

func (h *Handler) registerNotificationSPA(mux *http.ServeMux, native *localnotify.Service) {
	h.spaGet(mux, "/_/api/v1/settings/notifications", func(w http.ResponseWriter, r *http.Request, u identity.User) {
		// A headless local owner has no desktop backend and never uses Web Push.
		if h.local {
			state, err := localNotificationSettings(r, native)
			if err != nil {
				h.logger.ErrorContext(r.Context(), "desktop notification settings", "err", err)
				spaReject(w, http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(struct {
				Mode string `json:"mode"`
				localNotificationState
			}{Mode: "local", localNotificationState: state})
			return
		}

		devices, err := h.notify.Devices(r.Context(), u.ID, authn.SessionKey(r.Context()))
		if err != nil {
			h.logger.ErrorContext(r.Context(), "notification devices", "err", err)
			spaReject(w, http.StatusInternalServerError)
			return
		}
		out := spaPushNotifications{
			Mode: "push", SiteName: h.site.Name, PublicKey: h.pushKey,
			Notice: notice(r), Devices: make([]spaPushDevice, 0, len(devices)),
		}
		for _, d := range devices {
			out.Devices = append(out.Devices, spaPushDevice{
				ID: d.ID, Label: d.Label, Current: d.Current,
				CreatedAt: d.CreatedAt, LastSuccessAt: d.LastSuccessAt,
			})
		}
		_ = json.NewEncoder(w).Encode(out)
	})
}
