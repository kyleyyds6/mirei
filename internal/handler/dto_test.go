package handler

import (
	"encoding/json"
	"maps"
	"testing"
	"time"

	"mirei/internal/model"
)

func TestCreateVideoRequestJSON(t *testing.T) {
	const source = "https://example.com/watch?v=12&list=abc"
	var req CreateVideoRequest
	if err := json.Unmarshal([]byte(`{"url":"https://example.com/watch?v=12&list=abc"}`), &req); err != nil {
		t.Fatal(err)
	}
	if req.URL != source {
		t.Fatalf("URL = %q, want %q", req.URL, source)
	}
	checkJSONObject(t, req, map[string]any{"url": source})
	for _, data := range []string{`{"url":123}`, `{"url":`} {
		if err := json.Unmarshal([]byte(data), &CreateVideoRequest{}); err == nil {
			t.Errorf("expected invalid request %q to fail decoding", data)
		}
	}
}

func TestVideoResponseJSON(t *testing.T) {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	cover, video := "https://example.com/cover.webp", "https://example.com/video.mp4"
	for _, tc := range []struct {
		status             model.VideoStatus
		coverURL, videoURL *string
		message            string
	}{
		{model.StatusQueued, nil, nil, ""},
		{model.StatusFailed, nil, nil, "下载失败"},
		{model.StatusReady, nil, &video, ""},
		{model.StatusReady, &cover, &video, ""},
	} {
		name := string(tc.status)
		if tc.coverURL != nil {
			name += " with cover"
		}
		t.Run(name, func(t *testing.T) {
			item := VideoListItem{
				ID: 12, SourceURL: "https://example.com/watch?v=12", Title: "旅行 🎬",
				Status: tc.status, CoverURL: tc.coverURL, ErrorMessage: tc.message,
				CreatedAt: created, UpdatedAt: created.Add(time.Second),
			}
			want := map[string]any{
				"id": float64(12), "source_url": item.SourceURL, "title": item.Title,
				"status": string(tc.status), "cover_url": nil, "error_message": tc.message,
				"created_at": "2026-01-02T03:04:05Z", "updated_at": "2026-01-02T03:04:06Z",
			}
			if tc.coverURL != nil {
				want["cover_url"] = cover
			}
			checkJSONObject(t, item, want)
			want["video_url"] = nil
			if tc.videoURL != nil {
				want["video_url"] = video
			}
			checkJSONObject(t, VideoResponse{VideoListItem: item, VideoURL: tc.videoURL}, want)
		})
	}
}

func checkJSONObject(t *testing.T, value any, want map[string]any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(got, want) {
		t.Errorf("%T JSON = %s, want %v", value, data, want)
	}
}
