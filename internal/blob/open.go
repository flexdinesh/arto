package blob

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	gcblob "gocloud.dev/blob"
	"gocloud.dev/blob/fileblob"
	"gocloud.dev/blob/memblob"
	"gocloud.dev/blob/s3blob"
)

// OpenFilesystem opens a store in the directory dir (gocloud fileblob). It
// creates dir when missing and makes it owner-only (0700), as are the
// directories under it; blob files are 0600. Each blob is a file at its key
// with a JSON ".attrs" sidecar holding its content type. A Put writes a
// "<key>.<hex>.tmp" file beside the target and renames it into place, so it
// replaces atomically. Nothing is fsynced: a power loss shortly after a Put
// can lose the blob. A crash mid-Put can strand a temp file, which List
// never yields. One key cannot be both a blob and another key's parent
// ("a" and "a/b").
func OpenFilesystem(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("blob: filesystem directory is required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("blob: create %s: %w", dir, err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, fmt.Errorf("blob: check %s: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("blob: %s must be a directory, not a file or symlink", dir)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("blob: make %s owner-only: %w", dir, err)
	}
	b, err := fileblob.OpenBucket(dir, &fileblob.Options{DirFileMode: 0o700, NoTempDir: true})
	if err != nil {
		return nil, fmt.Errorf("blob: open %s: %w", dir, err)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	return &Store{bucket: b, name: fmt.Sprintf("filesystem %q", abs), beforeWrite: ownerOnlyFile}, nil
}

// ownerOnlyFile makes the file fileblob is about to write owner-only.
func ownerOnlyFile(as func(any) bool) error {
	var f *os.File
	if !as(&f) {
		return nil
	}
	return f.Chmod(0o600)
}

// OpenMemory opens an empty in-process store (gocloud memblob). Its blobs
// are gone when the process exits.
func OpenMemory() *Store {
	return &Store{bucket: memblob.OpenBucket(nil), name: "memory"}
}

// S3Config locates an S3-compatible bucket. Endpoint is an http(s) URL
// without a path. An empty Region is taken from an AWS endpoint's host name,
// else us-east-1 (which MinIO, R2 and most S3-compatible services accept).
// Without keys requests are anonymous; credentials are never read from the
// environment, shared files or instance metadata.
type S3Config struct {
	Endpoint        string
	Region          string
	Bucket          string
	Prefix          string
	AccessKeyID     string
	SecretAccessKey string
}

// OpenS3 opens a store in an S3-compatible bucket (gocloud s3blob on
// aws-sdk-go-v2) without contacting the server; Check does that. Blob key k
// is the object prefix+k; a non-empty prefix gets a trailing '/' when it has
// none. The bucket is addressed virtual-hosted for AWS and Google endpoints
// and path-style for every other endpoint (MinIO, R2, self-hosted servers).
// The content type is kept in the object's user metadata, so an empty one
// round-trips.
func OpenS3(ctx context.Context, cfg S3Config) (*Store, error) {
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.Trim(u.Path, "/") != "" || u.User != nil {
		return nil, fmt.Errorf("blob: S3 endpoint %q must be an http(s) URL without a path", cfg.Endpoint)
	}
	if cfg.Bucket == "" {
		return nil, errors.New("blob: S3 bucket is required")
	}
	if (cfg.AccessKeyID == "") != (cfg.SecretAccessKey == "") {
		return nil, errors.New("blob: S3 access key id and secret access key must be set together")
	}
	endpoint := u.Scheme + "://" + u.Host
	var creds aws.CredentialsProvider = aws.AnonymousCredentials{}
	if cfg.AccessKeyID != "" {
		creds = credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, "")
	}
	region := cfg.Region
	if region == "" {
		region = awsRegion(u.Hostname())
	}
	client := s3.New(s3.Options{
		BaseEndpoint: aws.String(endpoint),
		Region:       region,
		Credentials:  creds,
		UsePathStyle: !virtualHosted(u, cfg.Bucket),
		// Checksums only when an operation requires them: many
		// S3-compatible services reject the SDK's default trailing checksums.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
	b, err := s3blob.OpenBucket(ctx, client, cfg.Bucket, &s3blob.Options{
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
	})
	if err != nil {
		return nil, fmt.Errorf("blob: open S3 bucket %q: %w", cfg.Bucket, err)
	}
	if prefix := cfg.Prefix; prefix != "" {
		if !strings.HasSuffix(prefix, "/") {
			prefix += "/"
		}
		b = gcblob.PrefixedBucket(b, prefix)
	}
	return &Store{bucket: b, name: fmt.Sprintf("bucket %q at %s", cfg.Bucket, endpoint)}, nil
}

// virtualHosted reports whether the bucket is addressed as bucket.host: only
// on AWS and Google endpoints, and not for a dotted bucket over https (its
// host name would not match the certificate).
func virtualHosted(u *url.URL, bucket string) bool {
	host := u.Hostname()
	if u.Scheme == "https" && strings.Contains(bucket, ".") {
		return false
	}
	return host == "amazonaws.com" || strings.HasSuffix(host, ".amazonaws.com") ||
		host == "amazonaws.com.cn" || strings.HasSuffix(host, ".amazonaws.com.cn") ||
		host == "storage.googleapis.com"
}

// awsRegionHost matches regional AWS S3 hosts: s3.<region>.amazonaws.com,
// s3-<region>.amazonaws.com and their dualstack and FIPS forms.
var awsRegionHost = regexp.MustCompile(`^s3(?:-fips)?[.-](?:dualstack\.)?([a-z]{2}(?:-[a-z]+)+-\d+)\.amazonaws\.com(?:\.cn)?$`)

// awsRegion returns the region an AWS endpoint names, else us-east-1.
func awsRegion(host string) string {
	if m := awsRegionHost.FindStringSubmatch(host); m != nil {
		return m[1]
	}
	return "us-east-1"
}
