package app

import (
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexdinesh/arto/internal/blob/s3test"
	"github.com/flexdinesh/arto/internal/config"
)

// s3Files is [storage.files] on a fresh test bucket.
func s3Files(t *testing.T) config.Files {
	t.Helper()
	c := s3test.Config(t)
	return config.Files{
		Backend: config.FilesS3, Endpoint: c.Endpoint, Region: c.Region, Bucket: c.Bucket, Prefix: "media/",
		AccessKeyID: config.NewSecret(c.AccessKeyID), SecretAccessKey: config.NewSecret(c.SecretAccessKey),
	}
}

// Every entry point accepts the S3 files backend, and startup fails, without
// leaking the secret, when the bucket cannot be listed.
func TestFilesS3(t *testing.T) {
	t.Parallel()
	files := s3Files(t)
	deployed := deployedConfigOn(t, "127.0.0.1:0", sqliteData(t), "http://localhost", "t")
	deployed.Storage.Files = files
	local := localConfig(filepath.Join(t.TempDir(), "local", "arto.db"))
	local.Storage.Files = files
	if err := CheckDeployed(deployed); err != nil {
		t.Errorf("CheckDeployed = %v", err)
	}
	if err := CheckLocal(local); err != nil {
		t.Errorf("CheckLocal = %v", err)
	}
	_, closeLocal, err := OpenLocal(t.Context(), local, LocalOptions{})
	if err != nil {
		t.Fatalf("OpenLocal = %v", err)
	}
	closeLocal()

	deployed.Storage.Files.Bucket = "no-such-bucket"
	_, err = New(t.Context(), deployed, "test", slog.New(slog.DiscardHandler))
	if err == nil || !strings.Contains(err.Error(), `"no-such-bucket"`) || strings.Contains(err.Error(), files.SecretAccessKey.Reveal()) {
		t.Errorf("New with a missing bucket = %v, want an error naming it without the secret", err)
	}
}
