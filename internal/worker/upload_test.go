package worker

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"mirei/internal/storage"
)

func TestMediaContentType(t *testing.T) {
	for _, tc := range []struct{ ext, want string }{
		{".mp4", "video/mp4"},
		{".webm", "video/webm"},
		{".mkv", "video/x-matroska"},
		{".mov", "video/quicktime"},
		{".jpg", "image/jpeg"},
		{".jpeg", "image/jpeg"},
		{".png", "image/png"},
		{".webp", "image/webp"},
		{".unknown", "application/octet-stream"},
		{"", "application/octet-stream"},
	} {
		for _, ext := range []string{tc.ext, strings.ToUpper(tc.ext)} {
			if got := mediaContentType(ext); got != tc.want {
				t.Errorf("mediaContentType(%q) = %q, want %q", ext, got, tc.want)
			}
		}
	}
}

type uploadStorage struct {
	storage.ObjectStorage
	upload func(context.Context, string, string, string) error
}

func (s *uploadStorage) UploadFile(ctx context.Context, key, path, contentType string) error {
	return s.upload(ctx, key, path, contentType)
}

func TestUploadMedia(t *testing.T) {
	denied := errors.New("upload denied")
	for _, tc := range []struct {
		kind, file, key, contentType string
		err                          error
	}{
		{"video", "media.MP4", "videos/12/video.mp4", "video/mp4", nil},
		{"cover", "media.WeBp", "videos/12/cover.webp", "image/webp", nil},
		{"video", "media.mkv", "videos/12/video.mkv", "video/x-matroska", denied},
		{"cover", "media.jpeg", "videos/12/cover.jpeg", "image/jpeg", denied},
	} {
		t.Run(tc.file, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "归档 12", tc.file)
			calls := 0
			s := &uploadStorage{upload: func(_ context.Context, key, file, contentType string) error {
				calls++
				if key != tc.key || file != path || contentType != tc.contentType {
					t.Errorf("UploadFile got (%q, %q, %q), want (%q, %q, %q)",
						key, file, contentType, tc.key, path, tc.contentType)
				}
				return tc.err
			}}
			w := &Worker{storage: s}
			got, err := w.uploadMedia(t.Context(), 12, tc.kind, path)
			if calls != 1 {
				t.Errorf("UploadFile called %d times, want once", calls)
			}
			if tc.err != nil {
				if got != "" || !errors.Is(err, tc.err) || !strings.Contains(err.Error(), tc.kind) {
					t.Errorf("got %q, %v, want empty key and wrapped %s upload error", got, err, tc.kind)
				}
			} else if got != tc.key || err != nil {
				t.Errorf("got %q, %v, want %q, nil", got, err, tc.key)
			}
		})
	}
}
