package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// receiver is a browser's side of a subscription: it can decrypt what Send
// encrypts (RFC 8291).
type receiver struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newReceiver(t *testing.T) receiver {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	rand.Read(auth)
	return receiver{key: key, auth: auth}
}

func (r receiver) subscription(endpoint string) Subscription {
	enc := base64.RawURLEncoding
	return Subscription{Endpoint: endpoint, P256dh: enc.EncodeToString(r.key.PublicKey().Bytes()), Auth: enc.EncodeToString(r.auth)}
}

func (r receiver) decrypt(t *testing.T, body []byte) []byte {
	t.Helper()
	if len(body) < 21 {
		t.Fatalf("body too short: %d", len(body))
	}
	salt, idLen := body[:16], int(body[20])
	asPublic := body[21 : 21+idLen]
	ciphertext := body[21+idLen:]
	peer, err := ecdh.P256().NewPublicKey(asPublic)
	if err != nil {
		t.Fatalf("sender key: %v", err)
	}
	secret, err := r.key.ECDH(peer)
	if err != nil {
		t.Fatal(err)
	}
	info := append(append([]byte("WebPush: info\x00"), r.key.PublicKey().Bytes()...), asPublic...)
	ikm, err := hkdf.Key(sha256.New, secret, r.auth, string(info), 32)
	if err != nil {
		t.Fatal(err)
	}
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	plain = bytes.TrimRight(plain, "\x00")
	if len(plain) == 0 || plain[len(plain)-1] != 0x02 {
		t.Fatalf("missing last-record delimiter")
	}
	return plain[:len(plain)-1]
}

func TestSendEncryptsForTheSubscriptionAndSignsWithVAPID(t *testing.T) {
	t.Parallel()
	keys, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	rcv := newReceiver(t)
	var got *http.Request
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	c := New(Options{Keys: keys, Subscriber: "https://blog.example", TTL: time.Hour, HTTPClient: srv.Client()})
	res, err := c.Send(context.Background(), rcv.subscription(srv.URL+"/push/abc"), []byte(`{"title":"hi"}`))
	if err != nil || res.Outcome != Delivered || res.Status != http.StatusCreated {
		t.Fatalf("Send = %+v, %v", res, err)
	}
	if got.Method != http.MethodPost || got.URL.Path != "/push/abc" {
		t.Errorf("request %s %s", got.Method, got.URL.Path)
	}
	if ce := got.Header.Get("Content-Encoding"); ce != "aes128gcm" {
		t.Errorf("Content-Encoding = %q", ce)
	}
	if ttl := got.Header.Get("TTL"); ttl != "3600" {
		t.Errorf("TTL = %q", ttl)
	}
	if auth := got.Header.Get("Authorization"); !strings.HasPrefix(auth, "vapid t=") || !strings.Contains(auth, ", k="+keys.Public) {
		t.Errorf("Authorization = %q", auth)
	}
	if plain := rcv.decrypt(t, body); string(plain) != `{"title":"hi"}` {
		t.Errorf("decrypted %q", plain)
	}
}

func TestSendClassifiesPushServiceAnswers(t *testing.T) {
	t.Parallel()
	keys, _ := GenerateKeys()
	rcv := newReceiver(t)
	for _, tc := range []struct {
		status     int
		retryAfter string
		want       Outcome
		wantAfter  time.Duration
	}{
		{http.StatusCreated, "", Delivered, 0},
		{http.StatusNotFound, "", Gone, 0},
		{http.StatusGone, "", Gone, 0},
		{http.StatusBadRequest, "", Rejected, 0},
		{http.StatusForbidden, "", Rejected, 0},
		{http.StatusRequestEntityTooLarge, "", Rejected, 0},
		{http.StatusTooManyRequests, "120", Retry, 2 * time.Minute},
		{http.StatusServiceUnavailable, "", Retry, 0},
		{http.StatusFound, "", Rejected, 0}, // redirects are never followed
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tc.retryAfter != "" {
				w.Header().Set("Retry-After", tc.retryAfter)
			}
			if tc.status == http.StatusFound {
				w.Header().Set("Location", "http://127.0.0.1:1/elsewhere")
			}
			w.WriteHeader(tc.status)
		}))
		client := srv.Client()
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		res, err := New(Options{Keys: keys, Subscriber: "ops@example.com", HTTPClient: client}).
			Send(context.Background(), rcv.subscription(srv.URL), []byte("x"))
		srv.Close()
		if res.Outcome != tc.want || res.RetryAfter != tc.wantAfter {
			t.Errorf("status %d: outcome %v after %v, want %v after %v", tc.status, res.Outcome, res.RetryAfter, tc.want, tc.wantAfter)
		}
		if (err == nil) != (tc.want == Delivered) {
			t.Errorf("status %d: err = %v", tc.status, err)
		}
	}
}

func TestSendNetworkFailureIsRetry(t *testing.T) {
	t.Parallel()
	keys, _ := GenerateKeys()
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	res, err := New(Options{Keys: keys}).Send(context.Background(), newReceiver(t).subscription(url), []byte("x"))
	if err == nil || res.Outcome != Retry {
		t.Fatalf("Send = %+v, %v", res, err)
	}
}

func TestDefaultClientDoesNotFollowRedirects(t *testing.T) {
	t.Parallel()
	c := New(Options{})
	if c.opts.HTTPClient.CheckRedirect == nil || c.opts.HTTPClient.Timeout == 0 {
		t.Fatal("default client follows redirects or has no timeout")
	}
	if c.opts.TTL != 24*time.Hour {
		t.Errorf("default TTL = %v", c.opts.TTL)
	}
}
