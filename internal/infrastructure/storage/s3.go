package storage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// emptyPayloadHash is sha256(""), the payload hash for bodyless requests.
const emptyPayloadHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// S3 stores content-addressed objects in an S3-compatible bucket using
// path-style requests and AWS Signature Version 4. It deliberately depends
// only on net/http so every S3-compatible server (AWS, MinIO, Ceph, ...)
// works without shipping a vendor SDK.
type S3 struct {
	endpoint  *url.URL
	bucket    string
	region    string
	accessKey string
	secretKey string
	client    *http.Client
	now       func() time.Time
}

// NewS3 validates the S3 settings and returns the driver.
func NewS3(cfg S3Config) (*S3, error) {
	rawEndpoint := strings.TrimSpace(cfg.Endpoint)
	if rawEndpoint == "" {
		return nil, fmt.Errorf("storage: S3_ENDPOINT is required when STORAGE_DRIVER=s3 (for example http://localhost:9000)")
	}
	endpoint, err := url.Parse(rawEndpoint)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return nil, fmt.Errorf("storage: invalid S3_ENDPOINT %q: want an http(s) URL with a host", cfg.Endpoint)
	}
	if strings.TrimSpace(cfg.Bucket) == "" {
		return nil, fmt.Errorf("storage: S3_BUCKET is required when STORAGE_DRIVER=s3")
	}
	if strings.TrimSpace(cfg.AccessKey) == "" || strings.TrimSpace(cfg.SecretKey) == "" {
		return nil, fmt.Errorf("storage: S3_ACCESS_KEY and S3_SECRET_KEY are required when STORAGE_DRIVER=s3")
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = "us-east-1"
	}
	return &S3{
		endpoint:  endpoint,
		bucket:    strings.TrimSpace(cfg.Bucket),
		region:    region,
		accessKey: strings.TrimSpace(cfg.AccessKey),
		secretKey: cfg.SecretKey,
		client:    &http.Client{Timeout: 2 * time.Minute},
		now:       time.Now,
	}, nil
}

// Put stores data and returns its content-addressed key.
func (s *S3) Put(ctx context.Context, data []byte) (string, error) {
	key := sha256Key(data)
	resp, err := s.do(ctx, http.MethodPut, s.objectPath(key), "", data)
	if err != nil {
		return "", err
	}
	defer drainClose(resp)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", s3StatusError("put", resp)
	}
	return key, nil
}

// Get opens a stored object for reading.
func (s *S3) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if !keyPattern.MatchString(key) {
		return nil, fmt.Errorf("storage: invalid key %q", key)
	}
	resp, err := s.do(ctx, http.MethodGet, s.objectPath(key), "", nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		drainClose(resp)
		return nil, fmt.Errorf("storage: object %s: %w", key, fs.ErrNotExist)
	}
	if resp.StatusCode != http.StatusOK {
		defer drainClose(resp)
		return nil, s3StatusError("get", resp)
	}
	return resp.Body, nil
}

// Delete removes an object. A missing object is not an error so deletes stay
// idempotent.
func (s *S3) Delete(ctx context.Context, key string) error {
	if !keyPattern.MatchString(key) {
		return fmt.Errorf("storage: invalid key %q", key)
	}
	resp, err := s.do(ctx, http.MethodDelete, s.objectPath(key), "", nil)
	if err != nil {
		return err
	}
	defer drainClose(resp)
	if resp.StatusCode == http.StatusNotFound || (resp.StatusCode >= 200 && resp.StatusCode <= 299) {
		return nil
	}
	return s3StatusError("delete", resp)
}

// List enumerates every content-addressed object in the bucket, following
// ListObjectsV2 continuation tokens. Objects that do not look like our keys
// are ignored so a shared bucket is never garbage-collected by mistake.
func (s *S3) List(ctx context.Context) ([]ObjectInfo, error) {
	out := []ObjectInfo{}
	token := ""
	for page := 0; ; page++ {
		if page >= maxListPages {
			return nil, fmt.Errorf("storage: s3 list exceeded %d pages", maxListPages)
		}
		query := map[string]string{"list-type": "2"}
		if token != "" {
			query["continuation-token"] = token
		}
		resp, err := s.do(ctx, http.MethodGet, s.bucketPath(), encodeQuery(query), nil)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			defer drainClose(resp)
			return nil, s3StatusError("list", resp)
		}
		var result listBucketResult
		err = xml.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&result)
		drainClose(resp)
		if err != nil {
			return nil, fmt.Errorf("storage: s3 list response: %w", err)
		}
		for _, obj := range result.Contents {
			// Our objects are sharded (<aa>/<bb>/<sha256>); the metadata key
			// is the digest, so take the last path segment.
			key := obj.Key
			if i := strings.LastIndexByte(key, '/'); i >= 0 {
				key = key[i+1:]
			}
			if !keyPattern.MatchString(key) {
				continue
			}
			out = append(out, ObjectInfo{Key: key, Size: obj.Size, Modified: obj.LastModified})
		}
		if !result.IsTruncated {
			return out, nil
		}
		if result.NextContinuationToken == "" {
			return nil, fmt.Errorf("storage: s3 list truncated without a continuation token")
		}
		token = result.NextContinuationToken
	}
}

const maxListPages = 10000

type listBucketResult struct {
	Contents []struct {
		Key          string    `xml:"Key"`
		Size         int64     `xml:"Size"`
		LastModified time.Time `xml:"LastModified"`
	} `xml:"Contents"`
	IsTruncated           bool   `xml:"IsTruncated"`
	NextContinuationToken string `xml:"NextContinuationToken"`
}

// objectPath is the path-style object path, sharded like the local driver.
func (s *S3) objectPath(key string) string {
	return "/" + s.bucket + "/" + key[0:2] + "/" + key[2:4] + "/" + key
}

func (s *S3) bucketPath() string { return "/" + s.bucket }

// do signs and executes one request. path is appended to any base path in the
// endpoint; query is the already percent-encoded query string.
func (s *S3) do(ctx context.Context, method, path, query string, body []byte) (*http.Response, error) {
	u := *s.endpoint
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawPath = ""
	u.RawQuery = query

	payloadHash := sha256Hex(body)
	now := s.now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")

	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("storage: s3 request: %w", err)
	}
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)
	if len(body) > 0 {
		req.ContentLength = int64(len(body))
	}

	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalHeaders := "host:" + u.Host + "\n" +
		"x-amz-content-sha256:" + payloadHash + "\n" +
		"x-amz-date:" + amzDate + "\n"
	canonicalRequest := strings.Join([]string{
		method,
		canonicalURI(&u),
		canonicalQuery(query),
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")
	scope := dateStamp + "/" + s.region + "/s3/aws4_request"
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")
	signature := hex.EncodeToString(hmacSHA256(s.signingKey(dateStamp), stringToSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+s.accessKey+"/"+scope+
		", SignedHeaders="+signedHeaders+", Signature="+signature)

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("storage: s3 %s: %w", method, err)
	}
	return resp, nil
}

func (s *S3) signingKey(dateStamp string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+s.secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, s.region)
	kService := hmacSHA256(kRegion, "s3")
	return hmacSHA256(kService, "aws4_request")
}

// canonicalURI is the URI-encoded path with slashes preserved.
func canonicalURI(u *url.URL) string {
	path := u.EscapedPath()
	if path == "" {
		return "/"
	}
	return path
}

// canonicalQuery re-encodes a query string with AWS's RFC 3986 rules and
// sorts the parameters.
func canonicalQuery(raw string) string {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return raw
	}
	pairs := make([]string, 0, len(values))
	for key, vals := range values {
		sort.Strings(vals)
		for _, val := range vals {
			pairs = append(pairs, awsEncode(key)+"="+awsEncode(val))
		}
	}
	sort.Strings(pairs)
	return strings.Join(pairs, "&")
}

func encodeQuery(values map[string]string) string {
	pairs := make([]string, 0, len(values))
	for key, val := range values {
		pairs = append(pairs, awsEncode(key)+"="+awsEncode(val))
	}
	sort.Strings(pairs)
	return strings.Join(pairs, "&")
}

// awsEncode percent-encodes everything except the RFC 3986 unreserved set.
func awsEncode(value string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexDigits[c>>4])
		b.WriteByte(hexDigits[c&15])
	}
	return b.String()
}

func hmacSHA256(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	_, _ = h.Write([]byte(data))
	return h.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func sha256Key(data []byte) string { return sha256Hex(data) }

func drainClose(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
}

// s3StatusError includes a bounded response snippet but never request
// credentials.
func s3StatusError(op string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	detail := strings.TrimSpace(string(body))
	if len(detail) > 300 {
		detail = detail[:300]
	}
	if detail == "" {
		return fmt.Errorf("storage: s3 %s failed: %s", op, resp.Status)
	}
	return fmt.Errorf("storage: s3 %s failed: %s: %s", op, resp.Status, detail)
}
