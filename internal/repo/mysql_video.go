package repo

import (
	"context"
	"errors"

	"mirei/internal/model"

	"gorm.io/gorm"
)

var ErrNotFound = errors.New("video not found")

type VideoRepository interface {
	//增
	Create(ctx context.Context, sourceURL string) (*model.Video, error)
	//查
	List(ctx context.Context) ([]model.Video, error)
	GetByID(ctx context.Context, id int64) (*model.Video, error)
	FindNextQueued(ctx context.Context) (*model.Video, error)
	//改
	UpdateStatus(ctx context.Context, id int64, status model.VideoStatus) error
	MarkReady(ctx context.Context, id int64, title, videoKey, coverKey string) error
	MarkFailed(ctx context.Context, id int64, errMsg string) error
}

type MySQLVideoRepository struct {
	db *gorm.DB
}

func NewMySQLVideoRepository(db *gorm.DB) *MySQLVideoRepository {
	return &MySQLVideoRepository{db: db}
}

func (r *MySQLVideoRepository) Create(
	ctx context.Context, sourceURL string,
) (*model.Video, error) {
	video := &model.Video{
		SourceURL:              sourceURL,
		Status:                 model.StatusQueued,
		TranscriptionRequested: true,
	}

	if err := r.db.WithContext(ctx).Create(video).Error; err != nil {
		return nil, err
	}

	return video, nil
}

func (r *MySQLVideoRepository) List(
	ctx context.Context,
) ([]model.Video, error) {
	videos := make([]model.Video, 0)

	err := r.db.WithContext(ctx).
		Order("created_at DESC, id DESC").
		Find(&videos).Error
	if err != nil {
		return nil, err
	}

	return videos, nil
}

func (r *MySQLVideoRepository) GetByID(
	ctx context.Context, id int64,
) (*model.Video, error) {
	var video model.Video

	err := r.db.WithContext(ctx).
		First(&video, id).Error

	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	return &video, nil
}

func (r *MySQLVideoRepository) FindNextQueued(
	ctx context.Context,
) (*model.Video, error) {
	var video model.Video

	err := r.db.WithContext(ctx).
		Where("status = ?", model.StatusQueued).
		Order("created_at ASC, id ASC").
		Take(&video).Error

	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return &video, nil
}

func (r *MySQLVideoRepository) UpdateStatus(
	ctx context.Context, id int64, status model.VideoStatus,
) error {
	return r.db.WithContext(ctx).
		Model(&model.Video{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"status": status,
		}).Error
}

func (r *MySQLVideoRepository) MarkReady(
	ctx context.Context, id int64, title, videoKey, coverKey string,
) error {
	return r.db.WithContext(ctx).
		Model(&model.Video{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"status":        model.StatusReady,
			"title":         title,
			"video_key":     videoKey,
			"cover_key":     coverKey,
			"error_message": "",
		}).Error
}

func (r *MySQLVideoRepository) MarkFailed(
	ctx context.Context, id int64, errMsg string,
) error {
	return r.db.WithContext(ctx).
		Model(&model.Video{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"status":        model.StatusFailed,
			"error_message": errMsg,
		}).Error
}

var _ VideoRepository = (*MySQLVideoRepository)(nil)
