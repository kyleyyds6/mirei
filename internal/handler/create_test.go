package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/gin-gonic/gin"

	"mirei/internal/model"
	"mirei/internal/repo"
)

type createRepo struct {
	repo.VideoRepository
	urls []string
	err  error
}

func (r *createRepo) Create(_ context.Context, sourceURL string) (*model.Video, error) {
	r.urls = append(r.urls, sourceURL)
	if r.err != nil {
		return nil, r.err
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return &model.Video{
		ID: 12, SourceURL: sourceURL, Status: model.StatusQueued,
		CreatedAt: now, UpdatedAt: now,
	}, nil
}

func TestCreateVideo(t *testing.T) {
	mode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(mode) })

	const source = "https://example.com/watch?v=12&list=abc"
	const valid = `{"url":"  https://example.com/watch?v=12&list=abc  "}`
	// 用合法的尾随空白填满请求体，确保超限用例仅多一个字节。
	atLimit := valid + strings.Repeat(" ", (64<<10)-len(valid))
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"queued", valid, http.StatusAccepted},
		{"exactly 65536 bytes", atLimit, http.StatusAccepted},
		{"65537 bytes", atLimit + " ", http.StatusBadRequest},
		{"trailing garbage", valid + "x", http.StatusBadRequest},
		{"second JSON value", valid + " {}", http.StatusBadRequest},
		{"malformed JSON", `{"url":`, http.StatusBadRequest},
		{"wrong type", `{"url":42}`, http.StatusBadRequest},
		{"empty body", "", http.StatusBadRequest},
		{"missing URL", `{}`, http.StatusBadRequest},
		{"blank URL", `{"url":"   "}`, http.StatusBadRequest},
		{"missing hostname", `{"url":"https://:8080/video"}`, http.StatusBadRequest},
		{"invalid scheme", `{"url":"file:///video.mp4"}`, http.StatusBadRequest},
		{"read error", valid, http.StatusBadRequest},
		{"database error", valid, http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &createRepo{}
			if tc.status == http.StatusInternalServerError {
				r.err = errors.New("internal database failure")
			}
			h := NewVideoHandler(r, nil, time.Minute)
			router := gin.New()
			h.RegisterRoutes(router.Group("/api"))

			var body io.Reader = strings.NewReader(tc.body)
			if tc.name == "read error" {
				body = io.MultiReader(body, iotest.ErrReader(errors.New("connection lost")))
			}
			req := httptest.NewRequest(http.MethodPost, "/api/videos", body)
			req.Header.Set("Content-Type", "application/json")
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)

			if tc.status == http.StatusBadRequest {
				if len(r.urls) != 0 {
					t.Errorf("invalid request called Create %d times", len(r.urls))
				}
			} else if len(r.urls) != 1 || r.urls[0] != source {
				t.Errorf("Create got %q, want one call with %q", r.urls, source)
			}
			if res.Code != tc.status {
				t.Fatalf("HTTP %d, want %d, body = %s", res.Code, tc.status, res.Body)
			}
			if typ, _, err := mime.ParseMediaType(res.Header().Get("Content-Type")); err != nil || typ != "application/json" {
				t.Errorf("expected JSON, got %q", res.Header().Get("Content-Type"))
			}
			var got map[string]any
			if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if tc.status != http.StatusAccepted {
				msg, ok := got["error"].(string)
				if !ok || strings.TrimSpace(msg) == "" || len(got) != 1 {
					t.Errorf("invalid error response: %v", got)
				}
				if r.err != nil && strings.Contains(msg, r.err.Error()) {
					t.Error("response exposes the database error")
				}
				return
			}
			want := map[string]any{
				"id": float64(12), "source_url": source, "title": "", "status": "queued",
				"cover_url": nil, "video_url": nil, "error_message": "",
				"created_at": "2026-01-02T03:04:05Z", "updated_at": "2026-01-02T03:04:05Z",
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}
