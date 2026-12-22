package main

import (
	"bytes"
	"context"
	"encoding/json"
	"mime"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mirei/internal/handler"
	"mirei/internal/model"
	"mirei/internal/repo"
	"mirei/web"
)

type routerRepo struct {
	repo.VideoRepository
}

func (*routerRepo) List(context.Context) ([]model.Video, error) {
	return []model.Video{}, nil
}

func (*routerRepo) Create(_ context.Context, url string) (*model.Video, error) {
	return &model.Video{ID: 42, SourceURL: url, Status: model.StatusQueued}, nil
}

func (*routerRepo) GetByID(_ context.Context, id int64) (*model.Video, error) {
	return &model.Video{ID: id, Status: model.StatusQueued}, nil
}

func TestNewRouter(t *testing.T) {
	mode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(mode) })

	r := newRouter(handler.NewVideoHandler(&routerRepo{}, nil, time.Minute))
	index, err := web.FS.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path, body string
		status             int
		contentType        string
	}{
		{"GET", "/api/videos", "", 200, "application/json"},
		{"POST", "/api/videos", `{"url":"https://example.com/watch"}`, 202, "application/json"},
		{"POST", "/api/videos", `{"url":"invalid"}`, 400, "application/json"},
		{"GET", "/api/videos/42", "", 200, "application/json"},
		{"GET", "/api", "", 404, "application/json"},
		{"GET", "/api/unknown", "", 404, "application/json"},
		{"POST", "/api/unknown", "", 404, "application/json"},
		{"DELETE", "/api/videos", "", 404, "application/json"},
		{"GET", "/", "", 200, "text/html"},
		{"HEAD", "/", "", 200, "text/html"},
		{"GET", "/style.css", "", 200, "text/css"},
		{"HEAD", "/style.css", "", 200, "text/css"},
		{"GET", "/app.js", "", 200, "text/javascript"},
		{"HEAD", "/app.js", "", 200, "text/javascript"},
		{"POST", "/", "", 404, ""},
		{"GET", "/missing.css", "", 404, "text/plain"},
		{"GET", "/apiary", "", 404, "text/plain"},
	} {
		t.Run(tc.method+" "+tc.path+" "+strconv.Itoa(tc.status), func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			if tc.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			res := httptest.NewRecorder()
			r.ServeHTTP(res, req)
			if res.Code != tc.status {
				t.Fatalf("HTTP %d, want %d: %s", res.Code, tc.status, res.Body)
			}
			if tc.contentType != "" {
				typ, _, err := mime.ParseMediaType(res.Header().Get("Content-Type"))
				// 不同系统的 MIME 表可能为 .js 返回这两种类型之一。
				jsAlias := tc.contentType == "text/javascript" && typ == "application/javascript"
				if err != nil || (typ != tc.contentType && !jsAlias) {
					t.Fatalf("Content-Type = %q, want %q", res.Header().Get("Content-Type"), tc.contentType)
				}
				if tc.path == "/app.js" {
					t.Logf("Content-Type = %s", res.Header().Get("Content-Type"))
				}
			}
			switch {
			case tc.contentType == "text/html" || tc.contentType == "text/css" || tc.contentType == "text/javascript":
				want := index
				if tc.path != "/" {
					data, err := web.FS.ReadFile(strings.TrimPrefix(tc.path, "/"))
					if err != nil {
						t.Fatal(err)
					}
					want = data
				}
				if tc.method == "HEAD" {
					if res.Body.Len() != 0 || res.Header().Get("Content-Length") != strconv.Itoa(len(want)) {
						t.Errorf("HEAD %s should report the asset size without a body", tc.path)
					}
				} else if !bytes.Equal(res.Body.Bytes(), want) {
					t.Errorf("GET %s differs from the embedded file", tc.path)
				}
			case tc.contentType != "application/json":
				if bytes.Equal(res.Body.Bytes(), index) {
					t.Error("unexpected index.html for unmatched request")
				}
			case tc.status >= 400:
				var msg map[string]string
				if err := json.Unmarshal(res.Body.Bytes(), &msg); err != nil || strings.TrimSpace(msg["error"]) == "" {
					t.Errorf("expected JSON error, got %s", res.Body)
				}
			case tc.method == "GET" && tc.path == "/api/videos":
				if strings.TrimSpace(res.Body.String()) != "[]" {
					t.Errorf("expected empty list, got %s", res.Body)
				}
			default:
				var video handler.VideoResponse
				if err := json.Unmarshal(res.Body.Bytes(), &video); err != nil || video.ID != 42 || video.Status != model.StatusQueued {
					t.Errorf("expected queued video 42, got %s", res.Body)
				}
			}
		})
	}
}
