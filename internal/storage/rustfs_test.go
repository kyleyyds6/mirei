package storage

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirei/internal/config"

	"github.com/minio/minio-go/v7"
)

// 加载本地 .env 后，设置 MIREI_TEST_RUSTFS=1 启用。仅操作独立的临时桶。
func TestRustFSPrivateVideo(t *testing.T) {
	if os.Getenv("MIREI_TEST_RUSTFS") != "1" {
		t.Skip("set MIREI_TEST_RUSTFS=1 to test local RustFS")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.S3Endpoint != "127.0.0.1:9000" && cfg.S3Endpoint != "localhost:9000" {
		t.Fatal("expected local RustFS on port 9000")
	}
	cfg.S3Bucket = "mirei-test-" + strings.ToLower(rand.Text())
	s, err := NewS3Storage(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if exists, err := s.client.BucketExists(ctx, s.bucket); err != nil || exists {
		t.Fatalf("expected unused test bucket, exists=%t, err=%v", exists, err)
	}
	if err := s.EnsureBucket(ctx); err != nil {
		t.Fatal(err)
	}
	const key = "videos/12/video.mp4"
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{}); err != nil {
			t.Errorf("remove test object in %s: %v", s.bucket, err)
		}
		if err := s.client.RemoveBucket(ctx, s.bucket); err != nil {
			t.Fatalf("remove test bucket %s: %v", s.bucket, err)
		}
		if exists, err := s.client.BucketExists(ctx, s.bucket); err != nil || exists {
			t.Fatalf("verify cleanup of %s: exists=%t, err=%v", s.bucket, exists, err)
		}
		t.Log("test object removed and bucket absence verified")
	})
	if err := s.EnsureBucket(ctx); err != nil {
		t.Fatalf("existing bucket: %v", err)
	}
	const sample = "\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp42"
	path := filepath.Join(t.TempDir(), "media.mp4")
	if err := os.WriteFile(path, []byte(sample), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.UploadFile(ctx, key, path, ""); err != nil {
		t.Fatal(err)
	}
	signed, err := s.PresignGet(ctx, key, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := url.Parse(signed)
	if err != nil || plain.Host != cfg.S3Endpoint || plain.Path != "/"+s.bucket+"/"+key {
		t.Fatal("unexpected presigned URL")
	}
	plain.RawQuery = ""
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	for _, tc := range []struct {
		name, target, byteRange string
		status                  int
		want                    string
	}{
		{"anonymous", plain.String(), "", http.StatusForbidden, ""},
		{"signed", signed, "", http.StatusOK, sample},
		{"range", signed, "bytes=4-11", http.StatusPartialContent, sample[4:12]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, tc.target, nil)
			if err != nil {
				t.Fatal("invalid GET request")
			}
			if tc.byteRange != "" {
				req.Header.Set("Range", tc.byteRange)
			}
			resp, err := client.Do(req)
			if err != nil {
				if e, ok := err.(*url.Error); ok {
					err = e.Err
				}
				t.Fatal(err)
			}
			defer resp.Body.Close()
			t.Logf("HTTP %d", resp.StatusCode)
			if resp.StatusCode != tc.status {
				t.Fatalf("want HTTP %d", tc.status)
			}
			if tc.status == http.StatusForbidden {
				return
			}
			if got := resp.Header.Get("Content-Type"); got != "video/mp4" {
				t.Errorf("Content-Type = %q, want video/mp4", got)
			}
			if tc.byteRange != "" {
				want := fmt.Sprintf("bytes 4-11/%d", len(sample))
				if got := resp.Header.Get("Content-Range"); got != want {
					t.Errorf("Content-Range = %q, want %q", got, want)
				}
			}
			data, err := io.ReadAll(io.LimitReader(resp.Body, int64(len(sample)+1)))
			if err != nil || string(data) != tc.want {
				t.Errorf("download mismatch, got %d bytes, err=%v", len(data), err)
			}
		})
	}
}
