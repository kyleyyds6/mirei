package downloader

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"mirei/internal/config"
	"mirei/internal/model"
)

type Downloader interface {
	Download(
		ctx context.Context,
		sourceURL string,
		outputDir string,
	) (*model.DownloadResult, error)
}

type YTDLPDownloader struct {
	bin         string
	proxy       string
	cookiesFile string
}

type videoInfo struct {
	Title              string `json:"title"`
	RequestedDownloads []struct {
		FilePath string `json:"filepath"`
	} `json:"requested_downloads"`
}

func NewYTDLPDownloader(cfg config.Config) *YTDLPDownloader {
	return &YTDLPDownloader{
		bin:         cfg.YTDLPBin,
		proxy:       cfg.YTDLPProxy,
		cookiesFile: cfg.YTDLPCookiesFile,
	}
}

// 准备命令参数
const formatSelector = "bv*[vcodec^=avc1][ext=mp4]+ba[ext=m4a]/" +
	"bv*[ext=mp4]+ba[ext=m4a]/" +
	"b[ext=mp4]/" +
	"bv*+ba/b"

func (d *YTDLPDownloader) buildArgs(
	sourceURL, outputDir string,
) []string {
	args := []string{
		"--no-playlist",
		"--no-progress",
		"--no-js-runtimes",      // 新增：清除默认运行时
		"--js-runtimes", "node", // 新增：指定 Node.js
		"-f", formatSelector,
		"--merge-output-format", "mp4",
		"--write-thumbnail",
		"--write-info-json",
		"-o", filepath.Join(outputDir, "media.%(ext)s"),
	}

	if d.proxy != "" {
		args = append(args, "--proxy", d.proxy)
	}

	if d.cookiesFile != "" {
		args = append(args, "--cookies", d.cookiesFile)
	}

	return append(args, "--", sourceURL)
}

// 执行cli
func (d *YTDLPDownloader) run(
	ctx context.Context,
	sourceURL, outputDir string,
) error {
	args := d.buildArgs(sourceURL, outputDir)

	cmd := exec.CommandContext(ctx, d.bin, args...)

	output, err := cmd.CombinedOutput()
	if err != nil {
		msg := []rune(strings.TrimSpace(string(output)))

		if len(msg) > 2000 {
			msg = msg[len(msg)-2000:]
		}

		return fmt.Errorf("yt-dlp failed: %w: %s", err, string(msg))
	}

	return nil
}

// 读取json中的数据到对象
func readVideoInfo(outputDir string) (*videoInfo, error) {
	path := filepath.Join(outputDir, "media.info.json")

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read video info: %w", err)
	}

	var info videoInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("parse video info: %w", err)
	}

	return &info, nil
}

// 找出视频路径 封面路径
func findMediaFiles(
	outputDir string,
	info *videoInfo,
) (videoPath, coverPath string, err error) {
	entries, err := os.ReadDir(outputDir)
	if err != nil {
		return "", "", fmt.Errorf("read output dir: %w", err)
	}

	var preferredName string
	if len(info.RequestedDownloads) > 0 {
		preferredName = filepath.Base(
			info.RequestedDownloads[0].FilePath,
		)
	}

	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}

		name := entry.Name()
		ext := strings.ToLower(filepath.Ext(name))
		path := filepath.Join(outputDir, name)

		switch ext {
		case ".mp4", ".mkv", ".webm", ".mov":
			if videoPath == "" || name == preferredName {
				videoPath = path
			}

		case ".jpg", ".jpeg", ".png", ".webp":
			if coverPath == "" {
				coverPath = path
			}
		}
	}

	if videoPath == "" {
		return "", "", fmt.Errorf("video file not found")
	}

	return videoPath, coverPath, nil
}

func (d *YTDLPDownloader) Download(
	ctx context.Context,
	sourceURL, outputDir string,
) (*model.DownloadResult, error) {
	if err := d.run(ctx, sourceURL, outputDir); err != nil {
		return nil, err
	}

	info, err := readVideoInfo(outputDir)
	if err != nil {
		return nil, err
	}

	videoPath, coverPath, err := findMediaFiles(outputDir, info)
	if err != nil {
		return nil, err
	}

	return &model.DownloadResult{
		Title:     info.Title,
		VideoPath: videoPath,
		CoverPath: coverPath,
	}, nil
}
