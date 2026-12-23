package objectstore

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// AWS Signature Version 4 for S3, implemented with the standard library only
// (crypto/hmac, crypto/sha256). This is the whole of the "provider" dependency:
// every S3-compatible backend authenticates requests the same way, so one signer
// serves them all. Correctness is pinned by sigv4_test.go against AWS's own
// published presigned-URL example.

const (
	algorithm       = "AWS4-HMAC-SHA256"
	service         = "s3"
	emptyPayloadSHA = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	unsignedPayload = "UNSIGNED-PAYLOAD"
)

// signer carries the credentials/region used to sign requests for one backend.
type signer struct {
	region, accessKey, secretKey string
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}

// signingKey derives the SigV4 signing key for a given date/region/service.
func (s signer) signingKey(dateStamp string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+s.secretKey), []byte(dateStamp))
	kRegion := hmacSHA256(kDate, []byte(s.region))
	kService := hmacSHA256(kRegion, []byte(service))
	return hmacSHA256(kService, []byte("aws4_request"))
}

func (s signer) credentialScope(dateStamp string) string {
	return strings.Join([]string{dateStamp, s.region, service, "aws4_request"}, "/")
}

// signHeaders adds the SigV4 Authorization header (and x-amz-date /
// x-amz-content-sha256) to req, signing host + those two headers. canonicalURI is
// the AWS-encoded object path (so the signed path exactly matches what is sent),
// and payloadHash is the hex SHA-256 of the body, or the UNSIGNED-PAYLOAD sentinel.
func (s signer) signHeaders(req *http.Request, canonicalURI, payloadHash string, t time.Time) {
	amzDate := t.UTC().Format("20060102T150405Z")
	dateStamp := t.UTC().Format("20060102")

	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	host := req.URL.Host
	canonicalHeaders := "host:" + host + "\n" +
		"x-amz-content-sha256:" + payloadHash + "\n" +
		"x-amz-date:" + amzDate + "\n"
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"

	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI,
		canonicalQuery(req.URL.Query()),
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := s.credentialScope(dateStamp)
	stringToSign := strings.Join([]string{
		algorithm, amzDate, scope, sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	sig := hex.EncodeToString(hmacSHA256(s.signingKey(dateStamp), []byte(stringToSign)))
	auth := algorithm +
		" Credential=" + s.accessKey + "/" + scope +
		", SignedHeaders=" + signedHeaders +
		", Signature=" + sig
	req.Header.Set("Authorization", auth)
}

// presign builds a presigned URL (default GET) valid for expiry, signing only the
// host header — the standard S3 presigned-URL recipe.
func (s signer) presign(method, scheme, host, canonicalURI string, expiry time.Duration, t time.Time) string {
	amzDate := t.UTC().Format("20060102T150405Z")
	dateStamp := t.UTC().Format("20060102")
	scope := s.credentialScope(dateStamp)

	secs := int(expiry / time.Second)
	if secs < 1 {
		secs = 1
	}
	if secs > 7*24*3600 {
		secs = 7 * 24 * 3600
	}

	// Canonical query parameters, URI-encoded and sorted by key.
	q := map[string]string{
		"X-Amz-Algorithm":     algorithm,
		"X-Amz-Credential":    s.accessKey + "/" + scope,
		"X-Amz-Date":          amzDate,
		"X-Amz-Expires":       strconv.Itoa(secs),
		"X-Amz-SignedHeaders": "host",
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var pairs []string
	for _, k := range keys {
		pairs = append(pairs, awsURIEncode(k, true)+"="+awsURIEncode(q[k], true))
	}
	canonicalQueryString := strings.Join(pairs, "&")

	canonicalHeaders := "host:" + host + "\n"
	signedHeaders := "host"

	canonicalRequest := strings.Join([]string{
		method,
		canonicalURI,
		canonicalQueryString,
		canonicalHeaders,
		signedHeaders,
		unsignedPayload,
	}, "\n")

	stringToSign := strings.Join([]string{
		algorithm, amzDate, scope, sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	sig := hex.EncodeToString(hmacSHA256(s.signingKey(dateStamp), []byte(stringToSign)))
	return scheme + "://" + host + canonicalURI + "?" + canonicalQueryString +
		"&X-Amz-Signature=" + sig
}

// canonicalQuery renders already-parsed query values in SigV4 canonical form.
func canonicalQuery(values url.Values) string {
	if len(values) == 0 {
		return ""
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var pairs []string
	for _, k := range keys {
		vs := values[k]
		sort.Strings(vs)
		for _, v := range vs {
			pairs = append(pairs, awsURIEncode(k, true)+"="+awsURIEncode(v, true))
		}
	}
	return strings.Join(pairs, "&")
}

// awsURIEncode implements AWS's URI encoding: unreserved characters pass through,
// everything else becomes uppercase %XX. When encodeSlash is false, '/' is left
// as-is (used for object-key paths in the canonical URI).
func awsURIEncode(s string, encodeSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9',
			c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		case c == '/' && !encodeSlash:
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteString(strings.ToUpper(hex.EncodeToString([]byte{c})))
		}
	}
	return b.String()
}
