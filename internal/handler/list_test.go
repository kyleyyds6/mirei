package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mirei/internal/model"
	"mirei/internal/repo"
	"mirei/internal/storage"
)

type listRepo struct {
	repo.VideoRepository
	videos []model.Video
	err    error
	calls  int
}

func (r *listRepo) List(context.Context) ([]model.Video, error) {
	r.calls++
	return r.videos, r.err
}

type listStorage struct {
	storage.ObjectStorage
	sign func(string, time.Duration) (string, error)
}

func (s *listStorage) PresignGet(_ context.Context, key string, expiry time.Duration) (string, error) {
	return s.sign(key, expiry)
}

func TestListVideos(t *testing.T) {
	mode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(mode) })

	const ttl = 7 * time.Minute
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	videos := []model.Video{
		{ID: 9, Status: model.StatusReady, CoverKey: "first.webp", Title: "旅行 🎬"},
		{ID: 8, Status: model.StatusReady, CoverKey: "broken.jpg"},
		{ID: 7, Status: model.StatusReady},
		{ID: 6, Status: model.StatusQueued, CoverKey: "ignored.png"},
		{ID: 5, Status: model.StatusDownloading, CoverKey: "ignored.png"},
		{ID: 4, Status: model.StatusUploading, CoverKey: "ignored.png"},
		{ID: 3, Status: model.StatusFailed, CoverKey: "ignored.png", ErrorMessage: "下载失败"},
		{ID: 2, Status: model.StatusReady, CoverKey: "last.jpg"},
	}
	for i := range videos {
		videos[i].SourceURL = "https://example.com/watch"
		videos[i].VideoKey = "private/video.mp4"
		videos[i].CreatedAt = now
		videos[i].UpdatedAt = now.Add(time.Second)
	}
	for _, tc := range []struct {
		name   string
		videos []model.Video
		err    error
	}{
		{"empty slice", []model.Video{}, nil},
		{"nil slice", nil, nil},
		{"mixed statuses and cover failure", videos, nil},
		{"repository error", nil, errors.New("internal database failure")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			prev := log.Writer()
			log.SetOutput(&logs)
			t.Cleanup(func() { log.SetOutput(prev) })

			r := &listRepo{videos: tc.videos, err: tc.err}
			var keys []string
			s := &listStorage{sign: func(key string, expiry time.Duration) (string, error) {
				keys = append(keys, key)
				if expiry != ttl {
					t.Errorf("expiry = %v, want %v", expiry, ttl)
				}
				if key == "broken.jpg" {
					return "", errors.New("cover unavailable")
				}
				return "https://cdn.example.com/" + key, nil
			}}
			h := NewVideoHandler(r, s, ttl)
			router := gin.New()
			h.RegisterRoutes(router.Group("/api"))
			res := httptest.NewRecorder()
			router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/videos", nil))
			if r.calls != 1 {
				t.Errorf("List called %d times, want once", r.calls)
			}
			if typ, _, err := mime.ParseMediaType(res.Header().Get("Content-Type")); err != nil || typ != "application/json" {
				t.Errorf("expected JSON, got %q", res.Header().Get("Content-Type"))
			}
			if len(tc.videos) == 0 && len(keys) != 0 {
				t.Errorf("unexpected presign calls: %q", keys)
			}
			if tc.err != nil {
				var result map[string]string
				if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				if res.Code != http.StatusInternalServerError || len(result) != 1 ||
					strings.TrimSpace(result["error"]) == "" || strings.Contains(result["error"], tc.err.Error()) {
					t.Errorf("unexpected error response: %d %s", res.Code, res.Body)
				}
				return
			}
			if res.Code != http.StatusOK {
				t.Fatalf("HTTP %d, want 200: %s", res.Code, res.Body)
			}
			var items []map[string]any
			if err := json.Unmarshal(res.Body.Bytes(), &items); err != nil {
				t.Fatal(err)
			}
			if items == nil || len(items) != len(tc.videos) {
				t.Fatalf("expected array of length %d, got %s", len(tc.videos), res.Body)
			}
			if len(items) == 0 {
				return
			}
			if !slices.Equal(keys, []string{"first.webp", "broken.jpg", "last.jpg"}) {
				t.Errorf("unexpected presign calls: %q", keys)
			}
			if !strings.Contains(logs.String(), "cover unavailable") {
				t.Error("missing cover signing failure log")
			}
			for i, v := range tc.videos {
				want := map[string]any{
					"id": float64(v.ID), "source_url": v.SourceURL, "title": v.Title,
					"status": string(v.Status), "cover_url": nil, "error_message": v.ErrorMessage,
					"created_at": "2026-01-02T03:04:05Z", "updated_at": "2026-01-02T03:04:06Z",
				}
				if v.ID == 9 || v.ID == 2 {
					want["cover_url"] = "https://cdn.example.com/" + v.CoverKey
				}
				if !reflect.DeepEqual(items[i], want) {
					t.Errorf("item %d = %v, want %v", i, items[i], want)
				}
			}
		})
	}
}
