package objectstore

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestPresignAWSExample pins the SigV4 presign against AWS's own published
// example (S3 "GET Object" presigned URL), proving the signer matches Amazon's
// reference bit-for-bit. Source: AWS "Signature Calculations ... Query String
// Parameters" example.
//
//	bucket   examplebucket (virtual-hosted → examplebucket.s3.amazonaws.com)
//	key      test.txt
//	key id   AKIAIOSFODNN7EXAMPLE
//	secret   wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY
//	region   us-east-1, service s3
//	time     20130524T000000Z, expires 86400
//	expected X-Amz-Signature=aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404
func TestPresignAWSExample(t *testing.T) {
	s := signer{
		region:    "us-east-1",
		accessKey: "AKIAIOSFODNN7EXAMPLE",
		secretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
	}
	ts := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	url := s.presign(http.MethodGet, "https", "examplebucket.s3.amazonaws.com", "/test.txt", 86400*time.Second, ts)

	const wantSig = "aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404"
	if !strings.Contains(url, "X-Amz-Signature="+wantSig) {
		t.Fatalf("presigned URL signature mismatch.\n got: %s\nwant signature: %s", url, wantSig)
	}
	for _, must := range []string{
		"X-Amz-Algorithm=AWS4-HMAC-SHA256",
		"X-Amz-Credential=AKIAIOSFODNN7EXAMPLE%2F20130524%2Fus-east-1%2Fs3%2Faws4_request",
		"X-Amz-Date=20130524T000000Z",
		"X-Amz-Expires=86400",
		"X-Amz-SignedHeaders=host",
	} {
		if !strings.Contains(url, must) {
			t.Fatalf("presigned URL missing %q.\n got: %s", must, url)
		}
	}
}

func TestAWSURIEncode(t *testing.T) {
	cases := []struct {
		in          string
		encodeSlash bool
		want        string
	}{
		{"test.txt", true, "test.txt"},
		{"a/b", false, "a/b"},
		{"a/b", true, "a%2Fb"},
		{"a b", true, "a%20b"},
		{"x+y", true, "x%2By"},
		{"keep-_.~", true, "keep-_.~"},
	}
	for _, c := range cases {
		if got := awsURIEncode(c.in, c.encodeSlash); got != c.want {
			t.Fatalf("awsURIEncode(%q, %v) = %q, want %q", c.in, c.encodeSlash, got, c.want)
		}
	}
}

func TestDisabledStore(t *testing.T) {
	st, err := New(Config{}) // nothing configured
	if err != nil {
		t.Fatalf("New(empty) err=%v", err)
	}
	if st.Enabled() || st.Provider() != "disabled" {
		t.Fatalf("expected disabled store, got enabled=%v provider=%s", st.Enabled(), st.Provider())
	}
	if err := st.Put(nil, PutInput{Key: "k"}); err != ErrDisabled {
		t.Fatalf("Put on disabled = %v, want ErrDisabled", err)
	}
}

func TestLocateAddressing(t *testing.T) {
	// Path-style (MinIO/R2).
	ps, _ := newS3Store(Config{Endpoint: "http://localhost:9000", Region: "us-east-1",
		AccessKey: "k", SecretKey: "s", Bucket: "business-lens", PathStyle: true})
	host, _, uri := ps.(*s3Store).locate("exports/report.csv")
	if host != "localhost:9000" || uri != "/business-lens/exports/report.csv" {
		t.Fatalf("path-style locate = %s %s", host, uri)
	}
	// Virtual-hosted (AWS).
	vh, _ := newS3Store(Config{Endpoint: "https://s3.amazonaws.com", Region: "us-east-1",
		AccessKey: "k", SecretKey: "s", Bucket: "examplebucket", PathStyle: false})
	host, _, uri = vh.(*s3Store).locate("test.txt")
	if host != "examplebucket.s3.amazonaws.com" || uri != "/test.txt" {
		t.Fatalf("vhost locate = %s %s", host, uri)
	}
}
