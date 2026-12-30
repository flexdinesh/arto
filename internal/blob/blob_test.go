package blob_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/blob"
	"github.com/flexdinesh/arto/internal/blob/blobtest"
	"github.com/flexdinesh/arto/internal/blob/s3test"
)

func TestValidKey(t *testing.T) {
	t.Parallel()
	valid := []string{"a", "ab12", "images/k9/xyz", "a.b_c-d", "0", "a.tmpx", "a.attrs.b", strings.Repeat("z", blob.MaxKeyLen)}
	for _, k := range valid {
		if err := blob.ValidKey(k); err != nil {
			t.Errorf("ValidKey(%q) = %v, want nil", k, err)
		}
	}
	invalid := []string{
		"", "/a", "a/", "a//b", ".", "..", "../a", "a/..", "a/./b", ".a", "a/.b",
		"A", "a b", `a\b`, "a~b", "a:b", "a\x00", "é", strings.Repeat("z", blob.MaxKeyLen+1),
		"a.tmp", "a/b.attrs", "a.attrs/b", "images/k9.18c2f.tmp",
	}
	for _, k := range invalid {
		if err := blob.ValidKey(k); !errors.Is(err, blob.ErrInvalidKey) {
			t.Errorf("ValidKey(%q) = %v, want ErrInvalidKey", k, err)
		}
	}
}

func TestValidPrefix(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"", "a", "a/", "images/k9", "images/k9/"} {
		if err := blob.ValidPrefix(p); err != nil {
			t.Errorf("ValidPrefix(%q) = %v, want nil", p, err)
		}
	}
	for _, p := range []string{"/", "/a", "a//", "../", "A", "a~", "a.tmp/"} {
		if err := blob.ValidPrefix(p); !errors.Is(err, blob.ErrInvalidKey) {
			t.Errorf("ValidPrefix(%q) = %v, want ErrInvalidKey", p, err)
		}
	}
}

func closeStore(t *testing.T, s *blob.Store) *blob.Store {
	t.Helper()
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func openFilesystem(t *testing.T, dir string) *blob.Store {
	t.Helper()
	s, err := blob.OpenFilesystem(dir)
	if err != nil {
		t.Fatalf("OpenFilesystem(%q): %v", dir, err)
	}
	return closeStore(t, s)
}

func openS3(t *testing.T, cfg blob.S3Config) *blob.Store {
	t.Helper()
	s, err := blob.OpenS3(t.Context(), cfg)
	if err != nil {
		t.Fatalf("OpenS3: %v", err)
	}
	return closeStore(t, s)
}

func TestContract(t *testing.T) {
	t.Parallel()
	t.Run("Filesystem", func(t *testing.T) {
		t.Parallel()
		blobtest.Run(t, func(t *testing.T) *blob.Store {
			return openFilesystem(t, filepath.Join(t.TempDir(), "files"))
		})
	})
	t.Run("Memory", func(t *testing.T) {
		t.Parallel()
		blobtest.Run(t, func(t *testing.T) *blob.Store { return closeStore(t, blob.OpenMemory()) })
	})
	t.Run("S3", func(t *testing.T) {
		t.Parallel()
		blobtest.Run(t, func(t *testing.T) *blob.Store { return openS3(t, s3test.Config(t)) })
	})
	t.Run("S3Prefix", func(t *testing.T) {
		t.Parallel()
		blobtest.Run(t, func(t *testing.T) *blob.Store {
			cfg := s3test.Config(t)
			cfg.Prefix = "arto/media" // OpenS3 adds the trailing '/'
			return openS3(t, cfg)
		})
	})
}

func put(t *testing.T, s *blob.Store, key, data string) {
	t.Helper()
	if err := s.Put(t.Context(), key, strings.NewReader(data), int64(len(data)), blob.Meta{ContentType: "text/plain"}); err != nil {
		t.Fatalf("Put(%q): %v", key, err)
	}
}

func listKeys(t *testing.T, s *blob.Store) []string {
	t.Helper()
	var keys []string
	for e, err := range s.List(t.Context(), "") {
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, e.Key)
	}
	slices.Sort(keys)
	return keys
}

// The root and every directory under it are owner-only, so nothing in it is
// reachable by other users; blob files are 0600 too. An existing root with
// wider permissions is narrowed.
func TestFilesystemOwnerPrivate(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(dir string) error{
		"new":      func(string) error { return nil },
		"existing": func(dir string) error { return os.Mkdir(dir, 0o755) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(t.TempDir(), "files")
			if err := prepare(dir); err != nil {
				t.Fatal(err)
			}
			s := openFilesystem(t, dir)
			put(t, s, "images/k9xyz", "data")
			put(t, s, "q", "one")
			blobs := 0
			err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				switch {
				case d.IsDir():
					if info.Mode().Perm() != 0o700 {
						t.Errorf("directory %s mode %v, want 0700", path, info.Mode())
					}
				case !strings.HasSuffix(path, ".attrs"):
					blobs++
					if info.Mode().Perm() != 0o600 {
						t.Errorf("blob file %s mode %v, want 0600", path, info.Mode())
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if blobs != 2 {
				t.Fatalf("found %d blob files, want 2", blobs)
			}
		})
	}
}

func TestFilesystemRejectsNonDirectory(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := blob.OpenFilesystem(file); err == nil {
		t.Error("OpenFilesystem accepted a regular file")
	}
	target := filepath.Join(base, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := blob.OpenFilesystem(link); err == nil {
		t.Error("OpenFilesystem accepted a symlink")
	}
}

// Sidecars, temp files (a crashed Put's leftovers) and foreign files are
// never listed, and a failed Put leaves no file behind.
func TestFilesystemListsOnlyBlobs(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "files")
	s := openFilesystem(t, dir)
	put(t, s, "images/ab1", "x")
	if err := s.Put(t.Context(), "images/ab2", strings.NewReader("x"), 2, blob.Meta{}); !errors.Is(err, blob.ErrSizeMismatch) {
		t.Fatalf("short Put: %v, want ErrSizeMismatch", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "images", "ab1.attrs")); err != nil {
		t.Fatalf("sidecar: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "images"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"ab1", "ab1.attrs"}) {
		t.Fatalf("files after a failed Put = %q, want the blob and its sidecar", names)
	}
	for _, p := range []string{"images/ab1.18c2f0a1b2.tmp", "images/Bad", "images/a~b", "stray.attrs"} {
		if err := os.WriteFile(filepath.Join(dir, p), []byte("junk"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := listKeys(t, s); !slices.Equal(got, []string{"images/ab1"}) {
		t.Fatalf("List = %q, want [images/ab1]", got)
	}
}

// Two stores on one bucket see only their own prefix.
func TestS3PrefixIsolation(t *testing.T) {
	t.Parallel()
	cfg := s3test.Config(t)
	cfg.Prefix = "a/"
	a := openS3(t, cfg)
	cfg.Prefix = "ab/"
	ab := openS3(t, cfg)
	for _, s := range []*blob.Store{a, ab} {
		if err := s.Put(t.Context(), "k", bytes.NewReader([]byte("x")), 1, blob.Meta{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Delete(t.Context(), "k"); err != nil {
		t.Fatal(err)
	}
	if _, err := ab.Stat(t.Context(), "k"); err != nil {
		t.Fatalf("other prefix's blob: %v", err)
	}
	if keys := listKeys(t, a); len(keys) != 0 {
		t.Fatalf("List on a = %q, want none", keys)
	}
	if got := s3test.Keys(t, cfg); !slices.Equal(got, []string{"ab/k"}) {
		t.Fatalf("objects = %q, want [ab/k]", got)
	}
}

func TestS3Check(t *testing.T) {
	t.Parallel()
	cfg := s3test.Config(t)
	if err := openS3(t, cfg).Check(t.Context()); err != nil {
		t.Fatalf("Check on an empty bucket: %v", err)
	}
	missing := cfg
	missing.Bucket = "no-such-bucket"
	if err := openS3(t, missing).Check(t.Context()); err == nil || !strings.Contains(err.Error(), `"no-such-bucket"`) {
		t.Fatalf("Check on a missing bucket = %v, want an error naming it", err)
	}
	wrong := cfg
	wrong.SecretAccessKey = "wrong-secret"
	err := openS3(t, wrong).Check(t.Context())
	if err == nil || strings.Contains(err.Error(), wrong.SecretAccessKey) {
		t.Fatalf("Check with a wrong secret = %v, want an error without the secret", err)
	}
	anonymous := cfg
	anonymous.AccessKeyID, anonymous.SecretAccessKey = "", ""
	if err := openS3(t, anonymous).Check(t.Context()); err == nil {
		t.Fatal("Check without keys on a private bucket succeeded")
	}
}

// Credentials come only from the configuration: AWS environment variables
// do not sign requests.
func TestS3IgnoresEnvironmentCredentials(t *testing.T) {
	cfg := s3test.Config(t)
	t.Setenv("AWS_ACCESS_KEY_ID", cfg.AccessKeyID)
	t.Setenv("AWS_SECRET_ACCESS_KEY", cfg.SecretAccessKey)
	cfg.AccessKeyID, cfg.SecretAccessKey = "", ""
	if err := openS3(t, cfg).Check(t.Context()); err == nil {
		t.Fatal("Check without configured keys used the environment's")
	}
}

func TestOpenS3RejectsBadConfig(t *testing.T) {
	t.Parallel()
	base := blob.S3Config{Endpoint: "https://s3.example.com", Bucket: "arto"}
	cases := map[string]func(*blob.S3Config){
		"scheme":   func(c *blob.S3Config) { c.Endpoint = "ftp://s3.example.com" },
		"path":     func(c *blob.S3Config) { c.Endpoint = "https://s3.example.com/arto" },
		"bucket":   func(c *blob.S3Config) { c.Bucket = "" },
		"half key": func(c *blob.S3Config) { c.AccessKeyID = "id" },
	}
	for name, mutate := range cases {
		cfg := base
		mutate(&cfg)
		if _, err := blob.OpenS3(t.Context(), cfg); err == nil {
			t.Errorf("%s: OpenS3 accepted %+v", name, cfg)
		}
	}
	s, err := blob.OpenS3(t.Context(), base)
	if err != nil {
		t.Fatalf("OpenS3(%+v): %v", base, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}
