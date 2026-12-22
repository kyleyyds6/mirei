package storage

import (
	"context"
	"encoding/xml"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"mirei/internal/config"

	"github.com/minio/minio-go/v7"
)

func TestNewS3Storage(t *testing.T) {
	for _, tc := range []struct {
		scheme string
		secure bool
	}{
		{"http", false},
		{"https", true},
	} {
		t.Run(tc.scheme, func(t *testing.T) {
			cfg := config.Config{
				S3Endpoint:  "127.0.0.1:9000",
				S3Bucket:    "test-videos",
				S3Region:    "eu-west-1",
				S3UseSSL:    tc.secure,
				S3AccessKey: "test-access",
				S3SecretKey: "test-secret",
			}
			s, err := NewS3Storage(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if s == nil || s.client == nil {
				t.Fatal("expected initialized S3 client")
			}
			if s.bucket != cfg.S3Bucket {
				t.Errorf("bucket = %q, want %q", s.bucket, cfg.S3Bucket)
			}
			endpoint := s.client.EndpointURL()
			if endpoint.Host != cfg.S3Endpoint || endpoint.Scheme != tc.scheme {
				t.Errorf("endpoint = %v, want %s://%s", endpoint, tc.scheme, cfg.S3Endpoint)
			}

			// 显式指定区域后，SDK 无需发起网络请求即可返回区域。
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			region, err := s.client.GetBucketLocation(ctx, cfg.S3Bucket)
			if err != nil || region != cfg.S3Region {
				t.Errorf("GetBucketLocation() = %q, %v, want %q, nil", region, err, cfg.S3Region)
			}
		})
	}
}

func TestEnsureBucket(t *testing.T) {
	const region = "eu-west-1"
	for _, tc := range []struct {
		name                  string
		headStatus, putStatus int
		wantError             string
	}{
		{"already exists", http.StatusOK, 0, ""},
		{"create missing bucket", http.StatusNotFound, http.StatusOK, ""},
		{"lookup denied", http.StatusForbidden, 0, "AccessDenied"},
		{"creation denied", http.StatusNotFound, http.StatusForbidden, "AccessDenied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				if strings.TrimSuffix(r.URL.Path, "/") != "/test-videos" || r.URL.RawQuery != "" {
					t.Errorf("unexpected bucket target: %s", r.URL)
				}
				if !strings.Contains(r.Header.Get("Authorization"), "/"+region+"/s3/aws4_request") {
					t.Errorf("expected S3 request signed for %s", region)
				}
				if n == 1 && r.Method == http.MethodHead {
					w.WriteHeader(tc.headStatus)
					return
				}
				if n != 2 || tc.putStatus == 0 || r.Method != http.MethodPut {
					t.Errorf("unexpected request #%d: %s %s", n, r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if acl := r.Header.Get("X-Amz-Acl"); acl != "" && acl != "private" {
					t.Errorf("unexpected ACL %q", acl)
				}
				var body struct{ LocationConstraint string }
				if err := xml.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode bucket configuration: %v", err)
				} else if body.LocationConstraint != region {
					t.Errorf("LocationConstraint = %q, want %q", body.LocationConstraint, region)
				}
				w.WriteHeader(tc.putStatus)
				if tc.putStatus == http.StatusForbidden {
					w.Write([]byte("<Error><Code>AccessDenied</Code></Error>"))
				}
			}))
			defer server.Close()

			s, err := NewS3Storage(config.Config{
				S3Endpoint:  server.Listener.Addr().String(),
				S3Bucket:    "test-videos",
				S3Region:    region,
				S3AccessKey: "test-access",
				S3SecretKey: "test-secret",
			})
			if err != nil {
				t.Fatal(err)
			}
			err = s.EnsureBucket(t.Context())
			if tc.wantError == "" {
				if err != nil {
					t.Errorf("EnsureBucket() unexpected error: %v", err)
				}
			} else if minio.ToErrorResponse(err).Code != tc.wantError {
				t.Errorf("EnsureBucket() error = %v, want %s", err, tc.wantError)
			}
			wantCalls := int32(1)
			if tc.putStatus != 0 {
				wantCalls++
			}
			if got := calls.Load(); got != wantCalls {
				t.Errorf("got %d requests, want %d", got, wantCalls)
			}
		})
	}
}

func TestEnsureBucketExpiredContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected %s request after deadline", r.Method)
		w.WriteHeader(http.StatusBadRequest)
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
	ctx, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	if err := s.EnsureBucket(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("EnsureBucket() error = %v, want context.DeadlineExceeded", err)
	}
}

func TestNewS3StorageInvalidEndpoint(t *testing.T) {
	_, err := NewS3Storage(config.Config{S3Endpoint: "127.0.0.1:9000/invalid-path"})
	if err == nil {
		t.Fatal("expected an error for endpoint containing a path")
	}
}
