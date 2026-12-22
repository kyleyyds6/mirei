package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mirei/internal/model"
	"mirei/internal/repo"
)

type detailRepo struct {
	repo.VideoRepository
	video *model.Video
	err   error
	ids   []int64
}

func (r *detailRepo) GetByID(_ context.Context, id int64) (*model.Video, error) {
	r.ids = append(r.ids, id)
	return r.video, r.err
}

func TestGetByID(t *testing.T) {
	mode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(mode) })

	const (
		ttl      = 9 * time.Minute
		videoKey = "videos/42/video.mp4"
		coverKey = "videos/42/cover.webp"
	)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tc := range []struct {
		name     string
		id       string
		status   model.VideoStatus
		noCover  bool
		repoErr  error
		failKey  string
		wantCode int
	}{
		{name: "zero", id: "0", wantCode: 400},
		{name: "negative", id: "-1", wantCode: 400},
		{name: "non numeric", id: "abc", wantCode: 400},
		{name: "fraction", id: "1.5", wantCode: 400},
		{name: "overflow", id: "9223372036854775808", wantCode: 400},
		{name: "not found", repoErr: repo.ErrNotFound, wantCode: 404},
		{name: "wrapped not found", repoErr: fmt.Errorf("lookup: %w", repo.ErrNotFound), wantCode: 404},
		{name: "database error", repoErr: errors.New("internal database error"), wantCode: 500},
		{name: "queued", status: model.StatusQueued, wantCode: 200},
		{name: "downloading", status: model.StatusDownloading, wantCode: 200},
		{name: "uploading", status: model.StatusUploading, wantCode: 200},
		{name: "failed", status: model.StatusFailed, wantCode: 200},
		{name: "ready with fresh links", status: model.StatusReady, wantCode: 200},
		{name: "ready without cover", status: model.StatusReady, noCover: true, wantCode: 200},
		{name: "cover signing failure", status: model.StatusReady, failKey: coverKey, wantCode: 200},
		{name: "video signing failure", status: model.StatusReady, failKey: videoKey, wantCode: 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := model.Video{
				ID: 42, SourceURL: "https://example.com/watch?v=42", Title: "旅行 🎬",
				Status: tc.status, VideoKey: videoKey, CoverKey: coverKey,
				CreatedAt: now, UpdatedAt: now.Add(time.Second),
			}
			if tc.noCover {
				v.CoverKey = ""
			}
			if tc.status == model.StatusFailed {
				v.ErrorMessage = "下载失败"
			}
			r := &detailRepo{err: tc.repoErr}
			if tc.repoErr == nil {
				r.video = &v
			}
			calls := make(map[string]int)
			s := &listStorage{sign: func(key string, expiry time.Duration) (string, error) {
				if expiry != ttl || (key != videoKey && key != coverKey) {
					t.Fatalf("unexpected signing arguments: %q, %v", key, expiry)
				}
				calls[key]++
				if key == tc.failKey {
					return "", errors.New("internal signing error")
				}
				return fmt.Sprintf("https://cdn.example.com/%s?n=%d", key, calls[key]), nil
			}}
			h := NewVideoHandler(r, s, ttl)
			router := gin.New()
			h.RegisterRoutes(router.Group("/api"))
			id := tc.id
			if id == "" {
				id = "42"
			}
			requests := 1
			if tc.status == model.StatusReady && tc.wantCode == 200 {
				requests = 2
			}
			for n := 1; n <= requests; n++ {
				res := httptest.NewRecorder()
				router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/videos/"+id, nil))
				if res.Code != tc.wantCode {
					t.Fatalf("HTTP %d, want %d: %s", res.Code, tc.wantCode, res.Body)
				}
				if typ, _, err := mime.ParseMediaType(res.Header().Get("Content-Type")); err != nil || typ != "application/json" {
					t.Errorf("expected JSON, got %q", res.Header().Get("Content-Type"))
				}
				var got map[string]any
				if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if tc.wantCode != 200 {
					if msg, ok := got["error"].(string); !ok || strings.TrimSpace(msg) == "" || len(got) != 1 || strings.Contains(msg, "internal ") {
						t.Errorf("invalid error response: %v", got)
					}
					continue
				}
				want := map[string]any{
					"id": float64(42), "source_url": v.SourceURL, "title": v.Title,
					"status": string(tc.status), "error_message": v.ErrorMessage,
					"video_url": nil, "cover_url": nil,
					"created_at": "2026-01-02T03:04:05Z", "updated_at": "2026-01-02T03:04:06Z",
				}
				if tc.status == model.StatusReady {
					want["video_url"] = fmt.Sprintf("https://cdn.example.com/%s?n=%d", videoKey, n)
					if !tc.noCover && tc.failKey != coverKey {
						want["cover_url"] = fmt.Sprintf("https://cdn.example.com/%s?n=%d", coverKey, n)
					}
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("response = %v, want %v", got, want)
				}
			}
			if tc.wantCode == 400 {
				if len(r.ids) != 0 {
					t.Errorf("invalid ID triggered a lookup: %v", r.ids)
				}
			} else if len(r.ids) != requests || r.ids[0] != 42 {
				t.Errorf("unexpected lookups: %v", r.ids)
			}
			if tc.status != model.StatusReady && len(calls) != 0 {
				t.Errorf("unexpected signing calls: %v", calls)
			}
			if tc.status == model.StatusReady && calls[videoKey] != requests {
				t.Errorf("expected one video signature per request, got %v", calls)
			}
			if tc.status == model.StatusReady && tc.wantCode == 200 {
				wantCovers := requests
				if tc.noCover {
					wantCovers = 0
				}
				if calls[coverKey] != wantCovers {
					t.Errorf("got %d cover signing calls, want %d", calls[coverKey], wantCovers)
				}
			}
		})
	}
}
