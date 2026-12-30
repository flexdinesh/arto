// Package s3test provides empty S3 buckets for tests. The first call uses
// ARTO_TEST_S3_URL (http://key:secret@host:port) when supplied or starts a
// throwaway versitygw server with testcontainers. Every call creates a fresh
// bucket; buckets are not removed, so point ARTO_TEST_S3_URL only at a
// disposable server.
package s3test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/testcontainers/testcontainers-go"
	tclog "github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/flexdinesh/arto/internal/blob"
)

// Image is the S3-compatible server tests run against. scripts/validation/compose.yaml
// pins the same release by digest.
const Image = "versity/versitygw:v1.12.0"

// Region is the region every test bucket uses.
const Region = "us-east-1"

const (
	accessKey = "artotest"
	secretKey = "artotestsecret"
)

// Container progress only with -v. Set before any test runs, like
// storetest: testcontainers reads the global logger on every container start.
func init() { tclog.SetDefault(verboseLogger{tclog.Default()}) }

type verboseLogger struct{ tclog.Logger }

func (l verboseLogger) Printf(format string, v ...any) {
	if flag.Parsed() && testing.Verbose() {
		l.Logger.Printf(format, v...)
	}
}

var server struct {
	once     sync.Once
	endpoint string // http://host:port
	access   string
	secret   string
	client   *s3.Client
	err      error
}

// Config returns the configuration of a fresh empty bucket.
func Config(t testing.TB) blob.S3Config {
	t.Helper()
	server.once.Do(func() { server.err = boot(context.Background()) })
	if server.err != nil {
		t.Fatalf("s3test: S3 test server: %v", server.err)
	}
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	bucket := "t-" + hex.EncodeToString(b)
	if _, err := server.client.CreateBucket(t.Context(), &s3.CreateBucketInput{Bucket: aws.String(bucket)}); err != nil {
		t.Fatalf("s3test: create bucket: %v", err)
	}
	return blob.S3Config{
		Endpoint: server.endpoint, Region: Region, Bucket: bucket,
		AccessKeyID: server.access, SecretAccessKey: server.secret,
	}
}

// Keys returns the name of every object in cfg's bucket, under any prefix,
// so a test can see what a store wrote without going through it.
func Keys(t testing.TB, cfg blob.S3Config) []string {
	t.Helper()
	server.once.Do(func() { server.err = boot(context.Background()) })
	if server.err != nil {
		t.Fatalf("s3test: S3 test server: %v", server.err)
	}
	var keys []string
	pages := s3.NewListObjectsV2Paginator(server.client, &s3.ListObjectsV2Input{Bucket: aws.String(cfg.Bucket)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(t.Context())
		if err != nil {
			t.Fatalf("s3test: list %s: %v", cfg.Bucket, err)
		}
		for _, obj := range page.Contents {
			keys = append(keys, aws.ToString(obj.Key))
		}
	}
	return keys
}

func boot(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if raw, ok := os.LookupEnv("ARTO_TEST_S3_URL"); ok {
		u, err := url.Parse(raw)
		if err != nil || u.User == nil || u.Host == "" {
			return fmt.Errorf("ARTO_TEST_S3_URL must be http(s)://key:secret@host:port")
		}
		server.endpoint = u.Scheme + "://" + u.Host
		server.access = u.User.Username()
		server.secret, _ = u.User.Password()
	} else {
		c, err := testcontainers.Run(ctx, Image,
			testcontainers.WithEnv(map[string]string{"ROOT_ACCESS_KEY": accessKey, "ROOT_SECRET_KEY": secretKey}),
			testcontainers.WithCmd("posix", "/tmp"),
			testcontainers.WithExposedPorts("7070/tcp"),
			testcontainers.WithWaitStrategy(wait.ForListeningPort("7070/tcp")),
		)
		if err != nil {
			return fmt.Errorf("start %s: %w", Image, err)
		}
		hostPort, err := c.PortEndpoint(ctx, "7070/tcp", "http")
		if err != nil {
			return fmt.Errorf("server endpoint: %w", err)
		}
		server.endpoint, server.access, server.secret = hostPort, accessKey, secretKey
	}
	server.client = s3.New(s3.Options{
		BaseEndpoint:               aws.String(server.endpoint),
		Region:                     Region,
		Credentials:                credentials.NewStaticCredentialsProvider(server.access, server.secret, ""),
		UsePathStyle:               true,
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
	return nil
}
