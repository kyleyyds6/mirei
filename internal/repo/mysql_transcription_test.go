package repo

import (
	"testing"

	"mirei/internal/model"
)

func TestTranscriptionModelRoundTrip(t *testing.T) {
	tx := setupTestTx(t)
	repo := NewMySQLVideoRepository(tx)
	ctx := t.Context()
	video, err := repo.Create(ctx, "https://example.org/transcription")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkReady(ctx, video.ID, "sample", "sample.mp4", ""); err != nil {
		t.Fatal(err)
	}

	task := model.Transcription{VideoID: video.ID}
	if err := tx.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	if task.VideoID != video.ID || task.Phase != model.PhaseQueued || task.Attempt != 1 {
		t.Fatalf("unexpected new transcription: %+v", task)
	}
	var got model.Transcription
	if err := tx.First(&got, video.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.VideoID != video.ID || got.Phase != "queued" || got.Attempt != 1 {
		t.Fatalf("unexpected stored transcription: %+v", got)
	}
	if got.CreatedAt.IsZero() || got.UpdatedAt.Before(got.CreatedAt) {
		t.Fatalf("invalid timestamps: created=%v updated=%v", got.CreatedAt, got.UpdatedAt)
	}

	if err := tx.Exec("UPDATE transcriptions SET phase = 'preparing', attempt = 2 WHERE video_id = ?", video.ID).Error; err != nil {
		t.Fatal(err)
	}
	var retry model.Transcription
	if err := tx.First(&retry, video.ID).Error; err != nil {
		t.Fatal(err)
	}
	if retry.Phase != model.PhasePreparing || retry.Attempt != 2 || !retry.CreatedAt.Equal(got.CreatedAt) {
		t.Fatalf("unexpected reloaded transcription: %+v", retry)
	}
}
