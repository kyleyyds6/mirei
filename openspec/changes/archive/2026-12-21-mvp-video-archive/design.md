# Design

## Context

动机与首版范围见 [proposal.md](./proposal.md)，外部行为契约见 [video-archive/spec.md](./specs/video-archive/spec.md) 与 [video-library/spec.md](./specs/video-library/spec.md)。

当前约束与已观测环境：
- 仓库尚无业务源码、测试或工程配置文件，属于从零搭建的绿地项目。
- 目标部署场景为个人内网/本机单用户使用，暂不暴露到公网。
- 数据库已确定使用 MySQL（`utf8mb4`），视频与封面使用 S3 兼容私有对象存储（本地默认对接 RustFS，镜像 `docker.io/rustfs/rustfs:latest`）。
- 本机实测已具备 Go（`go1.27.4 windows/amd64`）、`yt-dlp`（`2026.03.17`）、`ffmpeg` 与 Podman（`6.2.0`，支持 `podman compose`）；`mysql` CLI 不在当前 PATH 中，可通过 Podman 容器挂载或执行初始化 SQL。
- 本地开发终端固定使用 **Git Bash（Windows）**，文档与引导中的命令统一采用 Bash / POSIX 语法（如 `cp`、`export`、`curl` 等，不使用 PowerShell 专属命令如 `Copy-Item`、`$env:`）；若在容器命令中传入以 `/` 开头的容器内路径被 MSYS2 自动改写，可通过 `MSYS_NO_PATHCONV=1` 规避。
- 本期优先追求结构直观、依赖精简、便于逐步学习与手工实现，同时为后续演进（并发 worker、优雅退出与崩溃恢复、SSE 进度推送、幂等去重与重试）保留清晰的分层边界。

## Goals / Non-Goals

**Goals:**
- 用单个 Go 进程完成 HTTP API、静态页面托管与后台串行归档 worker，模块职责单一、代码量小。
- 通过 `Repository`、`Downloader`、`ObjectStorage` 三个轻量接口隔离 MySQL、`yt-dlp` CLI 与 S3 客户端，避免耦合到 HTTP handler 或 worker 流程中。
- 确保对象存储桶保持私有，浏览器直接通过短时效 Presigned GET URL 读取视频流（天然支持 HTTP `Range` 拖拽）与封面，不经 Go 进程中转媒体流量。
- 规避 Windows 环境下子进程中文/Emoji 输出乱码及 MySQL 字符集截断问题。

**Non-Goals:**
- 不设计多进程部署、分布式锁、消息队列或内存事件总线。
- 不在接口层设计分页游标、复合筛选 DSL 或权限中间件。
- 不实现自动 schema migration 工具链，且不启用 GORM `AutoMigrate`；本期继续以单份幂等建表 SQL（`migrations/001_create_videos.sql`）作为表结构唯一来源。
- 不做视频二次转码与 `faststart` 重封装，尽量直接选用 `yt-dlp` 可获取的浏览器兼容封装。

## Architecture Overview

```text
Browser (LAN / localhost)
  |  HTTP JSON / GET /                      ^  Presigned GET (Range)
  v                                         |
+------------------------------------+      |
|       mirei (single Go app)        |      |
|                                    |      |
|  web (embed.FS)    handler         |      |
|                      |             |      |
|         +------------+             |      |
|         v            v             |      |
|       repo         storage --------+------+
|         ^            ^             |      |
|         |            |             |      |
|         +--- worker -+             |      |
|                |                   |      |
+----------------|-------------------+      |
      |          |            |             |
      | SQL      | exec       | S3 API      |
      v          v            v             |
   [MySQL]  [yt-dlp+ffmpeg] [RustFS / S3]---+
    videos       |           videos/<id>/video.<ext>
                 v           videos/<id>/cover.<ext>
           <TEMP_DIR>/<id>/
```

### 建议目录布局

```text
mirei/
+-- cmd/mirei/main.go             # 加载配置、初始化依赖、启动 worker 与 HTTP server
+-- internal/
|   +-- config/config.go          # 从环境变量读取并校验运行配置
|   +-- model/video.go            # Video 领域结构与状态常量
|   +-- repo/mysql_video.go       # MySQL 数据访问实现
|   +-- downloader/ytdlp.go       # 封装 yt-dlp CLI 调用与产物定位
|   +-- storage/s3.go             # S3 兼容客户端封装（上传与预签名）
|   +-- worker/worker.go          # 单 goroutine 轮询调度与状态推进
|   +-- handler/video.go          # REST API、参数校验与响应序列化
+-- web/
|   +-- embed.go                  # //go:embed 导出静态资源
|   +-- index.html                # 提交表单、卡片列表与页内 <video> 播放器
|   +-- style.css                 # 基础样式（可选合并进 HTML）
|   +-- app.js                    # fetch 调用、轮询刷新与状态渲染
+-- migrations/
|   +-- 001_create_videos.sql     # videos 建表脚本
+-- docker-compose.yml            # 本地 MySQL 8 + RustFS（Podman Compose 编排）
+-- .env.example                  # 环境变量示例与说明
```

### 核心类型与接口签名

> 以下仅定义边界契约，具体实现由开发者按包完成。

```go
type VideoStatus string

const (
    StatusQueued      VideoStatus = "queued"
    StatusDownloading VideoStatus = "downloading"
    StatusUploading   VideoStatus = "uploading"
    StatusReady       VideoStatus = "ready"
    StatusFailed      VideoStatus = "failed"
)

type Video struct {
    ID           int64       `gorm:"primaryKey;autoIncrement;column:id"`
    SourceURL    string      `gorm:"column:source_url"`
    Title        string      `gorm:"column:title"`
    Status       VideoStatus `gorm:"column:status"`
    VideoKey     string      `gorm:"column:video_key"`
    CoverKey     string      `gorm:"column:cover_key"`
    ErrorMessage string      `gorm:"column:error_message"`
    CreatedAt    time.Time   `gorm:"column:created_at"`
    UpdatedAt    time.Time   `gorm:"column:updated_at"`
}

func (Video) TableName() string { return "videos" }

type DownloadResult struct {
    Title     string
    VideoPath string
    CoverPath string // 源站无封面时为空字符串
}

type VideoRepository interface {
    Create(ctx context.Context, sourceURL string) (*Video, error)
    List(ctx context.Context) ([]Video, error)
    GetByID(ctx context.Context, id int64) (*Video, error) // 未找到时将 gorm.ErrRecordNotFound 转为自定义 ErrNotFound
    FindNextQueued(ctx context.Context) (*Video, error)    // 按 created_at ASC, id ASC 取 1 条，队列为空时返回 nil, nil
    UpdateStatus(ctx context.Context, id int64, status VideoStatus) error
    MarkReady(ctx context.Context, id int64, title, videoKey, coverKey string) error
    MarkFailed(ctx context.Context, id int64, errMsg string) error
}

type Downloader interface {
    Download(ctx context.Context, sourceURL, outputDir string) (*DownloadResult, error)
}

type ObjectStorage interface {
    EnsureBucket(ctx context.Context) error
    UploadFile(ctx context.Context, objectKey, filePath, contentType string) error
    PresignGet(ctx context.Context, objectKey string, expiry time.Duration) (string, error)
}
```

> GORM 关键约定：
> - 初始化 `gorm.Open` 时配置 `NowFunc: func() time.Time { return time.Now().UTC() }`，使 Go 侧生成的时间戳与 DSN 的 `loc=UTC` 保持一致。
> - `UpdateStatus`、`MarkReady`、`MarkFailed` 使用 `Updates(map[string]any{...})` 而非 struct 更新，避免 GORM 忽略空字符串零值（如无封面时的 `cover_key: ""` 或重置 `error_message: ""`）。

## Data & API Contracts

### MySQL 表结构（`migrations/001_create_videos.sql`）

单表 `videos`，表级字符集 `utf8mb4`、排序规则 `utf8mb4_0900_ai_ci`（MySQL 8 默认，完整支持中文与 Emoji 标题）：

| 列名 | 类型 | 约束 / 默认值 | 说明 |
| --- | --- | --- | --- |
| `id` | `BIGINT UNSIGNED` | `PRIMARY KEY AUTO_INCREMENT` | 主键 |
| `source_url` | `VARCHAR(2048)` | `NOT NULL` | 用户提交的原始视频链接 |
| `title` | `VARCHAR(512)` | `NOT NULL DEFAULT ''` | 提取后的标题，下载完成前为空 |
| `status` | `VARCHAR(32)` | `NOT NULL DEFAULT 'queued'` | `queued` / `downloading` / `uploading` / `ready` / `failed` |
| `video_key` | `VARCHAR(512)` | `NOT NULL DEFAULT ''` | 视频对象键，如 `videos/12/video.mp4` |
| `cover_key` | `VARCHAR(512)` | `NOT NULL DEFAULT ''` | 封面对象键，无封面时为空 |
| `error_message` | `VARCHAR(2048)` | `NOT NULL DEFAULT ''` | 截断后的可读错误信息 |
| `created_at` | `DATETIME(3)` | `NOT NULL DEFAULT CURRENT_TIMESTAMP(3)` | 创建时间（UTC，DSN 配置 `parseTime=true&loc=UTC`） |
| `updated_at` | `DATETIME(3)` | `NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3)` | 更新时间 |

建议建联合索引 `idx_videos_status_created (status, created_at, id)`，兼顾 worker 拉取最早排队记录的顺序查询。MySQL DSN 需携带 `charset=utf8mb4&parseTime=true&loc=UTC`。入库 `title` 前按 rune 截断至 `500` 字符以内，`error_message` 按 rune 截断至 `2000` 字符以内，防止超长内容触发写库错误。

### 对象存储键与本地暂存路径

- 本地暂存目录：`<TEMP_DIR>/<video_id>/`（每次执行前使用 `os.MkdirAll` 创建独立子目录，结束后无条件 `defer os.RemoveAll`）。
- 视频对象键：`videos/<video_id>/video<ext>`（例如 `videos/12/video.mp4`），`Content-Type` 依据扩展名映射（如 `.mp4` -> `video/mp4`，`.webm` -> `video/webm`，`.mkv` -> `video/x-matroska`，兜底 `application/octet-stream`）。
- 封面对象键：`videos/<video_id>/cover<ext>`（例如 `videos/12/cover.webp` 或 `.jpg`），`Content-Type` 通过 `mime.TypeByExtension` 或常见图片映射表确定（兜底 `application/octet-stream`）。

### REST API 契约

错误响应统一格式：`{"error": "<可读提示>"}`，响应头 `Content-Type: application/json; charset=utf-8`。

1. **`POST /api/videos`**
   - 请求体示例为 `{"url": "https://..."}`。用 `http.MaxBytesReader` 将请求体限制为 64 KiB（65,536 字节），再用 `c.GetRawData()` 读完受限的请求体。通过 `json.Valid(body)` 确认整个请求体只有一个合法的 JSON 值，拒绝尾随的非空白内容。
   - 用 `binding.JSON.BindBody(body, &req)` 直接从已读取的字节绑定到 `CreateVideoRequest`，执行已声明的 `binding` 标签校验，无需重建 `c.Request.Body`。随后用 `validateVideoURL` 对 `url` 执行 `strings.TrimSpace`，再用 `url.ParseRequestURI` 解析，要求 `Scheme` 为 `http` 或 `https` 且 `Host != ""`。
   - 成功：`202 Accepted`（`c.JSON(http.StatusAccepted, ...)`），返回 `VideoResponse`（此时 `status: "queued"`、`cover_url: null`、`video_url: null`）。
   - 请求体超过大小限制、读取失败、JSON 格式错误、绑定失败或 URL 非法时，返回 `400 Bad Request`，不创建归档记录。数据库写入失败时返回 `500 Internal Server Error`。
2. **`GET /api/videos`**
   - 成功：`200 OK`，返回 `[]VideoListItem`（无记录时初始化为空切片 `make([]VideoListItem, 0)`，确保序列化为 `[]` 而非 `null`），按 `created_at DESC, id DESC` 排序。
   - 字段：`id`、`source_url`、`title`、`status`、`cover_url`（`*string`，仅 `ready` 且 `cover_key != ""` 时签发，签发异常时记录日志并置 `null` 以免单条坏封面阻断整个列表）、`error_message`、`created_at`（RFC3339）、`updated_at`（RFC3339）。
3. **`GET /api/videos/{id}`**（Gin 路由注册写作 `GET /api/videos/:id`）
   - 通过 `c.Param("id")` 读取并校验正整数（`strconv.ParseInt(raw, 10, 64)` 且 `id > 0`），非法返回 `400 Bad Request`，未找到返回 `404 Not Found`。
   - 成功：`200 OK`，在列表字段基础上增加 `video_url`（`*string`）。仅当 `status == "ready"` 时实时生成 `video_url`；若 `video_url` 预签名失败，返回 `500 Internal Server Error`。
4. **`GET /`**（及 `/app.js`、`/style.css`）
   - 在 Gin 中将接口挂在 `r.Group("/api")` 下，并通过 `r.NoRoute` 托管 Go `embed.FS` 静态资源（避免根路径通配与 `/api/videos` 冲突；对未命中的 `/api/*` 路径返回 JSON `404`）。前端默认每 `3s` 轮询一次 `GET /api/videos`，同时提供手动刷新按钮；提交成功后清空输入框并立即拉取一次列表；点击 `ready` 卡片后请求 `GET /api/videos/{id}` 将返回的 `video_url` 赋给页内 `<video controls>` 元素。

### 环境变量配置（`.env.example`）

> **按需渐进扩展原则**：`.env.example` 保留完整环境变量清单供本地部署参考，但 `internal/config` 不在骨架阶段一次性定义全部字段，而是随各模块开发进度逐步追加字段、校验与单元测试，避免过早引入未使用的配置概念。

| 变量名 | 引入阶段 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- | --- |
| `MYSQL_DSN` | `1.3`（MySQL） | 是 | - | MySQL 连接串（含 `charset=utf8mb4&parseTime=true&loc=UTC`） |
| `S3_ENDPOINT` | `3.1`（RustFS/S3） | 是 | - | S3 兼容服务地址（如 `127.0.0.1:9000` 或局域网 IP:9000） |
| `S3_REGION` | `3.1`（RustFS/S3） | 否 | `us-east-1` | 显式提供区域，避免预签名时产生额外 region 探测请求 |
| `S3_BUCKET` | `3.1`（RustFS/S3） | 是 | `mirei-videos` | 私有存储桶名称（启动时确保存在） |
| `S3_ACCESS_KEY` | `3.1`（RustFS/S3） | 是 | - | 访问密钥 ID |
| `S3_SECRET_KEY` | `3.1`（RustFS/S3） | 是 | - | 访问密钥 Secret |
| `S3_USE_SSL` | `3.1`（RustFS/S3） | 否 | `false` | 本地 RustFS 默认关闭，对接云端 HTTPS 对象存储时设为 `true` |
| `YTDLP_BIN` | `3.2`（下载器） | 否 | `yt-dlp` | `yt-dlp` 可执行文件名或绝对路径 |
| `YTDLP_PROXY` | `3.2`（下载器） | 否 | 空 | 可选代理 URL（如 `http://127.0.0.1:7890`），直连留空 |
| `YTDLP_COOKIES_FILE` | `3.2`（下载器） | 否 | 空 | 可选 Netscape 格式 `cookies.txt` 路径，无需登录态留空 |
| `TEMP_DIR` | `4.1`（Worker） | 否 | `<os.TempDir>/mirei` | 单任务临时下载根目录 |
| `POLL_INTERVAL` | `4.1`（Worker） | 否 | `2s` | 后台 worker 轮询队列间隔（正时长） |
| `HTTP_ADDR` | `5.2`（HTTP 入口） | 否 | `:8080` | HTTP 监听地址 |
| `PRESIGN_TTL` | `5.2`（HTTP 入口） | 否 | `15m` | Presigned GET URL 有效期（Go duration 正时长） |

## Worker Processing Flow

后台只启动 1 个 goroutine，以固定间隔轮询 MySQL，串行处理单条记录：

```text
loop on ticker(POLL_INTERVAL):
    video = repo.FindNextQueued()
    if none -> continue
    if db error -> log error and continue
    processOne(video)

processOne(video):
    jobDir = filepath.Join(tempDir, strconv.FormatInt(video.ID, 10))
    mkdirAll(jobDir)
    defer os.RemoveAll(jobDir)

    repo.UpdateStatus(video.ID, "downloading")
    result, err = downloader.Download(ctx, video.SourceURL, jobDir)
    if err != nil:
        repo.MarkFailed(video.ID, truncateRunes(err.Error(), 2000))
        return

    repo.UpdateStatus(video.ID, "uploading")
    videoKey = fmt.Sprintf("videos/%d/video%s", video.ID, ext(result.VideoPath))
    uploadFile(videoKey, result.VideoPath, detectVideoMIME(ext))
    if err != nil -> MarkFailed and return

    coverKey = ""
    if result.CoverPath != "":
        coverKey = fmt.Sprintf("videos/%d/cover%s", video.ID, ext(result.CoverPath))
        uploadFile(coverKey, result.CoverPath, detectImageMIME(ext))
        if err != nil -> MarkFailed and return

    repo.MarkReady(video.ID, truncateRunes(result.Title, 500), videoKey, coverKey)
    // 若 MarkReady 失败则记录日志，必要时尝试 MarkFailed
```

### `yt-dlp` 调用约定

- 核心参数：`--no-playlist`、`--no-progress`、`-f "bv*[vcodec^=avc1][ext=mp4]+ba[ext=m4a]/bv*[ext=mp4]+ba[ext=m4a]/b[ext=mp4]/bv*+ba/b"`、`--merge-output-format mp4`、`--write-thumbnail`、`--write-info-json`、`-o <jobDir>/media.%(ext)s`。
- 可选参数：仅当 `YTDLP_PROXY != ""` 时追加 `--proxy <value>`；仅当 `YTDLP_COOKIES_FILE != ""` 时追加 `--cookies <value>`。
- 输出捕获：合并捕获 `stdout` / `stderr` 缓冲区，命令返回非零退出码时将尾部截断文本包装为错误返回（优先保留尾部，因为 `yt-dlp` 的 `ERROR:` 行通常在输出末尾）。
- 产物解析：
  1. 读取 `<jobDir>/media.info.json`（UTF-8 JSON）解析 `title`（及可选 `requested_downloads[0].filepath` 作为视频路径首选）。
  2. 若首选路径不存在，则扫描 `<jobDir>` 目录，按视频扩展名白名单（`.mp4`、`.mkv`、`.webm`、`.mov`）定位唯一视频文件。
  3. 扫描 `<jobDir>` 目录，按图片扩展名白名单（`.jpg`、`.jpeg`、`.png`、`.webp`）查找封面文件；未找到时返回空 `CoverPath`。

## Decisions

1. **HTTP 路由与数据库访问选用 Gin（`github.com/gin-gonic/gin`）+ GORM（`gorm.io/gorm` + `gorm.io/driver/mysql`）**
   - 依据：Gin 与 GORM 是 Go Web 后端最主流的工程组合，可简化 JSON 绑定/响应、路由分组、内置 `Logger`/`Recovery` 中间件以及单表 CRUD 映射；同时仍通过 `VideoRepository` 接口隔离 ORM、继续以 `migrations/001_create_videos.sql` 管理表结构（不启用 `AutoMigrate`），且相关依赖与配置项均随对应模块开发按需引入。
   - 备选：标准库 `net/http` + `database/sql`（依赖最少、行为最透明，但手工处理路由、JSON 与 `Rows.Scan` 样板代码较多）。

2. **MySQL 单表 `videos` + 单 goroutine 轮询，暂不拆分 `jobs` 表**
   - 依据：首版固定“单次提交 = 单视频归档”且无重试历史和并发 worker，单表字段直观，轮询 SQL 只需 `WHERE status = 'queued' ORDER BY created_at ASC, id ASC LIMIT 1`，免去锁争抢复杂度。
   - 备选：拆分 `videos` + `jobs` 表并配合 `SELECT ... FOR UPDATE SKIP LOCKED` 或 Redis 队列（留待后续 Phase 2/4 演进，便于直观体会单表与队列解耦的价值）。

3. **本地 S3 服务端选用 RustFS（`docker.io/rustfs/rustfs:latest`），Go 客户端继续选用 `github.com/minio/minio-go/v7`**
   - 依据：MinIO 已下架 Docker Hub / Quay.io 公开镜像并进入维护态，RustFS 为 Apache-2.0 开源 S3 兼容对象存储，同样提供 `9000`（S3 API）与 `9001`（Web 控制台）端口。Go 侧保留 `minio-go/v7` 是因为它相比 `aws-sdk-go-v2` 初始化更精简，`BucketExists`/`MakeBucket`、`FPutObject`、`PresignedGetObject` 接口直观，且走标准 S3 Signature V4，可直接对接 RustFS 以及后续的 Cloudflare R2、AWS S3 或其他 S3 兼容存储。配合显式 `S3_REGION`，预签名在本地完成计算。
   - 备选：`aws-sdk-go-v2/service/s3`（功能更全、生态标准，需要时仅替换 `internal/storage/s3.go` 实现即可）；对象存储服务端也可替换为 Chainguard MinIO 镜像、SeaweedFS 或 Garage。

4. **通过 `--write-info-json` 读取标题，而非解析 stdout**
   - 依据：在 Windows 上 `yt-dlp` 直接向终端/管道打印标题容易遇到代码页乱码或与警告日志混杂；写入 UTF-8 的 `media.info.json` 后用 `encoding/json` 解析更稳定，且单次调用即可同时拿到视频、封面与标题。
   - 备选：先 `--dump-json` 再下载（多一次对源站的请求，容易触发限流）。

5. **内置静态单页（`embed.FS`）+ 轮询刷新**
   - 依据：省去 Node 构建链与前后端跨域（CORS）配置，编译后单二进制即可运行；所有数据均走 `/api/videos` JSON 契约，后续随时可替换为独立 Vue/React 前端或把轮询平滑替换为 SSE。
   - 备选：独立 Vite 前端工程 / SSE 推送（增加 Phase 1 上手成本，延后至后续迭代）。

6. **错误日志优先保留尾部文本并按 rune 截断**
   - 依据：`yt-dlp` 失败时前面常输出提取步骤与 warning，关键 `ERROR:` 通常在末尾；按 `[]rune` 而非字节切片截断，可避免把多字节中文字符切半导致 MySQL 写入非法 UTF-8。

## Risks / Trade-offs

- **[进程中途崩溃导致僵尸任务与临时文件残留]** → 若服务在 `downloading` 或 `uploading` 阶段被强杀，记录会停留在中间态且 `<TEMP_DIR>/<id>/` 不会触发 `defer` 清理。MVP 接受此局限，开发期手工删除目录并更新数据库状态；后续在 Phase 2 通过优雅退出与启动恢复补齐。
- **[上传成功后写库失败产生孤儿对象]** → 对象键已统一隔离在 `videos/<id>/` 前缀下，便于人工定位清理；通过“先传对象再 `MarkReady`”确保用户不会看到指向不存在对象的 `ready` 记录。
- **[局域网跨设备访问时预签名 URL 不可达]** → 若 `S3_ENDPOINT` 设为 `127.0.0.1:9000`，仅本机浏览器可播放，同局域网其他设备会请求到自身回环地址。在 `.env.example` 中明确提示：跨设备内网访问时需填写宿主机局域网 IP（签名 host 必须与浏览器实际访问的 host 一致，否则 S3 校验签名失败）。
- **[部分源站编码兼容性或访问限制]** → 格式选择器已优先偏向 H.264/MP4 + AAC/M4A，但少数视频可能回退到 `.mkv`/`.webm` 或 HEVC/AV1 编码，取决于浏览器解码支持；B 站高画质、YouTube 风控或 X 登录限制可通过配置 `YTDLP_PROXY` 与 `YTDLP_COOKIES_FILE` 缓解。
- **[重复提交导致重复归档]** → 本期不做去重，同一链接提交两次会独立下载并占两份存储；作为 Phase 4 独立迭代引入。
- **[本机缺少 `mysql` CLI]** → `docker-compose.yml` 将 `migrations/001_create_videos.sql` 挂载至 MySQL 容器的 `/docker-entrypoint-initdb.d/`，首次初始化自动建表；重复执行或排查时通过 `podman compose exec -T mysql mysql -u... -p... mirei` 操作。
- **[X 单条推文包含多个视频]** → `--no-playlist` 对单推多视频的行为依赖 `yt-dlp` 版本，可能产出多个编号文件；MVP 若扫描到多个视频文件，可取排序后的首个文件（并在后续按需扩展多条目支持）。

## Migration Plan

1. 确认 Podman 虚拟机已启动（`podman machine start`），再使用 `podman compose up -d` 启动本地 MySQL 8 与 RustFS（镜像 `docker.io/rustfs/rustfs:latest`，开启 `RUSTFS_CONSOLE_ENABLE=true` 并配置 `RUSTFS_ACCESS_KEY`/`RUSTFS_SECRET_KEY`；MySQL 首次启动自动挂载执行 `migrations/001_create_videos.sql` 建表，数据通过 Podman named volume 持久化；若拉取遇到短镜像名解析报错，将镜像名补全 `docker.io/` 前缀）。
2. 在 Git Bash 中执行 `cp .env.example .env` 复制环境文件，填写 `MYSQL_DSN`、`S3_ENDPOINT`、`S3_BUCKET`、`S3_ACCESS_KEY`、`S3_SECRET_KEY`，按需补充 `YTDLP_PROXY` 与 `YTDLP_COOKIES_FILE`；启动服务前可在当前会话执行 `set -a && source .env && set +a`（或逐项 `export`）注入环境变量。
3. 运行 `go run ./cmd/mirei`，启动时通过 `gorm.Open` 建立 MySQL 连接并经 `db.DB()` 获取底层 `*sql.DB` 执行 `PingContext` 校验连通性，再调用 `EnsureBucket` 自动创建缺失的私有 RustFS 存储桶（默认不开放匿名读取策略）。
4. 浏览器访问 `http://localhost:8080`，提交一条可访问的测试视频链接，验证状态流转、RustFS 中生成的 `videos/<id>/` 对象、本地临时目录清理与页内播放。
5. **回滚策略**：本项目为全新服务，无存量数据迁移；如需重置本地环境，停止 Go 进程并执行 `podman compose down -v` 即可清空本地数据库与对象存储卷。
