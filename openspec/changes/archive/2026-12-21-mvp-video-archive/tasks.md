# Tasks

## 1. 环境初始化与基础骨架

- [x] 1.1 初始化 Go 模块与基础仓库文件：执行 `go mod init` 创建 `go.mod`，引入 `github.com/go-sql-driver/mysql` 与 `github.com/minio/minio-go/v7`，并新建 `.gitignore`（忽略 `.env`、编译产物与本地临时目录）；验收：`go mod tidy` 执行成功且 `go.mod` 包含上述依赖。
- [x] 1.2 编写数据库初始化脚本与本地依赖编排：新建 `migrations/001_create_videos.sql`（创建 `utf8mb4` 字符集、`utf8mb4_0900_ai_ci` 排序规则的 `videos` 表与联合索引 `idx_videos_status_created`）、`docker-compose.yml`（编排 MySQL 8 并挂载 `migrations/` 至 `/docker-entrypoint-initdb.d/`，编排 RustFS（`docker.io/rustfs/rustfs:latest`）的 `9000`/`9001` 端口、`RUSTFS_CONSOLE_ENABLE=true`、访问密钥与 `/data` 持久化卷）及 `.env.example`（列出所有环境变量并备注局域网跨设备访问时 `S3_ENDPOINT` 需填宿主机局域网 IP）；验收：启动 Podman 虚拟机（`podman machine start`）并执行 `podman compose up -d` 后两个容器均运行正常，通过 `podman compose exec -T mysql mysql -u<user> -p<pass> -e "SHOW CREATE TABLE mirei.videos;"` 可看到 `utf8mb4` 表定义，且 RustFS 控制台可访问。
- [x] 1.3 实现领域模型与最小配置骨架：新建/精简 `internal/model/video.go`（定义 `VideoStatus` 常量、`Video` 与 `DownloadResult` 结构体）与 `internal/config/config.go`（采用按需渐进扩展策略，本步仅加载并校验下一阶段马上要用的 `MYSQL_DSN` 以及通用环境变量解析辅助函数，其余模块配置留待对应任务再追加）；验收：编写对应配置单元测试并运行 `go test ./internal/config/...`，覆盖 `MYSQL_DSN` 缺失报错与合法配置正常返回。

## 2. 数据持久层（MySQL）

- [x] 2.1 引入 GORM 并实现 MySQL 仓储：按需执行 `go get gorm.io/gorm gorm.io/driver/mysql`，为 `model.Video` 补充 `gorm` 字段标签与 `TableName()`（映射 `videos` 表，不启用 `AutoMigrate`）；在 `internal/repo/mysql_video.go` 中定义 `VideoRepository` 接口与 `ErrNotFound` 错误哨兵，基于 `*gorm.DB`（调用 `WithContext(ctx)`）实现 `Create`、`List`（按 `created_at DESC, id DESC`）、`GetByID`（将 `gorm.ErrRecordNotFound` 转为 `ErrNotFound`）、`FindNextQueued`（按 `created_at ASC, id ASC LIMIT 1`，队列为空返回 `nil, nil`）、`UpdateStatus`、`MarkReady` 与 `MarkFailed`（更新可能为空串的字段时使用 `Updates(map[string]any{...})`）；验收：执行 `go build ./internal/repo/...` 编译通过，空结果集查询 `List` 返回非 `nil` 空切片。
- [x] 2.2 验证 MySQL 仓储读写行为：使用 `gorm.Open(mysql.Open(dsn), &gorm.Config{NowFunc: ...UTC})` 连接本地 MySQL 8，验证创建 `queued` 记录、保存含中文与 Emoji 的标题、FIFO 顺序读取 `FindNextQueued`、`GetByID` 未命中返回 `ErrNotFound` 以及 `MarkReady`/`MarkFailed` 状态更新；验收：运行对应集成测试（`go test ./internal/repo/...`）通过，或查库确认 Emoji 字符完整无乱码且时间字段解析正常。

## 3. 对象存储与视频抓取适配器

- [x] 3.1 扩展 S3 配置并实现对象存储封装：按需向 `internal/config/config.go` 追加 `S3_ENDPOINT`、`S3_REGION`（默认 `us-east-1`）、`S3_BUCKET`、`S3_ACCESS_KEY`、`S3_SECRET_KEY`、`S3_USE_SSL`（默认 `false`）及对应单元测试；在 `internal/storage/s3.go` 中定义 `ObjectStorage` 接口，基于 `minio-go/v7`（显式配置 `S3_REGION`）实现 `EnsureBucket`（仅在不存在时创建私有桶，不设置匿名读策略）、`UploadFile`（按文件扩展名设置 `Content-Type`）与 `PresignGet`（生成短时效 GET 预签名链接）；验收：`go test ./internal/config/...` 通过，且对接本地 RustFS 验证上传样例文件后，直接匿名访问对象地址被拒绝（HTTP `403`），而通过 `PresignGet` 生成的链接可成功下载并支持 `Range` 字节范围请求。
- [x] 3.2 扩展 `yt-dlp` 配置并实现下载封装：按需向 `internal/config/config.go` 追加 `YTDLP_BIN`（默认 `yt-dlp`）、可选可留空的 `YTDLP_PROXY` 与 `YTDLP_COOKIES_FILE` 及对应单元测试；在 `internal/downloader/ytdlp.go` 中定义 `Downloader` 接口，通过 `exec.CommandContext` 调用 `yt-dlp`（固定携带 `--no-playlist`、`--no-progress`、优先 MP4 兼容格式选择器、`--merge-output-format mp4`、`--write-thumbnail`、`--write-info-json` 与 `-o <outputDir>/media.%(ext)s`，按配置可选追加 `--proxy` 与 `--cookies`），合并捕获输出并在失败时返回尾部可读错误文本；从 UTF-8 `media.info.json` 解析 `title` 并定位视频文件及可选封面文件（无封面时 `CoverPath` 为空）；验收：`go test ./internal/config/...` 通过，且在 `internal/downloader/` 下使用本地构造的 `media.info.json` 与样例文件编写单元测试，运行 `go test ./internal/downloader/...` 验证含 Emoji 标题解析、视频路径定位及有/无封面分支均通过。

## 4. 串行后台归档 Worker

- [x] 4.1 扩展 Worker 配置并实现串行后台归档 Worker：按需向 `internal/config/config.go` 追加 `TEMP_DIR`（默认 `<os.TempDir>/mirei`）与 `POLL_INTERVAL`（默认 `2s`，校验正时长）及对应单元测试；在 `internal/worker/worker.go` 中实现按 `POLL_INTERVAL` 串行拉取 `FindNextQueued` 的循环与 `processOne` 流程，为每条记录创建独立目录 `<TEMP_DIR>/<id>/` 并用 `defer os.RemoveAll` 兜底清理；按 `downloading` -> 下载 -> `uploading` -> 上传视频（及可选封面）-> `MarkReady` 推进状态，入库 `title` 前按 rune 截断至 `500` 字符，任一阶段失败均调用 `MarkFailed` 写入保留尾部的截断错误（最多 `2000` rune）且不退出循环；验收：`go test ./internal/config/...` 通过，且使用 Fake 版 `VideoRepository`、`Downloader`、`ObjectStorage` 编写单元测试并运行 `go test ./internal/worker/...`，验证成功（含无封面）、下载失败、上传失败不置 `ready`、前一条失败后继续处理下一条，以及成功与失败后临时目录均已删除。

## 5. REST API 与入口装配

- [x] 5.1 引入 Gin 并实现视频归档与查询 HTTP 接口：按需执行 `go get github.com/gin-gonic/gin`，在 `internal/handler/video.go` 中基于 `*gin.Context` 实现路由注册（`RegisterRoutes`）与 3 个处理器：`POST /api/videos`（请求体上限为 64 KiB，检查完整 JSON 后用 `binding.JSON.BindBody` 复用已读字节，再校验链接协议为 `http` 或 `https` 且包含主机名，非法请求返回 `400` 且不入库，入库成功返回 `202 Accepted`）、`GET /api/videos`（空库返回 `[]`，`ready` 且有封面时签发 `cover_url`，否则为 `null`）与 `GET /api/videos/:id`（通过 `c.Param("id")` 校验正整数，非法返回 `400`，不存在返回 `404`，`ready` 时签发 `video_url` 且签发失败返回 `500`，非 `ready` 时 `video_url` 为 `null`），统一使用 `c.JSON` 返回错误 `{"error": "..."}`；验收：使用 `gin.SetMode(gin.TestMode)`、`gin.New()`、`net/http/httptest` 与 Fake 依赖编写单元测试，覆盖恰好 65,536 字节的合法请求、超限请求、尾随非空白内容、字段类型错误及非法链接，运行 `go test ./internal/handler/...` 全部通过。
- [x] 5.2 扩展 HTTP 配置、嵌入静态资源并完成服务启动入口：按需向 `internal/config/config.go` 追加 `HTTP_ADDR`（默认 `:8080`）与 `PRESIGN_TTL`（默认 `15m`，校验正时长）及对应单元测试；新建 `web/embed.go`（先配套基础 `web/index.html` 占位）与 `cmd/mirei/main.go`，依次完成配置加载、通过 `gorm.Open` 建立 MySQL 连接（配置 UTC `NowFunc`）并经 `db.DB()` 调用 `PingContext`、S3 客户端初始化与 `EnsureBucket`、启动后台 worker goroutine、初始化 Gin 引擎注册 `/api` 路由组并通过 `NoRoute` 托管 `embed.FS` 静态资源（未知 `/api/*` 返回 JSON `404`），最后监听 `HTTP_ADDR`；验收：`go test ./internal/config/...` 通过，执行 `go run ./cmd/mirei` 成功启动且无报错，请求 `GET /api/videos` 返回 `200` 与 `[]`，向 `POST /api/videos` 提交非法链接返回 `400` 与 JSON 错误提示。

## 6. 极简内网单页界面

- [x] 6.1 完成前端交互页面：编写 `web/index.html`、`web/style.css`（可选内联）与 `web/app.js`，实现顶部链接提交表单（调用 `POST /api/videos`，成功后清空输入框并立即刷新列表，失败在页内显示错误提示）、归档列表（展示封面或占位样式、标题未就绪时回退展示 `source_url`、状态标签及 `failed` 时的 `error_message`）、每 `3s` 定时轮询与手动刷新按钮，以及点击 `ready` 卡片时调用 `GET /api/videos/{id}` 打开页内 `<video controls>` 播放器（非 `ready` 卡片不触发播放）；验收：浏览器打开 `http://localhost:8080`，开发者工具无 JS/静态资源报错，非法链接提交能看到页内提示，非 `ready` 卡片点击无播放请求发出。

## 7. 端到端联调与收尾验证

- [x] 7.1 执行完整端到端人工验收并确认构建通过：保持 `podman compose` 与 `go run ./cmd/mirei` 运行，依次验证：（1）提交 1 条可访问的单视频链接，页面无需整页刷新即可从 `queued` -> `downloading` -> `uploading` -> `ready`，标题与封面正确显示，页内 `<video>` 可正常播放并拖动进度条；（2）连续提交 2 条链接，确认按提交顺序串行处理；（3）提交 1 条附带播放列表参数的视频链接，确认仅归档当前单视频；（4）提交 1 条无效/不可访问链接，确认进入 `failed` 状态并展示截断错误信息，且后续合法链接仍能正常归档；（5）检查 RustFS 私有桶内存在对应 `videos/<id>/` 对象且 `<TEMP_DIR>` 中已无残留子目录；验收：上述 5 项均符合 `video-archive` 与 `video-library` 规范，且 `go test ./...` 与 `go build ./cmd/mirei` 执行成功。
