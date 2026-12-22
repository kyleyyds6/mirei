package storage

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"mirei/internal/config"

	"github.com/minio/minio-go/v7"
)

func TestUploadFile(t *testing.T) {
	const data = "test media\x00\xff"
	for _, tc := range []struct {
		name, file, key, contentType, wantType string
		status                                 int
	}{
		{"infer video", "media.mp4", "videos/12/video.mp4", "", "video/mp4", http.StatusOK},
		{"infer cover", "media.jpg", "videos/12/cover.jpg", "", "image/jpeg", http.StatusOK},
		{"explicit type", "media.bin", "videos/12/video.mkv", "video/x-matroska", "video/x-matroska", http.StatusOK},
		{"unknown extension", "media.unknownext", "videos/12/video.unknownext", "", "application/octet-stream", http.StatusOK},
		{"upload denied", "media.mp4", "videos/12/video.mp4", "", "video/mp4", http.StatusForbidden},
		{"missing file", "missing.mp4", "videos/12/video.mp4", "", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tc.file)
			if tc.status != 0 {
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if tc.status == 0 || r.Method != http.MethodPut || r.URL.Path != "/test-videos/"+tc.key {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if got := r.Header.Get("Content-Type"); got != tc.wantType {
					t.Errorf("Content-Type = %q, want %q", got, tc.wantType)
				}
				// MinIO 使用流式签名时，先去除每个分块的签名再比对原始内容。
				var body io.Reader = r.Body
				if r.Header.Get("X-Amz-Decoded-Content-Length") != "" {
					body = httputil.NewChunkedReader(body)
				}
				got, err := io.ReadAll(body)
				if err != nil || string(got) != data {
					t.Errorf("uploaded content = %q, err = %v, want %q", got, err, data)
				}
				w.WriteHeader(tc.status)
				if tc.status == http.StatusForbidden {
					w.Write([]byte("<Error><Code>AccessDenied</Code></Error>"))
				}
			}))
			defer server.Close()
			s, err := NewS3Storage(config.Config{
				S3Endpoint:  server.Listener.Addr().String(),
				S3Bucket:    "test-videos",
				S3Region:    "us-east-1",
				S3AccessKey: "test-access",
				S3SecretKey: "test-secret",
			})
			if err != nil {
				t.Fatal(err)
			}
			err = s.UploadFile(t.Context(), tc.key, path, tc.contentType)
			if tc.status == 0 {
				if !errors.Is(err, os.ErrNotExist) || calls.Load() != 0 {
					t.Errorf("missing file: got %v and %d requests, want ErrNotExist and no requests", err, calls.Load())
				}
				return
			}
			if calls.Load() != 1 {
				t.Errorf("got %d requests, want 1", calls.Load())
			}
			if tc.status == http.StatusForbidden {
				if minio.ToErrorResponse(err).Code != "AccessDenied" {
					t.Errorf("UploadFile() error = %v, want AccessDenied", err)
				}
			} else if err != nil {
				t.Errorf("UploadFile() unexpected error: %v", err)
			}
		})
	}
}
