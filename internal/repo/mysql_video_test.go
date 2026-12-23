package repo

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"mirei/internal/model"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func setupTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	dsn := strings.TrimSpace(os.Getenv("MYSQL_DSN"))
	if dsn == "" {
		t.Fatal("missing required env MYSQL_DSN")
	}

	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{
		NowFunc: func() time.Time {
			return time.Now().UTC()
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		sqlDB.Close()
	})

	return db
}

func TestListEmpty(t *testing.T) {
	db := setupTestDB(t)
	repo := NewMySQLVideoRepository(db.Where("1 = 0"))

	videos, err := repo.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if videos == nil {
		t.Fatal("expected non-nil slice")
	}

	if len(videos) != 0 {
		t.Fatalf("expected 0 videos, got %d", len(videos))
	}
}

func setupTestTx(t *testing.T) *gorm.DB {
	t.Helper()

	db := setupTestDB(t)

	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}

	t.Cleanup(func() {
		if err := tx.Rollback().Error; err != nil {
			t.Errorf("rollback failed: %v", err)
		}
	})

	return tx
}

func TestCreateAndGetByID(t *testing.T) {
	tx := setupTestTx(t)
	repo := NewMySQLVideoRepository(tx)
	ctx := t.Context()

	url := "https://example.com/video/123"

	video, err := repo.Create(ctx, url)
	if err != nil {
		t.Fatal(err)
	}

	if video.ID <= 0 {
		t.Fatalf("invalid id: %d", video.ID)
	}

	got, err := repo.GetByID(ctx, video.ID)
	if err != nil {
		t.Fatal(err)
	}

	if got.ID != video.ID || got.SourceURL != url {
		t.Fatalf("unexpected video: %+v", got)
	}

	if got.Status != model.StatusQueued {
		t.Fatalf("unexpected status: %s", got.Status)
	}
	if !video.TranscriptionRequested || !got.TranscriptionRequested {
		t.Error("expected transcription requested on both created and reloaded video")
	}

	if got.CreatedAt.IsZero() || got.UpdatedAt.IsZero() {
		t.Fatal("timestamps should not be zero")
	}
}

func TestOnlyNewSubmissionsRequestTranscription(t *testing.T) {
	tx := setupTestTx(t)
	ctx := t.Context()
	repo := NewMySQLVideoRepository(tx)

	// 模拟旧版应用提交的视频在升级后才完成归档。
	if err := tx.Exec(`INSERT INTO videos (source_url, created_at)
		VALUES ('https://example.org/legacy', '2020-01-01 00:00:00')`).Error; err != nil {
		t.Fatal(err)
	}
	var oldID int64
	if err := tx.Raw("SELECT LAST_INSERT_ID()").Row().Scan(&oldID); err != nil {
		t.Fatal(err)
	}
	video, err := repo.Create(ctx, "https://example.org/new")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkReady(ctx, oldID, "legacy", "legacy.mp4", ""); err != nil {
		t.Fatal(err)
	}

	list := NewMySQLVideoRepository(tx.Where("id IN ?", []int64{oldID, video.ID}))
	items, err := list.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != video.ID || items[1].ID != oldID {
		t.Fatalf("expected new video followed by legacy video, got %+v", items)
	}
	if !items[0].TranscriptionRequested || items[1].TranscriptionRequested {
		t.Error("expected only the new video to request transcription in the list")
	}
	for _, tc := range []struct {
		id   int64
		want int
	}{{oldID, 0}, {video.ID, 1}} {
		var flag int
		if err := tx.Raw("SELECT transcription_requested FROM videos WHERE id = ?", tc.id).Row().Scan(&flag); err != nil {
			t.Fatal(err)
		}
		if flag != tc.want {
			t.Errorf("video %d transcription_requested = %d, want %d", tc.id, flag, tc.want)
		}
	}
}

func TestGetByIDNotFound(t *testing.T) {
	tx := setupTestTx(t)
	repo := NewMySQLVideoRepository(tx)

	video, err := repo.GetByID(t.Context(), -1)

	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	if video != nil {
		t.Fatalf("expected nil video, got %+v", video)
	}
}

func TestFindNextQueued(t *testing.T) {
	tx := setupTestTx(t)
	repo := NewMySQLVideoRepository(tx)
	ctx := t.Context()

	first, err := repo.Create(ctx, "https://example.com/first")
	if err != nil {
		t.Fatal(err)
	}

	second, err := repo.Create(ctx, "https://example.com/second")
	if err != nil {
		t.Fatal(err)
	}

	queue := NewMySQLVideoRepository(
		tx.Where("id IN ?", []int64{first.ID, second.ID}),
	)

	for _, want := range []int64{first.ID, second.ID} {
		got, err := queue.FindNextQueued(ctx)
		if err != nil {
			t.Fatal(err)
		}

		if got == nil || got.ID != want {
			t.Fatalf("expected id %d, got %+v", want, got)
		}

		if err := repo.UpdateStatus(ctx, want, model.StatusDownloading); err != nil {
			t.Fatal(err)
		}
	}

	got, err := queue.FindNextQueued(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if got != nil {
		t.Fatalf("expected empty queue, got %+v", got)
	}
}
