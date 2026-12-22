package handler

import (
	"testing"
	"time"

	"mirei/internal/repo"
	"mirei/internal/storage"
)

func TestNewVideoHandler(t *testing.T) {
	r := &struct{ repo.VideoRepository }{}
	s := &struct{ storage.ObjectStorage }{}
	const ttl = 7 * time.Minute

	h := NewVideoHandler(r, s, ttl)
	if h == nil {
		t.Fatal("NewVideoHandler returned nil")
	}
	if h.repo != r || h.storage != s {
		t.Error("handler did not preserve the injected repository and storage")
	}
	if h.presignTTL != ttl {
		t.Errorf("presignTTL = %v, want %v", h.presignTTL, ttl)
	}
}

func TestValidateVideoURL(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"https", "https://example.com/video", "https://example.com/video"},
		{"http with port", "http://example.com:8080/video", "http://example.com:8080/video"},
		{"trim and preserve query", " \thttps://example.com/watch?v=a%2Fb&list=12 \n", "https://example.com/watch?v=a%2Fb&list=12"},
		{"IPv6", "https://[2001:db8::1]:8443/video", "https://[2001:db8::1]:8443/video"},
		{"empty", "", ""},
		{"whitespace", " \t\n", ""},
		{"file scheme", "file:///video.mp4", ""},
		{"javascript scheme", "javascript:alert(1)", ""},
		{"ftp scheme", "ftp://example.com/video", ""},
		{"missing host", "https:///video", ""},
		{"port only", "https://:8080/video", ""},
		{"relative path", "/watch?v=1", ""},
		{"missing scheme", "example.com/watch", ""},
		{"invalid escape", "https://example.com/%ZZ", ""},
		{"invalid port", "http://example.com:abc/video", ""},
		{"space in host", "https://bad host/video", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := validateVideoURL(tc.raw)
			if tc.want == "" {
				if err == nil || got != "" {
					t.Errorf("validateVideoURL(%q) = %q, %v, want empty URL and error", tc.raw, got, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("validateVideoURL(%q) = %q, %v, want %q, nil", tc.raw, got, err, tc.want)
			}
		})
	}
}
