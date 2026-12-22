# video-library Specification

## Purpose

负责向内网个人用户提供归档视频列表查询、单条记录状态检查、基于私有对象存储的短期预签名访问链接签发（用于视频直接播放与封面展示），以及无需登录的极简单页浏览器界面以完成链接提交、状态轮询刷新与页内播放。

## Requirements

### Requirement: 查询归档视频列表
The system SHALL expose `GET /api/videos` returning HTTP `200 OK` with a JSON array of all video archive records ordered newest first (`created_at` descending, then `id` descending). Each entry MUST include `id`, `source_url`, `title`, `status`, `cover_url`, `error_message`, `created_at`, and `updated_at`. When `status` is `ready` and a cover object exists, `cover_url` SHALL contain a short-lived Presigned GET URL; otherwise `cover_url` SHALL be `null`.

#### Scenario: 空库查询返回空数组
- **WHEN** 持久化存储中尚无任何归档记录且客户端请求 `GET /api/videos`
- **THEN** 系统返回 HTTP `200 OK` 且响应体为空 JSON 数组 `[]`

#### Scenario: 按最新优先返回各状态记录
- **WHEN** 存储中存在不同创建时间且处于 `queued`、`downloading`、`uploading`、`ready` 与 `failed` 状态的记录
- **THEN** 系统按创建时间倒序返回全部记录；其中带封面的 `ready` 记录包含有效的短期预签名 `cover_url`，`failed` 记录包含 `error_message`，未就绪记录不包含可播放的视频链接

### Requirement: 查询单条归档详情与预签名播放链接
The system SHALL expose `GET /api/videos/{id}` returning HTTP `200 OK` with the JSON detail representation of the matching record, including `video_url` in addition to list fields. When `status` is `ready`, `video_url` MUST be a freshly generated, short-lived Presigned GET URL pointing to the private object storage bucket so the browser can stream video directly with HTTP `Range` support without making the bucket public. When `status` is not `ready`, `video_url` MUST be `null`.

#### Scenario: 查询已就绪视频获取播放链接
- **WHEN** 客户端请求状态为 `ready` 的记录 `GET /api/videos/{id}`
- **THEN** 系统返回 HTTP `200 OK`，`video_url` 为带过期时间的私有对象预签名 GET URL，且浏览器可通过该地址直接读取视频流（支持 `Range` 拖动播放）

#### Scenario: 查询未就绪视频不暴露播放链接
- **WHEN** 客户端请求状态为 `queued`、`downloading`、`uploading` 或 `failed` 的记录 `GET /api/videos/{id}`
- **THEN** 系统返回 HTTP `200 OK` 与记录当前元信息，且 `video_url` 为 `null`

#### Scenario: 非法或不存在的记录 ID 返回错误
- **WHEN** 客户端向 `GET /api/videos/{id}` 传入非合法整型 ID，或传入格式合法但不存在的 ID
- **THEN** 格式非法时系统返回 HTTP `400 Bad Request`，记录不存在时系统返回 HTTP `404 Not Found`，响应体均包含 JSON 错误说明

### Requirement: 详情播放链接签发失败处理
When generating a Presigned GET URL for a `ready` record's `video_url` fails during `GET /api/videos/{id}`, the system SHALL respond with HTTP `500 Internal Server Error` and a JSON error payload instead of returning an empty or invalid playback URL.

#### Scenario: 预签名生成失败返回服务端错误
- **WHEN** 对象存储签名逻辑在响应 `GET /api/videos/{id}` 时返回错误
- **THEN** 系统返回 HTTP `500 Internal Server Error` 与说明错误原因的 JSON 响应

### Requirement: 内网单页提交、轮询与播放界面
The system SHALL serve an embedded single-page web UI at `GET /` accessible directly in an intranet/local browser without authentication. The UI MUST provide URL submission via `POST /api/videos`, display all archived records with their current status and error message (when `failed`), periodically poll `GET /api/videos` alongside a manual refresh action to reflect asynchronous state updates, and open an inline HTML5 `<video controls>` player using a fresh `video_url` retrieved from `GET /api/videos/{id}` when a `ready` record is selected.

#### Scenario: 提交链接后在页面反馈并刷新列表
- **WHEN** 用户在页面输入框粘贴合法视频链接并点击提交按钮
- **THEN** 页面调用 `POST /api/videos`，成功后清空输入框并立即重新拉取列表展示该条 `queued` 记录；若接口返回错误，页面在界面内展示可读错误提示

#### Scenario: 定时轮询自动更新记录状态
- **WHEN** 页面处于打开状态且后台将某条记录从 `queued` 推进至 `downloading`、`uploading`、`ready` 或 `failed`
- **THEN** 页面无需手动刷新整个浏览器即可在轮询周期内更新对应卡片的标题（未提取前以 `source_url` 占位）、封面、状态标签及失败原因

#### Scenario: 点击已就绪视频在页内播放
- **WHEN** 用户点击状态为 `ready` 的视频卡片
- **THEN** 页面请求 `GET /api/videos/{id}` 获取新的 `video_url` 并在页内 `<video controls>` 播放器中加载播放

#### Scenario: 非就绪记录不可触发播放
- **WHEN** 某条记录处于 `queued`、`downloading`、`uploading` 或 `failed` 状态
- **THEN** 页面不为其触发播放链接请求或打开视频播放器
