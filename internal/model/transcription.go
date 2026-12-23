package model

import "time"

type TranscriptionPhase string

const (
	PhaseQueued     TranscriptionPhase = "queued"
	PhasePreparing  TranscriptionPhase = "preparing"
	PhaseSubmitting TranscriptionPhase = "submitting"
	PhasePolling    TranscriptionPhase = "polling"
	PhaseSaving     TranscriptionPhase = "saving"
	PhaseReady      TranscriptionPhase = "ready"
	PhaseSkipped    TranscriptionPhase = "skipped"
	PhaseFailed     TranscriptionPhase = "failed"
)

type Transcription struct {
	VideoID   int64              `gorm:"primaryKey;autoIncrement:false;column:video_id"`
	Phase     TranscriptionPhase `gorm:"column:phase;default:queued"`
	Attempt   uint32             `gorm:"column:attempt;default:1"`
	CreatedAt time.Time          `gorm:"column:created_at"`
	UpdatedAt time.Time          `gorm:"column:updated_at"`
}

func (Transcription) TableName() string {
	return "transcriptions"
}
