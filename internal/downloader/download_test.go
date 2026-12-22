package downloader

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mirei/internal/config"
	"mirei/internal/model"
)

// 由模拟的 yt-dlp 子进程在本次测试的空目录中写入产物。
func writeDownloadFixture(mode string, args []string) error {
	dir := os.Getenv("MIREI_TEST_OUTPUT")
	i := slices.Index(args, "-o")
	if dir == "" || i < 0 || i+1 >= len(args) || args[i+1] != filepath.Join(dir, "media.%(ext)s") {
		return errors.New("unexpected output template")
	}
	files := map[string]string{
		"media.info.json": `{"title":"旅行 🎬 Day 1"}`,
		"media.mp4":       "sample video",
	}
	switch mode {
	case "with-cover":
		files["media.webp"] = "sample cover"
		files["media.info.json"] = `{"title":"旅行 🎬 Day 1","requested_downloads":[{"filepath":"media.mp4"}]}`
	case "bad-json":
		files["media.info.json"] = `{"title":`
	case "no-video":
		delete(files, "media.mp4")
		files["media.jpg"] = "cover only"
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}
	return nil
}

func TestDownload(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var d Downloader = NewYTDLPDownloader(config.Config{YTDLPBin: bin})
	for _, tc := range []struct{ name, mode string }{
		{"with cover", "with-cover"},
		{"without cover", "without-cover"},
		{"process failed", "failure"},
		{"missing metadata", "success"},
		{"malformed metadata", "bad-json"},
		{"missing video", "no-video"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "归档 12")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("MIREI_TEST_YTDLP", tc.mode)
			t.Setenv("MIREI_TEST_OUTPUT", dir)
			got, err := d.Download(t.Context(), testSourceURL, dir)
			if tc.mode == "with-cover" || tc.mode == "without-cover" {
				want := model.DownloadResult{Title: "旅行 🎬 Day 1", VideoPath: filepath.Join(dir, "media.mp4")}
				if tc.mode == "with-cover" {
					want.CoverPath = filepath.Join(dir, "media.webp")
				}
				if err != nil || got == nil || *got != want {
					t.Fatalf("Download() = %+v, %v, want %+v, nil", got, err, want)
				}
				for _, path := range []string{got.VideoPath, got.CoverPath} {
					if path != "" {
						if _, err := os.Stat(path); err != nil {
							t.Error(err)
						}
					}
				}
				return
			}
			if got != nil || err == nil {
				t.Fatalf("Download() = %+v, %v, want nil and an error", got, err)
			}
			switch tc.mode {
			case "failure":
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) || exitErr.ExitCode() != 7 || !strings.Contains(err.Error(), "下载失败") {
					t.Errorf("expected original process failure, got %v", err)
				}
			case "success":
				if !errors.Is(err, os.ErrNotExist) {
					t.Errorf("expected missing file error, got %v", err)
				}
			case "bad-json":
				var syntaxErr *json.SyntaxError
				if !errors.As(err, &syntaxErr) {
					t.Errorf("expected JSON syntax error, got %v", err)
				}
			case "no-video":
				if !strings.Contains(err.Error(), "video file not found") {
					t.Errorf("expected missing video error, got %v", err)
				}
			}
		})
	}
}
