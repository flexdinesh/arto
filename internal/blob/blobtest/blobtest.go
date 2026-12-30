// Package blobtest is the blob.Store contract suite every driver
// (filesystem, memory, S3) runs.
package blobtest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/blob"
)

// Run checks the blob.Store contract. newStore returns an empty store that
// belongs to t alone; subtests run in parallel, each on its own store.
func Run(t *testing.T, newStore func(t *testing.T) *blob.Store) {
	t.Helper()
	tests := []struct {
		name string
		fn   func(t *testing.T, s *blob.Store)
	}{
		{"RoundTrip", testRoundTrip},
		{"Empty", testEmpty},
		{"SeekAndRange", testSeekAndRange},
		{"SeekBounds", testSeekBounds},
		{"Stat", testStat},
		{"NotFound", testNotFound},
		{"DeleteIdempotent", testDeleteIdempotent},
		{"Overwrite", testOverwrite},
		{"SizeMismatch", testSizeMismatch},
		{"CancelledPut", testCancelledPut},
		{"InvalidKeys", testInvalidKeys},
		{"List", testList},
		{"ListEmpty", testListEmpty},
		{"ListStop", testListStop},
		{"ConcurrentSameKey", testConcurrentSameKey},
		{"Large", testLarge},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.fn(t, newStore(t))
		})
	}
}

func put(t *testing.T, s *blob.Store, key string, data []byte, ct string) {
	t.Helper()
	if err := s.Put(t.Context(), key, bytes.NewReader(data), int64(len(data)), blob.Meta{ContentType: ct}); err != nil {
		t.Fatalf("Put(%q): %v", key, err)
	}
}

func read(t *testing.T, s *blob.Store, key string) ([]byte, blob.Info) {
	t.Helper()
	rc, info, err := s.Open(t.Context(), key)
	if err != nil {
		t.Fatalf("Open(%q): %v", key, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read %q: %v", key, err)
	}
	return data, info
}

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// recent reports whether ts is a plausible store time for a write made at
// or after start. Filesystems may truncate timestamps, so allow slack.
func recent(ts, start time.Time) bool {
	return !ts.IsZero() && !ts.Before(start.Add(-2*time.Second)) && !ts.After(time.Now().Add(2*time.Second))
}

func testRoundTrip(t *testing.T, s *blob.Store) {
	start := time.Now()
	data := []byte("hello, blob")
	put(t, s, "images/ab/cdef01", data, "image/png")
	got, info := read(t, s, "images/ab/cdef01")
	if !bytes.Equal(got, data) {
		t.Fatalf("Open read %q, want %q", got, data)
	}
	if info.Size != int64(len(data)) || info.ContentType != "image/png" || !recent(info.ModTime, start) {
		t.Fatalf("Open info = %+v, want size %d, image/png, recent mod time", info, len(data))
	}
}

func testEmpty(t *testing.T, s *blob.Store) {
	put(t, s, "zero", nil, "")
	got, info := read(t, s, "zero")
	if len(got) != 0 || info.Size != 0 || info.ContentType != "" {
		t.Fatalf("empty blob read %q, info %+v", got, info)
	}
}

func testSeekAndRange(t *testing.T, s *blob.Store) {
	data := []byte("0123456789abcdefghij")
	put(t, s, "seek", data, "text/plain")
	rc, _, err := s.Open(t.Context(), "seek")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()

	steps := []struct {
		offset int64
		whence int
		pos    int64
		want   string
	}{
		{5, io.SeekStart, 5, "56789"},
		{2, io.SeekCurrent, 12, "cdef"},
		{-3, io.SeekEnd, 17, "hij"},
		{0, io.SeekStart, 0, "01"},
	}
	for _, st := range steps {
		pos, err := rc.Seek(st.offset, st.whence)
		if err != nil || pos != st.pos {
			t.Fatalf("Seek(%d, %d) = %d, %v; want %d", st.offset, st.whence, pos, err, st.pos)
		}
		buf := make([]byte, len(st.want))
		if _, err := io.ReadFull(rc, buf); err != nil || string(buf) != st.want {
			t.Fatalf("read after Seek(%d, %d) = %q, %v; want %q", st.offset, st.whence, buf, err, st.want)
		}
	}
	end, err := rc.Seek(0, io.SeekEnd)
	if err != nil || end != int64(len(data)) {
		t.Fatalf("Seek to end = %d, %v; want %d", end, err, len(data))
	}
	if n, err := rc.Read(make([]byte, 1)); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("read at end = %d, %v; want 0, EOF", n, err)
	}
}

func testSeekBounds(t *testing.T, s *blob.Store) {
	data := []byte("0123456789")
	put(t, s, "bounds", data, "")
	rc, _, err := s.Open(t.Context(), "bounds")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	// Reading to the end, then from the start again.
	if got, err := io.ReadAll(rc); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("first read = %q, %v", got, err)
	}
	if _, err := rc.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(rc); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("read after rewind = %q, %v", got, err)
	}
	// Past the end reads nothing.
	if pos, err := rc.Seek(5, io.SeekEnd); err != nil || pos != 15 {
		t.Fatalf("Seek past end = %d, %v; want 15", pos, err)
	}
	if n, err := rc.Read(make([]byte, 4)); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("read past end = %d, %v; want 0, EOF", n, err)
	}
	// Before the start is an error that keeps the position.
	if _, err := rc.Seek(3, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if _, err := rc.Seek(-4, io.SeekCurrent); err == nil {
		t.Fatal("Seek before the start succeeded")
	}
	buf := make([]byte, 2)
	if _, err := io.ReadFull(rc, buf); err != nil || string(buf) != "34" {
		t.Fatalf("read after a failed Seek = %q, %v; want \"34\"", buf, err)
	}
	// A range in the middle, as http.ServeContent asks for it.
	if _, err := rc.Seek(0, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	if _, err := rc.Seek(6, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(io.LimitReader(rc, 3)); err != nil || string(got) != "678" {
		t.Fatalf("range read = %q, %v; want \"678\"", got, err)
	}
}

func testStat(t *testing.T, s *blob.Store) {
	start := time.Now()
	put(t, s, "a/stat-me", []byte("12345"), "application/octet-stream")
	info, err := s.Stat(t.Context(), "a/stat-me")
	if err != nil {
		t.Fatal(err)
	}
	if info.Size != 5 || info.ContentType != "application/octet-stream" || !recent(info.ModTime, start) {
		t.Fatalf("Stat = %+v", info)
	}
}

func testNotFound(t *testing.T, s *blob.Store) {
	if _, _, err := s.Open(t.Context(), "missing"); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("Open missing: %v, want ErrNotFound", err)
	}
	if _, err := s.Stat(t.Context(), "missing"); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("Stat missing: %v, want ErrNotFound", err)
	}
	put(t, s, "gone", []byte("x"), "")
	if err := s.Delete(t.Context(), "gone"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Open(t.Context(), "gone"); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("Open deleted: %v, want ErrNotFound", err)
	}
	if _, err := s.Stat(t.Context(), "gone"); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("Stat deleted: %v, want ErrNotFound", err)
	}
}

func testDeleteIdempotent(t *testing.T, s *blob.Store) {
	if err := s.Delete(t.Context(), "never-stored"); err != nil {
		t.Fatalf("Delete never-stored: %v", err)
	}
	put(t, s, "twice", []byte("x"), "")
	put(t, s, "keep", []byte("y"), "")
	for i := range 2 {
		if err := s.Delete(t.Context(), "twice"); err != nil {
			t.Fatalf("Delete #%d: %v", i+1, err)
		}
	}
	if got, _ := read(t, s, "keep"); string(got) != "y" {
		t.Fatalf("other blob changed: %q", got)
	}
}

func testOverwrite(t *testing.T, s *blob.Store) {
	put(t, s, "same", []byte("first"), "text/plain")
	put(t, s, "same", []byte("first"), "text/plain")
	if got, _ := read(t, s, "same"); string(got) != "first" {
		t.Fatalf("repeated Put read %q", got)
	}
	put(t, s, "same", []byte("second!"), "image/gif")
	got, info := read(t, s, "same")
	if string(got) != "second!" || info.ContentType != "image/gif" || info.Size != 7 {
		t.Fatalf("overwritten blob read %q, info %+v", got, info)
	}
}

func testSizeMismatch(t *testing.T, s *blob.Store) {
	ctx := t.Context()
	cases := []struct {
		name string
		data string
		size int64
	}{
		{"short", "abc", 4},
		{"long", "abcde", 4},
		{"negative", "", -1},
		{"long-empty", "x", 0},
	}
	for _, c := range cases {
		key := "mismatch-" + c.name
		err := s.Put(ctx, key, strings.NewReader(c.data), c.size, blob.Meta{})
		if !errors.Is(err, blob.ErrSizeMismatch) {
			t.Fatalf("Put %s: %v, want ErrSizeMismatch", c.name, err)
		}
		if _, err := s.Stat(ctx, key); !errors.Is(err, blob.ErrNotFound) {
			t.Fatalf("Stat after failed Put %s: %v, want ErrNotFound", c.name, err)
		}
	}
	// A failed overwrite keeps the old blob.
	put(t, s, "kept", []byte("old"), "text/plain")
	if err := s.Put(ctx, "kept", strings.NewReader("ne"), 3, blob.Meta{}); !errors.Is(err, blob.ErrSizeMismatch) {
		t.Fatalf("short overwrite: %v, want ErrSizeMismatch", err)
	}
	if got, _ := read(t, s, "kept"); string(got) != "old" {
		t.Fatalf("failed overwrite changed blob to %q", got)
	}
	assertKeys(t, s, "", "kept")
}

func testCancelledPut(t *testing.T, s *blob.Store) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Put(ctx, "cancelled", strings.NewReader("x"), 1, blob.Meta{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Put with cancelled context: %v, want context.Canceled", err)
	}
	// Cancelled mid-copy: the reader cancels after its first chunk.
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	r := &cancelAfterRead{r: bytes.NewReader(make([]byte, 1<<20)), cancel: cancel}
	if err := s.Put(ctx, "cancelled", r, 1<<20, blob.Meta{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Put cancelled mid-copy: %v, want context.Canceled", err)
	}
	if _, err := s.Stat(t.Context(), "cancelled"); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("Stat after cancelled Put: %v, want ErrNotFound", err)
	}
	assertKeys(t, s, "")
}

type cancelAfterRead struct {
	r      io.Reader
	cancel context.CancelFunc
}

func (c *cancelAfterRead) Read(p []byte) (int, error) {
	n, err := c.r.Read(p[:min(len(p), 1024)])
	c.cancel()
	return n, err
}

func testInvalidKeys(t *testing.T, s *blob.Store) {
	ctx := t.Context()
	keys := []string{
		"", "/abs", "a//b", "a/", "../x", "a/../b", "./a", "a/.", ".hidden",
		"Upper", "sp ace", `back\slash`, "a~b", "nul\x00", "ü",
		"a.tmp", "a/b.attrs", "a.attrs/b", "a.1f2e.tmp",
		strings.Repeat("a", blob.MaxKeyLen+1),
	}
	for _, key := range keys {
		if err := s.Put(ctx, key, strings.NewReader("x"), 1, blob.Meta{}); !errors.Is(err, blob.ErrInvalidKey) {
			t.Errorf("Put(%q): %v, want ErrInvalidKey", key, err)
		}
		if _, _, err := s.Open(ctx, key); !errors.Is(err, blob.ErrInvalidKey) {
			t.Errorf("Open(%q): %v, want ErrInvalidKey", key, err)
		}
		if _, err := s.Stat(ctx, key); !errors.Is(err, blob.ErrInvalidKey) {
			t.Errorf("Stat(%q): %v, want ErrInvalidKey", key, err)
		}
		if err := s.Delete(ctx, key); !errors.Is(err, blob.ErrInvalidKey) {
			t.Errorf("Delete(%q): %v, want ErrInvalidKey", key, err)
		}
	}
	for _, prefix := range []string{"/abs", "a//", "../", "Upper", "a~"} {
		var err error
		for _, e := range s.List(ctx, prefix) {
			err = e
		}
		if !errors.Is(err, blob.ErrInvalidKey) {
			t.Errorf("List(%q): %v, want ErrInvalidKey", prefix, err)
		}
	}
	put(t, s, strings.Repeat("a", blob.MaxKeyLen), []byte("max"), "")
	assertKeys(t, s, "", strings.Repeat("a", blob.MaxKeyLen))
}

func listKeys(t *testing.T, s *blob.Store, prefix string, start time.Time) []string {
	t.Helper()
	var keys []string
	for e, err := range s.List(t.Context(), prefix) {
		if err != nil {
			t.Fatalf("List(%q): %v", prefix, err)
		}
		if !recent(e.ModTime, start) {
			t.Fatalf("List(%q) entry %q mod time %v not recent", prefix, e.Key, e.ModTime)
		}
		keys = append(keys, e.Key)
	}
	slices.Sort(keys)
	return keys
}

func assertKeys(t *testing.T, s *blob.Store, prefix string, want ...string) {
	t.Helper()
	got := listKeys(t, s, prefix, time.Now().Add(-time.Minute))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("List(%q) = %q, want %q", prefix, got, want)
	}
}

func testList(t *testing.T, s *blob.Store) {
	start := time.Now()
	keys := []string{"img/aa1", "img/ab2", "img/sub/c", "imgx", "other/z", "a", "ab"}
	for _, k := range keys {
		put(t, s, k, []byte(k), "")
	}
	if err := s.Delete(t.Context(), "ab"); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		prefix string
		want   []string
	}{
		{"", []string{"a", "img/aa1", "img/ab2", "img/sub/c", "imgx", "other/z"}},
		{"img/", []string{"img/aa1", "img/ab2", "img/sub/c"}},
		{"img", []string{"img/aa1", "img/ab2", "img/sub/c", "imgx"}},
		{"img/a", []string{"img/aa1", "img/ab2"}},
		{"img/sub/c", []string{"img/sub/c"}},
		{"nope", nil},
	}
	for _, c := range cases {
		if got := listKeys(t, s, c.prefix, start); !slices.Equal(got, c.want) {
			t.Errorf("List(%q) = %q, want %q", c.prefix, got, c.want)
		}
	}
}

func testListEmpty(t *testing.T, s *blob.Store) {
	assertKeys(t, s, "")
}

func testListStop(t *testing.T, s *blob.Store) {
	for _, k := range []string{"s1", "s2", "s3"} {
		put(t, s, k, []byte(k), "")
	}
	n := 0
	for _, err := range s.List(t.Context(), "") {
		if err != nil {
			t.Fatal(err)
		}
		n++
		break
	}
	if n != 1 {
		t.Fatalf("List yielded %d entries before break, want 1", n)
	}
}

func testConcurrentSameKey(t *testing.T, s *blob.Store) {
	data := randomBytes(t, 256<<10)
	const writers = 8
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for range writers {
		wg.Go(func() {
			errs <- s.Put(t.Context(), "contended", bytes.NewReader(data), int64(len(data)), blob.Meta{ContentType: "image/webp"})
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Put: %v", err)
		}
	}
	got, info := read(t, s, "contended")
	if !bytes.Equal(got, data) || info.ContentType != "image/webp" {
		t.Fatalf("after concurrent Puts read %d bytes (want %d), content type %q", len(got), len(data), info.ContentType)
	}
	assertKeys(t, s, "", "contended")
}

func testLarge(t *testing.T, s *blob.Store) {
	data := randomBytes(t, 8<<20)
	put(t, s, "large", data, "image/png")
	rc, info, err := s.Open(t.Context(), "large")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	h := sha256.New()
	if _, err := io.Copy(h, rc); err != nil {
		t.Fatal(err)
	}
	if want := sha256.Sum256(data); !bytes.Equal(h.Sum(nil), want[:]) || info.Size != int64(len(data)) {
		t.Fatalf("large blob mismatch: size %d, want %d", info.Size, len(data))
	}
	// A range near the end.
	if _, err := rc.Seek(-1000, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	tail, err := io.ReadAll(rc)
	if err != nil || !bytes.Equal(tail, data[len(data)-1000:]) {
		t.Fatalf("tail read mismatch: %d bytes, %v", len(tail), err)
	}
}
