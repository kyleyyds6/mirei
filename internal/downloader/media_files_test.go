package downloader

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFindMediaFiles(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		files                   []string
		preferred, video, cover string
	}{
		{"video and cover", []string{"media.mp4", "media.webp"}, "", "media.mp4", "media.webp"},
		{"no cover", []string{"media.mkv", "media.jpg.part"}, "", "media.mkv", ""},
		{"mixed case", []string{"media.WEBM", "media.JpEg"}, "", "media.WEBM", "media.JpEg"},
		{"preferred video", []string{"a.mp4", "b.mov", "c.mkv", "media.png"}, "b.mov", "b.mov", "media.png"},
		{"missing preferred file", []string{"media.mp4", "media.jpg"}, "missing.webm", "media.mp4", "media.jpg"},
		{"first sorted video", []string{"z.mp4", "a.mp4"}, "", "a.mp4", ""},
		{"no video", []string{"media.webp", "media.mp4.part", "audio.m4a"}, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "000.mp4"), 0700); err != nil {
				t.Fatal(err)
			}
			for _, name := range tc.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("sample"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			data := `{"title":"旅行 🎬"}`
			if tc.preferred != "" {
				data = `{"title":"旅行 🎬","requested_downloads":[{"filepath":"` + tc.preferred + `"}]}`
			}
			if err := os.WriteFile(filepath.Join(dir, "media.info.json"), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			info, err := readVideoInfo(dir)
			if err != nil {
				t.Fatal(err)
			}
			video, cover, err := findMediaFiles(dir, info)
			if tc.video == "" {
				if err == nil || video != "" || cover != "" {
					t.Fatalf("expected no paths and an error, got %q, %q, %v", video, cover, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			wantCover := ""
			if tc.cover != "" {
				wantCover = filepath.Join(dir, tc.cover)
			}
			if video != filepath.Join(dir, tc.video) || cover != wantCover {
				t.Errorf("unexpected video %q or cover %q, want %q and %q", video, cover, tc.video, tc.cover)
			}
		})
	}
}

func TestFindMediaFilesMissingDirectory(t *testing.T) {
	_, _, err := findMediaFiles(filepath.Join(t.TempDir(), "missing"), &videoInfo{})
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected missing directory error, got %v", err)
	}
}
