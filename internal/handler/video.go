package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"mirei/internal/model"
	"mirei/internal/repo"
	"mirei/internal/storage"
)

type VideoHandler struct {
	repo       repo.VideoRepository
	storage    storage.ObjectStorage
	presignTTL time.Duration
}

func NewVideoHandler(
	r repo.VideoRepository,
	s storage.ObjectStorage,
	presignTTL time.Duration,
) *VideoHandler {
	return &VideoHandler{
		repo:       r,
		storage:    s,
		presignTTL: presignTTL,
	}
}

func (h *VideoHandler) RegisterRoutes(api *gin.RouterGroup) {
    api.POST("/videos", h.Create)
    api.GET("/videos", h.List)
    api.GET("/videos/:id", h.GetByID)
}

type CreateVideoRequest struct {
	URL string `json:"url"`
}

type VideoListItem struct {
	ID           int64             `json:"id"`
	SourceURL    string            `json:"source_url"`
	Title        string            `json:"title"`
	Status       model.VideoStatus `json:"status"`
	CoverURL     *string           `json:"cover_url"`
	ErrorMessage string            `json:"error_message"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
}

type VideoResponse struct {
	VideoListItem
	VideoURL *string `json:"video_url"`
}

func toVideoListItem(video *model.Video) VideoListItem {
    return VideoListItem{
        ID:           video.ID,
        SourceURL:    video.SourceURL,
        Title:        video.Title,
        Status:       video.Status,
        ErrorMessage: video.ErrorMessage,
        CreatedAt:    video.CreatedAt,
        UpdatedAt:    video.UpdatedAt,
    }
}

func validateVideoURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)

	if raw == "" {
		return "", fmt.Errorf("url is required")
	}

	u, err := url.ParseRequestURI(raw)
	if err != nil {
		return "", fmt.Errorf("invalid url")
	}

	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("unsupported url scheme")
	}

	if u.Hostname() == "" {
		return "", fmt.Errorf("url host is required")
	}

	return raw, nil
}

func (h *VideoHandler) Create(c *gin.Context) {
	// 限制请求体大小为 64KB
	c.Request.Body = http.MaxBytesReader(
		c.Writer, c.Request.Body, 64<<10,
	)

	// 检查完整请求体
	body, err := c.GetRawData()
	if err != nil || !json.Valid(body) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid request body",
		})
		return
	}

	//解析为json
	var req CreateVideoRequest
	if err := binding.JSON.BindBody(body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid request body",
		})
		return
	}

	// 校验视频链接
	sourceURL, err := validateVideoURL(req.URL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": err.Error(),
		})
		return
	}

	// 创建归档记录
	video, err := h.repo.Create(
		c.Request.Context(), sourceURL,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "failed to create video",
		})
		return
	}

	// 返回创建结果
	c.JSON(http.StatusAccepted, VideoResponse{
		VideoListItem: toVideoListItem(video),
	})
}

func (h *VideoHandler) List(c *gin.Context) {
	ctx := c.Request.Context()

	videos, err := h.repo.List(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "failed to list videos",
		})
		return
	}

	items := make([]VideoListItem, 0, len(videos))

	for _, video := range videos {
		item := toVideoListItem(&video)

		// 仅为已就绪且存在封面的视频签发链接
		if video.Status == model.StatusReady && video.CoverKey != "" {
			if coverURL, err := h.storage.PresignGet(
				ctx, video.CoverKey, h.presignTTL,
			); err != nil {
				log.Printf("presign cover for video %d: %v", video.ID, err)
			} else {
				item.CoverURL = &coverURL
			}
		}

		items = append(items, item)
	}

	c.JSON(http.StatusOK, items)
}

func (h *VideoHandler) GetByID(c *gin.Context) {
    ctx := c.Request.Context()

    // 校验视频 ID
    id, err := strconv.ParseInt(c.Param("id"), 10, 64)
    if err != nil || id <= 0 {
        c.JSON(http.StatusBadRequest, gin.H{
            "error": "invalid video id",
        })
        return
    }

    // 查询视频记录
    video, err := h.repo.GetByID(ctx, id)
    if err != nil {
        if errors.Is(err, repo.ErrNotFound) {
            c.JSON(http.StatusNotFound, gin.H{
                "error": "video not found",
            })
            return
        }

        c.JSON(http.StatusInternalServerError, gin.H{
            "error": "failed to get video",
        })
        return
    }

    // 构造响应
    resp := VideoResponse{
        VideoListItem: toVideoListItem(video),
    }

    if video.Status == model.StatusReady {
        // 签发视频播放链接
        if videoURL, err := h.storage.PresignGet(
            ctx, video.VideoKey, h.presignTTL,
        ); err != nil {
            log.Printf("presign video %d: %v", video.ID, err)
            c.JSON(http.StatusInternalServerError, gin.H{
                "error": "failed to generate video url",
            })
            return
        } else {
            resp.VideoURL = &videoURL
        }

        // 签发封面链接
        if video.CoverKey != "" {
            if coverURL, err := h.storage.PresignGet(
                ctx, video.CoverKey, h.presignTTL,
            ); err != nil {
                log.Printf("presign cover for video %d: %v", video.ID, err)
            } else {
                resp.CoverURL = &coverURL
            }
        }
    }

    c.JSON(http.StatusOK, resp)
}