package worker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"mirei/internal/config"
	"mirei/internal/model"
	"mirei/internal/repo"
)

type archiveRepo struct {
	repo.VideoRepository
	queue  []*model.Video
	events []string
	ready  []model.Video
	failed []model.Video
	failAt string
}

func (r *archiveRepo) record(event string) error {
	r.events = append(r.events, event)
	if event == r.failAt {
		return errors.New("simulated failure: " + event)
	}
	return nil
}

func (r *archiveRepo) FindNextQueued(context.Context) (*model.Video, error) {
	if len(r.queue) == 0 {
		return nil, nil
	}
	v := r.queue[0]
	r.queue = r.queue[1:]
	return v, r.record(fmt.Sprintf("poll %d", v.ID))
}

func (r *archiveRepo) UpdateStatus(_ context.Context, id int64, status model.VideoStatus) error {
	return r.record(fmt.Sprintf("%s %d", status, id))
}

func (r *archiveRepo) MarkReady(_ context.Context, id int64, title, videoKey, coverKey string) error {
	if err := r.record(fmt.Sprintf("ready %d", id)); err != nil {
		return err
	}
	r.ready = append(r.ready, model.Video{ID: id, Title: title, VideoKey: videoKey, CoverKey: coverKey})
	return nil
}

func (r *archiveRepo) MarkFailed(_ context.Context, id int64, msg string) error {
	r.failed = append(r.failed, model.Video{ID: id, ErrorMessage: msg})
	return r.record(fmt.Sprintf("failed %d", id))
}

type downloadFunc func(context.Context, string, string) (*model.DownloadResult, error)

func (f downloadFunc) Download(ctx context.Context, url, dir string) (*model.DownloadResult, error) {
	return f(ctx, url, dir)
}

func assertJobRemoved(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected %q to be cleaned up, stat error = %v", dir, err)
	}
}

func TestProcessOne(t *testing.T) {
	const videoKey = "videos/12/video.mp4"
	const coverKey = "videos/12/cover.webp"
	v := &model.Video{ID: 12, SourceURL: "https://example.invalid/12", Status: model.StatusQueued}
	full := []string{"downloading 12", "download", "uploading 12", videoKey, coverKey, "ready 12"}
	for _, tc := range []struct {
		name, failAt string
		noCover      bool
		want         []string
	}{
		{"with cover", "", false, full},
		{"without cover", "", true, []string{"downloading 12", "download", "uploading 12", videoKey, "ready 12"}},
		{"set downloading failed", "downloading 12", false, full[:1]},
		{"download failed", "download", false, full[:2]},
		{"set uploading failed", "uploading 12", false, full[:3]},
		{"video upload failed", videoKey, false, full[:4]},
		{"cover upload failed", coverKey, false, full[:5]},
		{"mark ready failed", "ready 12", false, full},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			job := filepath.Join(root, "12")
			r := &archiveRepo{failAt: tc.failAt}
			wantTitle := strings.Repeat("中🎬", 250)
			d := downloadFunc(func(_ context.Context, url, dir string) (*model.DownloadResult, error) {
				if url != v.SourceURL || dir != job {
					t.Fatalf("unexpected download arguments %q, %q", url, dir)
				}
				result := &model.DownloadResult{Title: wantTitle + "截掉", VideoPath: filepath.Join(dir, "media.MP4")}
				if err := os.WriteFile(result.VideoPath, []byte("video"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := r.record("download"); err != nil {
					return nil, err
				}
				if !tc.noCover {
					result.CoverPath = filepath.Join(dir, "media.webp")
					if err := os.WriteFile(result.CoverPath, []byte("cover"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return result, nil
			})
			s := &uploadStorage{upload: func(_ context.Context, key, path, mime string) error {
				wantData, wantType := "video", "video/mp4"
				if key == coverKey {
					wantData, wantType = "cover", "image/webp"
				}
				data, err := os.ReadFile(path)
				if err != nil || string(data) != wantData || mime != wantType {
					t.Errorf("unexpected upload for %q: %q, %q, %v", key, data, mime, err)
				}
				return r.record(key)
			}}
			w := NewWorker(config.Config{TempDir: root}, r, d, s)
			err := w.processOne(t.Context(), v)
			assertJobRemoved(t, job)
			if !slices.Equal(r.events, tc.want) {
				t.Errorf("events = %q, want %q", r.events, tc.want)
			}
			if tc.failAt != "" {
				if err == nil || !strings.Contains(err.Error(), "simulated failure") || len(r.ready) != 0 {
					t.Errorf("expected failure without ready, got error=%v ready=%v", err, r.ready)
				}
				return
			}
			want := model.Video{ID: v.ID, Title: wantTitle, VideoKey: videoKey, CoverKey: coverKey}
			if tc.noCover {
				want.CoverKey = ""
			}
			if err != nil || len(r.ready) != 1 || r.ready[0] != want || len(r.failed) != 0 {
				t.Errorf("unexpected result: err=%v ready=%+v failed=%+v", err, r.ready, r.failed)
			}
		})
	}
}

func TestRunContinuesAfterFailure(t *testing.T) {
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := &archiveRepo{queue: []*model.Video{
			{ID: 1, SourceURL: "https://example.invalid/1", Status: model.StatusQueued},
			{ID: 2, SourceURL: "https://example.invalid/2", Status: model.StatusQueued},
		}}
		tail := strings.Repeat("🎬", 1996) + "下载失败"
		d := downloadFunc(func(_ context.Context, url, dir string) (*model.DownloadResult, error) {
			path := filepath.Join(dir, "media.mp4")
			if err := os.WriteFile(path, []byte("sample"), 0600); err != nil {
				return nil, err
			}
			if url == "https://example.invalid/1" {
				// 模拟耗时超过轮询间隔的任务，第二条必须等第一条结束。
				time.Sleep(2500 * time.Millisecond)
				return nil, errors.New("discard prefix " + tail)
			}
			return &model.DownloadResult{Title: "第二条", VideoPath: path}, nil
		})
		s := &uploadStorage{upload: func(_ context.Context, key, _, _ string) error {
			return r.record(key)
		}}
		w := NewWorker(config.Config{TempDir: root, PollInterval: time.Second}, r, d, s)
		go w.Run(ctx)
		time.Sleep(6 * time.Second)
		synctest.Wait()
		cancel()
		synctest.Wait()
		want := []string{"poll 1", "downloading 1", "failed 1", "poll 2", "downloading 2", "uploading 2", "videos/2/video.mp4", "ready 2"}
		if !slices.Equal(r.events, want) {
			t.Errorf("events = %q, want %q", r.events, want)
		}
		if len(r.failed) != 1 || r.failed[0].ID != 1 || r.failed[0].ErrorMessage != tail {
			t.Error("expected first job marked failed with the final 2000 runes")
		}
		if len(r.ready) != 1 || r.ready[0].ID != 2 || r.ready[0].Title != "第二条" {
			t.Error("expected second job marked ready")
		}
		assertJobRemoved(t, filepath.Join(root, "1"))
		assertJobRemoved(t, filepath.Join(root, "2"))
	})
}
