package downloader

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReadVideoInfo(t *testing.T) {
	for _, tc := range []struct {
		name, data, title string
		paths             []string
	}{
		{
			"unicode title and paths",
			`{"title":"旅行 🎬 Day 1","duration":120,"requested_downloads":[{"filepath":"D:\\归档 12\\media.mp4"},{"filepath":"media.webm"}]}`,
			"旅行 🎬 Day 1", []string{`D:\归档 12\media.mp4`, "media.webm"},
		},
		{"missing downloads", `{"title":"仅标题"}`, "仅标题", nil},
		{"empty downloads", `{"title":"空列表","requested_downloads":[]}`, "空列表", nil},
		{"missing path", `{"title":"无路径","requested_downloads":[{"ext":"mp4"}]}`, "无路径", []string{""}},
		{"empty first path", `{"title":"空路径","requested_downloads":[{"filepath":""},{"filepath":"other.mp4"}]}`, "空路径", []string{"", "other.mp4"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "media.info.json"), []byte(tc.data), 0600); err != nil {
				t.Fatal(err)
			}
			info, err := readVideoInfo(dir)
			if err != nil || info == nil {
				t.Fatalf("readVideoInfo() = %v, %v", info, err)
			}
			if info.Title != tc.title {
				t.Errorf("title = %q, want %q", info.Title, tc.title)
			}
			if len(info.RequestedDownloads) != len(tc.paths) {
				t.Fatalf("got %d downloads, want %d", len(info.RequestedDownloads), len(tc.paths))
			}
			for i, want := range tc.paths {
				if got := info.RequestedDownloads[i].FilePath; got != want {
					t.Errorf("download %d filepath = %q, want %q", i, got, want)
				}
			}
		})
	}
}

func TestReadVideoInfoErrors(t *testing.T) {
	t.Run("missing file", func(t *testing.T) {
		info, err := readVideoInfo(t.TempDir())
		if info != nil || !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("got %v, %v, want nil and file not found", info, err)
		}
	})
	t.Run("malformed JSON", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "media.info.json"), []byte(`{"title":`), 0600); err != nil {
			t.Fatal(err)
		}
		info, err := readVideoInfo(dir)
		var syntaxErr *json.SyntaxError
		if info != nil || !errors.As(err, &syntaxErr) {
			t.Fatalf("got %v, %v, want nil and JSON syntax error", info, err)
		}
	})
}
