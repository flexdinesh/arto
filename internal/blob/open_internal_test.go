package blob

import (
	"net/url"
	"testing"
)

func TestS3Addressing(t *testing.T) {
	t.Parallel()
	cases := []struct {
		endpoint, bucket string
		virtual          bool
		region           string
	}{
		{"https://s3.eu-west-1.amazonaws.com", "arto", true, "eu-west-1"},
		{"https://s3-us-west-2.amazonaws.com", "arto", true, "us-west-2"},
		{"https://s3.dualstack.ap-southeast-2.amazonaws.com", "arto", true, "ap-southeast-2"},
		{"https://s3-fips.us-gov-west-1.amazonaws.com", "arto", true, "us-gov-west-1"},
		{"https://s3.amazonaws.com", "arto", true, "us-east-1"},
		{"https://s3.eu-west-1.amazonaws.com", "my.bucket", false, "eu-west-1"},
		{"https://storage.googleapis.com", "arto", true, "us-east-1"},
		{"https://acct.r2.cloudflarestorage.com", "arto", false, "us-east-1"},
		{"http://minio:9000", "arto", false, "us-east-1"},
		{"http://s3:7070", "arto", false, "us-east-1"},
	}
	for _, c := range cases {
		u, err := url.Parse(c.endpoint)
		if err != nil {
			t.Fatal(err)
		}
		if got := virtualHosted(u, c.bucket); got != c.virtual {
			t.Errorf("virtualHosted(%s, %s) = %v, want %v", c.endpoint, c.bucket, got, c.virtual)
		}
		if got := awsRegion(u.Hostname()); got != c.region {
			t.Errorf("awsRegion(%s) = %q, want %q", u.Hostname(), got, c.region)
		}
	}
}
