package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/gin-gonic/gin"

	"mirei/internal/config"
	"mirei/internal/downloader"
	"mirei/internal/handler"
	"mirei/internal/repo"
	"mirei/internal/storage"
	"mirei/internal/worker"
	"mirei/web"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	// 加载配置
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	// 初始化 MySQL
	db, err := gorm.Open(mysql.Open(cfg.MySQLDSN), &gorm.Config{
		NowFunc: func() time.Time {
			return time.Now().UTC()
		},
	})
	if err != nil {
		return fmt.Errorf("open mysql: %w", err)
	}

	// 获取底层数据库连接池
	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("get sql db: %w", err)
	}
	defer sqlDB.Close()

	// 检查数据库连通性
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := sqlDB.PingContext(ctx); err != nil {
		return fmt.Errorf("ping mysql: %w", err)
	}

	// 初始化对象存储
	s3, err := storage.NewS3Storage(cfg)
	if err != nil {
		return fmt.Errorf("init s3 storage: %w", err)
	}

	// 确保存储桶存在
	bucketCtx, cancelBucket := context.WithTimeout(
		context.Background(), 10*time.Second,
	)
	defer cancelBucket()

	if err := s3.EnsureBucket(bucketCtx); err != nil {
		return fmt.Errorf("ensure bucket: %w", err)
	}

	// 初始化视频仓储与下载器
	videoRepo := repo.NewMySQLVideoRepository(db)
	dl := downloader.NewYTDLPDownloader(cfg)

	// 组装 Worker
	w := worker.NewWorker(cfg, videoRepo, dl, s3)

	// 启动后台 Worker
	workerCtx, cancelWorker := context.WithCancel(context.Background())

	var wg sync.WaitGroup

	wg.Go(func() {
		w.Run(workerCtx)
	})

	defer func() {
		cancelWorker()
		wg.Wait()
	}()
	// 初始化视频处理器
	videoHandler := handler.NewVideoHandler(
		videoRepo,
		s3,
		cfg.PresignTTL,
	)

	// 初始化路由
	r := newRouter(videoHandler)

	// 启动 HTTP 服务
	return r.Run(cfg.HTTPAddr)
}

func newRouter(videoHandler *handler.VideoHandler) *gin.Engine {
	r := gin.Default()

	// 注册 API 路由
	videoHandler.RegisterRoutes(r.Group("/api"))

	// 静态资源服务
	fileServer := http.FileServerFS(web.FS)

	r.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path

		// 未匹配的 API 请求
		if path == "/api" || strings.HasPrefix(path, "/api/") {
			c.JSON(http.StatusNotFound, gin.H{
				"error": "api not found",
			})
			return
		}

		// 静态资源仅允许 GET 和 HEAD
		if c.Request.Method != http.MethodGet &&
			c.Request.Method != http.MethodHead {
			c.Status(http.StatusNotFound)
			return
		}

		fileServer.ServeHTTP(c.Writer, c.Request)
	})

	return r
}
