package account

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/flexdinesh/arto/internal/authn"
	"github.com/flexdinesh/arto/internal/identity"
	"github.com/flexdinesh/arto/internal/notify"
)

// maxSubscriptionBytes caps a PushSubscription JSON body: an endpoint of at
// most 2 KiB plus two short keys.
const maxSubscriptionBytes = 4 << 10

func (h *Handler) notifications(w http.ResponseWriter, r *http.Request) {
	if _, ok := signedIn(w, r); !ok {
		return
	}
	h.renderReact(w, r, "Notifications")
}

// subscriptionJSON is the browser's PushSubscription.toJSON().
type subscriptionJSON struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

// subscribe binds this browser's push subscription to the session (JS only).
func (h *Handler) subscribe(w http.ResponseWriter, r *http.Request) {
	u, ok := h.signedInJSON(w, r)
	if !ok {
		return
	}
	var in subscriptionJSON
	if !decodeJSON(w, r, &in) {
		return
	}
	_, err := h.notify.Subscribe(r.Context(), notify.SubscribeInput{
		UserID: u.ID, SessionKey: authn.SessionKey(r.Context()),
		Endpoint: in.Endpoint, P256dh: in.Keys.P256dh, Auth: in.Keys.Auth, UserAgent: r.UserAgent(),
	})
	h.answerJSON(w, r, err)
}

// unsubscribe turns notifications off for this browser (JS only).
func (h *Handler) unsubscribe(w http.ResponseWriter, r *http.Request) {
	u, ok := h.signedInJSON(w, r)
	if !ok {
		return
	}
	var in subscriptionJSON
	if !decodeJSON(w, r, &in) {
		return
	}
	h.answerJSON(w, r, h.notify.Unsubscribe(r.Context(), u.ID, in.Endpoint))
}

// testNotification sends a test notification to this browser (JS only).
func (h *Handler) testNotification(w http.ResponseWriter, r *http.Request) {
	u, ok := h.signedInJSON(w, r)
	if !ok {
		return
	}
	err := h.notify.SendTest(r.Context(), u.ID, authn.SessionKey(r.Context()))
	if errors.Is(err, notify.ErrNotFound) {
		writeJSONError(w, http.StatusNotFound, "This device doesn’t get notifications. Turn them on first.")
		return
	}
	h.answerJSON(w, r, err)
}

func (h *Handler) removeDevice(w http.ResponseWriter, r *http.Request) {
	u, ok := signedIn(w, r)
	if !ok {
		return
	}
	err := h.notify.RemoveDevice(r.Context(), u.ID, r.PathValue("id"))
	switch {
	case err == nil:
		redirect(w, r, "/settings/notifications?notice=device-removed")
	case errors.Is(err, notify.ErrNotFound):
		h.renderError(w, r, http.StatusNotFound)
	default:
		h.fail(w, r, err)
	}
}

// signedInJSON is signedIn for script requests: 401 instead of a redirect.
func (h *Handler) signedInJSON(w http.ResponseWriter, r *http.Request) (identity.User, bool) {
	u, ok := authn.User(r.Context())
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, "Your session has ended. Sign in again, then turn notifications on.")
	}
	return u, ok
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSubscriptionBytes))
	if err := dec.Decode(v); err != nil {
		writeJSONError(w, http.StatusBadRequest, "The browser sent an invalid subscription. Reload the page and try again.")
		return false
	}
	return true
}

// answerJSON maps a notify result: 204, 422 with the validation message, or
// 500.
func (h *Handler) answerJSON(w http.ResponseWriter, r *http.Request, err error) {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if ve, ok := errors.AsType[*notify.ValidationError](err); ok {
		msg := ve.Message
		if ve.Field != "endpoint" {
			msg = "Couldn’t turn on notifications: " + ve.Field + " " + ve.Message + "."
		}
		writeJSONError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	h.logger.ErrorContext(r.Context(), "notifications", "err", err)
	writeJSONError(w, http.StatusInternalServerError, "Something went wrong. Reload the page and try again.")
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
