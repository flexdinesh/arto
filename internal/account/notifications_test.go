package account_test

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const iphoneSafari = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"

// postJSON is a same-origin script request with b's cookies.
func (b *browser) postJSON(t *testing.T, target, body string, headers map[string]string) response {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, b.f.base+target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Origin", b.f.base)
	req.Header.Set("User-Agent", iphoneSafari)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	b.f.handler.ServeHTTP(rec, req)
	res := rec.Result()
	res.Request = req
	data, _ := io.ReadAll(res.Body)
	return response{Response: res, body: string(data)}
}

// pushSubscription is a browser PushSubscription.toJSON() for endpoint.
func pushSubscription(t *testing.T, endpoint string) string {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	rand.Read(auth)
	enc := base64.RawURLEncoding
	b, _ := json.Marshal(map[string]any{
		"endpoint": endpoint,
		"keys":     map[string]string{"p256dh": enc.EncodeToString(k.PublicKey().Bytes()), "auth": enc.EncodeToString(auth)},
	})
	return string(b)
}

func jsonError(t *testing.T, res response) string {
	t.Helper()
	var v struct{ Error string }
	if err := json.Unmarshal([]byte(res.body), &v); err != nil || v.Error == "" {
		t.Fatalf("%s %s: body %q is not a JSON error", res.Request.Method, res.Request.URL.Path, res.body)
	}
	return v.Error
}

const fcm = "https://fcm.googleapis.com/fcm/send/"

// The script endpoints subscribe, test and turn off this session's device.
// Endpoint validation is notify's (TestSubscribeValidatesTheSubscription).
func TestNotificationsSubscribeAndTurnOff(t *testing.T) {
	t.Parallel()
	eachFixture(t, options{}, func(t *testing.T, f *fixture) {
		admin := f.setupAdmin(t)
		b := f.browser()
		b.login(t, adminEmail, adminPass)

		wantStatus(t, b.postJSON(t, "/settings/notifications/subscription", "{not json", nil), http.StatusBadRequest)
		res := b.postJSON(t, "/settings/notifications/test", "", nil)
		wantStatus(t, res, http.StatusNotFound)
		jsonError(t, res)

		body := pushSubscription(t, fcm+"phone")
		wantStatus(t, b.postJSON(t, "/settings/notifications/subscription", body, nil), http.StatusNoContent)
		wantStatus(t, b.postJSON(t, "/settings/notifications/test", "", nil), http.StatusNoContent)

		wantStatus(t, b.postJSON(t, "/settings/notifications/subscription/delete", body, nil), http.StatusNoContent)
		if got, err := f.env.Notify.Devices(context.Background(), admin.ID, nil); err != nil || len(got) != 0 {
			t.Fatalf("Devices after turning off = %+v", got)
		}
	})
}
