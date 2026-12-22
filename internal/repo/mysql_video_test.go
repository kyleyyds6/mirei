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

	if got.CreatedAt.IsZero() || got.UpdatedAt.IsZero() {
		t.Fatal("timestamps should not be zero")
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
