# video-archive Specification

## Purpose

负责接收单个外部视频链接的归档请求，在持久化存储中维护归档任务生命周期状态，并异步完成单个视频、封面与标题的抓取、上传至私有对象存储以及本地暂存目录清理，确保外部视频能够稳定沉淀到个人存储中。

## Requirements

### Requirement: 提交单个视频归档请求
The system SHALL expose `POST /api/videos` accepting a JSON payload with a `url` field to enqueue a single external video for asynchronous archiving. The system MUST validate that `url` is a non-empty `http` or `https` URL containing a valid host, persist valid requests with initial status `queued`, and respond immediately with HTTP `202 Accepted` containing the created record representation without waiting for download completion.

#### Scenario: 成功提交合法视频链接
- **WHEN** 客户端向 `POST /api/videos` 发送 `{"url": "https://example.com/watch?v=123"}`
- **THEN** 系统在持久化存储中创建一条状态为 `queued` 且保存原始 `source_url` 的记录，并返回 HTTP `202 Accepted` 与包含 `id`、`source_url`、`status` 和时间戳的 JSON 响应

#### Scenario: 拒绝空链接或非法协议链接
- **WHEN** 客户端向 `POST /api/videos` 发送空字符串、缺少 host 的 URL、非 `http`/`https` 协议（如 `file://` 或 `javascript:`）或格式非法的 JSON 请求体
- **THEN** 系统返回 HTTP `400 Bad Request` 与说明原因的 JSON 错误响应，且不创建任何归档记录

### Requirement: 串行异步处理待归档记录
The system SHALL process `queued` records asynchronously in FIFO order (ordered by `created_at` ascending, then `id` ascending), processing at most one record at a time. Each processed record MUST follow the lifecycle `queued` -> `downloading` -> `uploading` -> `ready`, or transition from `downloading` or `uploading` to `failed` upon error.

#### Scenario: 按提交顺序串行归档视频
- **WHEN** 存储中连续存在两条状态为 `queued` 的记录 A（先创建）与 B（后创建）
- **THEN** 后台处理流程先将 A 从 `queued` 依次推进至 `downloading`、`uploading` 并进入终态（`ready` 或 `failed`）后，再开始处理 B

#### Scenario: 单视频抓取语义不展开播放列表
- **WHEN** 用户提交的链接同时指向某个视频及其所属播放列表或合集
- **THEN** 系统仅抓取当前链接对应的单个视频作为本条归档记录的产物，不批量展开创建多条归档记录

### Requirement: 抓取视频本体、封面与标题
During the `downloading` state, the system SHALL fetch the single target video file (preferring browser-playable merged audio-video output when the source serves separate streams), extract the video title preserving full UTF-8 characters including emoji, and fetch the source thumbnail image when available. The system MUST support optional runtime configuration for an outbound proxy URL and a cookies file path passed to the video fetcher.

#### Scenario: 成功抓取视频、封面与含 Emoji 的标题
- **WHEN** 后台处理一条可访问的外部单视频链接，且该视频包含封面图片与中英文及 emoji 标题
- **THEN** 系统在本地暂存目录产出合并后的视频文件与封面文件，并完整提取原始标题供后续入库

#### Scenario: 源站未提供封面时仍继续归档
- **WHEN** 后台成功下载目标视频并提取标题，但未能获取到封面图片
- **THEN** 系统不将该记录判定为失败，继续执行视频上传流程并在完成后以空封面引用进入 `ready` 状态

#### Scenario: 未配置可选代理与 Cookie 时正常执行
- **WHEN** 运行环境中未设置可选的代理地址或 Cookie 文件路径
- **THEN** 服务正常启动并直接发起抓取请求，不因缺少这两项可选配置而报错退出

### Requirement: 上传归档产物至私有对象存储
During the `uploading` state, the system SHALL upload the downloaded video file and, if present, the cover image to the configured private S3-compatible object storage bucket using keys scoped to the record `id`. The system MUST complete all required object uploads successfully before updating the record status to `ready` with its `video_key`, optional `cover_key`, and `title`.

#### Scenario: 上传全部成功后标记为就绪
- **WHEN** 视频文件与存在的封面文件均成功上传至对象存储
- **THEN** 系统将记录更新为 `ready` 状态，并持久化对应的 `video_key`、`cover_key`（无封面时为空）与 `title`

#### Scenario: 上传失败时不标记为就绪
- **WHEN** 对象存储不可达或上传过程返回错误
- **THEN** 系统将记录状态更新为 `failed` 并记录错误信息，不得将记录标记为 `ready`

### Requirement: 失败状态与截断错误信息记录
When downloading or uploading fails, the system SHALL transition the record to `failed` and persist a human-readable diagnostic message in `error_message`, truncated to a safe maximum length so persistence never fails due to oversized tool output. A failure on one record MUST NOT terminate background processing of subsequent `queued` records.

#### Scenario: 抓取失败记录错误信息
- **WHEN** 提交的视频链接不存在、受私密权限保护或不受抓取器支持导致下载返回非零退出状态
- **THEN** 系统将该记录更新为 `failed` 状态，并将截取后的可读错误摘要写入 `error_message`

#### Scenario: 单条任务失败后继续处理下一条记录
- **WHEN** 记录 A 在下载或上传阶段失败，且记录 B 处于 `queued` 状态
- **THEN** 记录 A 标记为 `failed` 后，后台 worker 保持运行并继续拉取处理记录 B

### Requirement: 清理本地临时暂存目录
The system SHALL isolate downloaded artifacts for each record inside a dedicated per-record local temporary directory. Upon completion of processing a record, the system MUST remove that temporary directory regardless of whether the outcome is `ready` or `failed`.

#### Scenario: 归档成功后清理临时目录
- **WHEN** 某条记录完成上传并成功更新为 `ready`
- **THEN** 该记录对应的本地临时暂存目录及其内部文件被删除

#### Scenario: 归档失败后清理临时目录
- **WHEN** 某条记录在 `downloading` 或 `uploading` 阶段失败并更新为 `failed`
- **THEN** 该记录对应的本地临时暂存目录及其内部残留文件同样被删除
