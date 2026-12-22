package worker

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mirei/internal/config"
	"mirei/internal/downloader"
	"mirei/internal/model"
	"mirei/internal/repo"
	"mirei/internal/storage"
)

type Worker struct {
	repo         repo.VideoRepository
	downloader   downloader.Downloader
	storage      storage.ObjectStorage
	tempDir      string
	pollInterval time.Duration
}

func NewWorker(
	cfg config.Config,
	r repo.VideoRepository,
	d downloader.Downloader,
	s storage.ObjectStorage,
) *Worker {
	return &Worker{
		repo:         r,
		downloader:   d,
		storage:      s,
		tempDir:      cfg.TempDir,
		pollInterval: cfg.PollInterval,
	}
}

func (w *Worker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return

		case <-ticker.C:
			video, err := w.repo.FindNextQueued(ctx)
			if err != nil {
				log.Printf("find next queued video: %v", err)
				continue
			}

			if video == nil {
				continue
			}

			if err := w.processOne(ctx, video); err != nil {
				w.markFailed(ctx, video.ID, err)
			}
		}
	}
}

func (w *Worker) createJobDir(id int64) (string, error) {
	jobDir := filepath.Join(
		w.tempDir,
		strconv.FormatInt(id, 10),
	)

	if err := os.MkdirAll(jobDir, 0700); err != nil {
		return "", fmt.Errorf("create job dir: %w", err)
	}

	return jobDir, nil
}

func truncateError(msg string) string {
	const maxLength = 2000

	runes := []rune(msg)
	if len(runes) > maxLength {
		runes = runes[len(runes)-maxLength:]
	}

	return string(runes)
}

func (w *Worker) markFailed(
	ctx context.Context,
	id int64,
	cause error,
) {
	msg := truncateError(cause.Error())

	err := w.repo.MarkFailed(ctx, id, msg)
	if err != nil {
		log.Printf(
			"mark video %d failed: %v, original error: %s",
			id, err, msg,
		)
	}
}

func mediaContentType(ext string) string {
	switch strings.ToLower(ext) {
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mkv":
		return "video/x-matroska"
	case ".mov":
		return "video/quicktime"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	default:
		return "application/octet-stream"
	}
}

func (w *Worker) uploadMedia(
	ctx context.Context,
	id int64,
	kind, filePath string,
) (string, error) {
	ext := strings.ToLower(filepath.Ext(filePath))

	objectKey := fmt.Sprintf(
		"videos/%d/%s%s",
		id, kind, ext,
	)

	err := w.storage.UploadFile(
		ctx,
		objectKey,
		filePath,
		mediaContentType(ext),
	)
	if err != nil {
		return "", fmt.Errorf("upload %s: %w", kind, err)
	}

	return objectKey, nil
}

func (w *Worker) processOne(
	ctx context.Context,
	video *model.Video,
) error {
	// 创建临时目录
	jobDir, err := w.createJobDir(video.ID)
	if err != nil {
		return err
	}
	defer os.RemoveAll(jobDir)

	// 更新为下载中
	err = w.repo.UpdateStatus(
		ctx, video.ID, model.StatusDownloading,
	)
	if err != nil {
		return fmt.Errorf("set downloading status: %w", err)
	}

	// 下载视频
	result, err := w.downloader.Download(
		ctx, video.SourceURL, jobDir,
	)
	if err != nil {
		return fmt.Errorf("download video: %w", err)
	}

	// 更新为上传中
	err = w.repo.UpdateStatus(
		ctx, video.ID, model.StatusUploading,
	)
	if err != nil {
		return fmt.Errorf("set uploading status: %w", err)
	}

	// 上传视频
	videoKey, err := w.uploadMedia(
		ctx, video.ID, "video", result.VideoPath,
	)
	if err != nil {
		return err
	}

	// 上传可选封面
	var coverKey string
	if result.CoverPath != "" {
		coverKey, err = w.uploadMedia(
			ctx, video.ID, "cover", result.CoverPath,
		)
		if err != nil {
			return err
		}
	}

	// 截断标题
	title := []rune(result.Title)
	if len(title) > 500 {
		title = title[:500]
	}

	// 标记归档完成
	return w.repo.MarkReady(
		ctx, video.ID, string(title), videoKey, coverKey,
	)
}
