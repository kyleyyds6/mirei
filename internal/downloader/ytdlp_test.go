package downloader

import (
	"path/filepath"
	"slices"
	"testing"

	"mirei/internal/config"
)

func TestBuildArgs(t *testing.T) {
	const (
		sourceURL = "https://example.com/watch?v=123&list=abc%20def"
		proxy     = "http://127.0.0.1:7890"
		cookies   = "D:/测试目录/browser cookies.txt"
		format    = "bv*[vcodec^=avc1][ext=mp4]+ba[ext=m4a]/bv*[ext=mp4]+ba[ext=m4a]/b[ext=mp4]/bv*+ba/b"
	)
	outputDir := filepath.Join(t.TempDir(), "归档 12")
	for _, tc := range []struct {
		name, proxy, cookies string
		extra                []string
	}{
		{"defaults", "", "", nil},
		{"proxy only", proxy, "", []string{"--proxy", proxy}},
		{"cookies only", "", cookies, []string{"--cookies", cookies}},
		{"both", proxy, cookies, []string{"--proxy", proxy, "--cookies", cookies}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := NewYTDLPDownloader(config.Config{
				YTDLPBin: "yt-dlp", YTDLPProxy: tc.proxy, YTDLPCookiesFile: tc.cookies,
			})
			want := []string{
				"--no-playlist", "--no-progress",
				"--no-js-runtimes", "--js-runtimes", "node",
				"-f", format,
				"--merge-output-format", "mp4", "--write-thumbnail", "--write-info-json",
				"-o", filepath.Join(outputDir, "media.%(ext)s"),
			}
			want = append(want, tc.extra...)
			want = append(want, "--", sourceURL)
			if got := d.buildArgs(sourceURL, outputDir); !slices.Equal(got, want) {
				t.Errorf("buildArgs() = %q, want %q", got, want)
			}
		})
	}
}

func TestNewYTDLPDownloader(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  config.Config
	}{
		{"without optional settings", config.Config{YTDLPBin: "yt-dlp"}},
		{"custom settings", config.Config{
			YTDLPBin:         "C:/Program Files/yt-dlp/yt-dlp.exe",
			YTDLPProxy:       "http://127.0.0.1:7890",
			YTDLPCookiesFile: "D:/测试目录/browser cookies.txt",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := NewYTDLPDownloader(tc.cfg)
			if d == nil {
				t.Fatal("NewYTDLPDownloader returned nil")
			}
			if d.bin != tc.cfg.YTDLPBin || d.proxy != tc.cfg.YTDLPProxy || d.cookiesFile != tc.cfg.YTDLPCookiesFile {
				t.Error("downloader did not preserve the executable, proxy and cookies file settings")
			}
		})
	}
}
