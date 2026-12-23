package model

import "time"

type VideoStatus string

const (
	StatusQueued      VideoStatus = "queued"
	StatusDownloading VideoStatus = "downloading"
	StatusUploading   VideoStatus = "uploading"
	StatusReady       VideoStatus = "ready"
	StatusFailed      VideoStatus = "failed"
)

type Video struct {
	ID                     int64       `gorm:"primaryKey;autoIncrement;column:id"`
	SourceURL              string      `gorm:"column:source_url"`
	Title                  string      `gorm:"column:title"`
	Status                 VideoStatus `gorm:"column:status"`
	VideoKey               string      `gorm:"column:video_key"`
	CoverKey               string      `gorm:"column:cover_key"`
	ErrorMessage           string      `gorm:"column:error_message"`
	CreatedAt              time.Time   `gorm:"column:created_at"`
	UpdatedAt              time.Time   `gorm:"column:updated_at"`
	TranscriptionRequested bool        `gorm:"column:transcription_requested"`
}

func (Video) TableName() string {
	return "videos"
}

type DownloadResult struct {
	Title     string
	VideoPath string
	CoverPath string // 源站无封面时为空字符串
}
