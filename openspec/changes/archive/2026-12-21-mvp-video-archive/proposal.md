# Proposal

## Why

平时在 B 站、YouTube、X 等平台收藏的视频容易下架或失效；同时 `mirei` 目前是空仓库，需要先通过一个最小可行闭环（Phase 1 MVP）把外链归档的核心链路跑通，便于循序渐进地学习后端异步任务、外部命令行编排与对象存储，并在后续迭代中逐步叠加可靠性与可观测性能力。

## What Changes

本次变更从零搭建 `mirei` 的首版内网单人视频归档服务（单视频最小闭环）：

- 新增 Go 单体 Web 服务与极简内置前端页面，用于提交单个视频链接、展示归档列表与当前状态（定时轮询刷新），以及在线播放已归档视频。
- 新增 MySQL 单表 `videos`（`utf8mb4`），持久化视频原链接、标题、状态（`queued` / `downloading` / `uploading` / `ready` / `failed`）、对象存储键与失败原因。
- 新增 1 个串行后台 worker，轮询 MySQL 中最早的 `queued` 记录，通过 `yt-dlp`（配合 `ffmpeg` 合并音视频）将单个视频本体、封面与标题下载到本地临时目录；支持通过可选环境变量传入 HTTP 代理与 `cookies.txt` 路径。
- 新增 S3 兼容对象存储接入层（本地开发默认对接 RustFS 私有桶），下载完成后上传视频与封面文件，落库标记 `ready` 并清理本地临时目录；失败时标记 `failed` 并记录截断后的错误信息。
- 新增视频列表查询与详情/播放接口，对 `ready` 状态的视频动态签发短时效 Presigned GET URL，供浏览器通过原生 `<video>` 标签直接播放（封面同样通过 Presigned URL 或受控访问地址展示）。
- 在本地开发环境引入 `docker-compose.yml`（通过 Podman Compose 运行 MySQL 8 与 RustFS）及数据库初始化 SQL 脚本，便于快速启动依赖。

### Non-goals（本期不做）

- 登录鉴权与多用户管理（本期仅限个人在内网/本机访问）。
- 并发 worker 抢占、优雅退出取消子进程、重启后僵尸任务崩溃恢复、任务取消与自动/手动重试。
- SSE 实时下载进度推送（本期前端通过简单轮询刷新状态）。
- 分 P、合集、播放列表导入以及频道/收藏夹自动订阅。
- 基于平台视频 ID 的幂等去重。
- HLS 多码率转码、`mp4` `faststart` 专项调优、清晰度选择、字幕、B 站弹幕与评论区抓取。
- 关键词搜索、标签分类、Web 端 Cookie 管理界面。
- Redis、消息队列等额外中间件。

## Capabilities

### New Capabilities

- `video-archive`: 提交单个外部视频链接创建归档记录，并通过单 worker 异步完成 `yt-dlp` 抓取、S3 兼容对象存储上传、状态流转与本地临时目录清理。
- `video-library`: 提供归档视频列表、单条记录状态查询、私有对象短期预签名访问 URL（视频播放与封面展示）以及内网单页交互界面。

### Modified Capabilities

（无；当前项目尚无已有 spec。）

## Impact

- **代码与目录**：将在当前空仓库中新建 Go 模块（`go.mod`）、服务端入口（`cmd/mirei/`）、分层内部包（`internal/config`、`internal/repo`、`internal/downloader`、`internal/storage`、`internal/worker`、`internal/handler`）、内置静态页面（`web/`）、建表 SQL（`migrations/`）与本地依赖编排文件（`docker-compose.yml`、`.env.example`）。
- **外部 API 与数据契约**：新增面向内网前端的 REST JSON 接口（`POST /api/videos`、`GET /api/videos`、`GET /api/videos/{id}`）及 MySQL 表 `videos`（使用 `utf8mb4` 字符集）。
- **依赖与运行环境**：复用本机已具备的 Go（实测 `go1.27.4`）、`yt-dlp`（实测 `2026.03.17`）、`ffmpeg` 与 Podman（实测 `6.2.0`，配合 `podman compose`）；本地开发终端使用 Windows 下的 **Git Bash**，命令示例统一采用 Bash / POSIX 语法；由于 `mysql` CLI 未在 PATH 中，开发期通过 Podman 容器或 MySQL 驱动/工具初始化数据库。Go 侧将按模块渐进引入 Gin（`github.com/gin-gonic/gin`）、GORM 与 MySQL 驱动（`gorm.io/gorm`、`gorm.io/driver/mysql`）及 S3 兼容客户端 SDK（`github.com/minio/minio-go/v7`）。
- **后续演进衔接**：本期接口边界为后续独立迭代预留位置（如拆分 `jobs` 表与并发抢占、优雅退出与崩溃恢复、SSE 进度推送、去重与指数退避重试）。
