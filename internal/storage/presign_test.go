package storage

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"mirei/internal/config"
)

var _ ObjectStorage = (*S3Storage)(nil)

func TestPresignGet(t *testing.T) {
	cfg := config.Config{
		S3Endpoint: "127.0.0.1:9000", S3Bucket: "test-videos",
		S3AccessKey: "test-access", S3SecretKey: "test-secret",
		S3UseSSL: true, S3Region: "eu-west-1",
	}
	s, err := NewS3Storage(cfg)
	if err != nil {
		t.Fatal(err)
	}
	const key = "videos/12/封面 + #1.jpg"
	raw, err := s.PresignGet(t.Context(), key, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal("invalid presigned URL")
	}
	if u.Scheme != "https" || u.Host != cfg.S3Endpoint || u.Path != "/"+cfg.S3Bucket+"/"+key {
		t.Error("unexpected presigned endpoint or object path")
	}
	q := u.Query()
	if q.Get("X-Amz-Expires") != "900" || q.Get("X-Amz-Signature") == "" ||
		!strings.HasSuffix(q.Get("X-Amz-Credential"), "/eu-west-1/s3/aws4_request") {
		t.Error("missing signature or incorrect region or expiration")
	}
	for _, tc := range []struct {
		name, key string
		expiry    time.Duration
	}{
		{"empty key", "", time.Minute},
		{"zero expiry", key, 0},
		{"over seven days", key, 7*24*time.Hour + time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.PresignGet(t.Context(), tc.key, tc.expiry)
			if err == nil || got != "" {
				t.Error("want an error and an empty URL")
			}
		})
	}
}
