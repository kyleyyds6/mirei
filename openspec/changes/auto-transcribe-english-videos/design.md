# Design

## Context

动机见 [proposal.md](proposal.md)。[转写规格](specs/video-transcription/spec.md)规定自动处理与计费边界，[视频库增量](specs/video-library/spec.md)规定用户如何读稿和回听。

现有 `internal/worker/worker.go` 按 FIFO 串行处理归档，`processOne` 返回后删除下载目录，任何返回错误都会交给 `markFailed`。`internal/storage/s3.go` 已有上传和预签名能力。`web/app.js` 每 3 秒重建列表，播放器在列表外，仅选中就绪视频时请求详情。转写不应延长上述归档路径或使每次列表刷新携带数小时的词表。

## Goals / Non-Goals

**Goals**

- 从持久化的就绪记录发现新任务。即便视频刚就绪进程便退出，重启也可以发现尚未转写的新视频。
- 使已计费的识别任务可恢复，保留本地时间轴，降低重复提交和原始音视频外传的风险。
- 现有播放接口和归档状态不依赖百炼配置、网络或转写进度。

**Non-Goals**

- 暂限单进程、一个串行归档 worker 和一个串行转写 worker。不引入消息队列、跨实例锁、平台字幕、人工编辑器或音频切片。
- 不修复现有归档中断恢复问题，不对历史视频扫描补录，不承诺对外部计费请求实现严格的恰好一次执行。

## Decisions

### 1. 用新提交标记隔离历史视频

在 `migrations/002_video_transcriptions.sql` 中给 `videos` 新增布尔列 `transcription_requested`，默认 0。新版 `internal/repo/mysql_video.go` 的 Create 在创建视频时显式写 1，不接受前端覆盖。旧行和旧版应用创建的行保持 0。组合索引按标记、归档状态和视频 ID 支持领取查询。

转写 worker 通过 `internal/repo` 查找标记为 1、归档为 `ready`、还没有任务的记录，按视频 ID 顺序补建 `queued` 行。以 `video_id` 唯一约束防止重复。满足条件但尚未建行时查询接口直接显示 `queued`，查询本身无副作用。尚未归档成功及历史视频显示 `none`。与在 `MarkReady` 后追加一次写入相比，这样进程退出不会丢失任务，转写表异常也不会把已归档视频误标为失败。代价是每次空闲扫描需要一次带索引的关联查询。

```text
video.ready + requested --> queued --> preparing --> submitting --> polling
                                         |                            |
                                         v                            v
                                      skipped                     saving --> ready
```

任一执行阶段均可进入 `failed`。对外将 preparing、submitting、polling、saving 统一映射为 `processing`。每次领取只推进一个可执行阶段，等待百炼时按 `next_poll_at` 让出执行机会。优先恢复已有云端任务，并让待提交项在一个云端任务执行期间排队，以限制费用和磁盘占用。

### 2. 保存每次处理所需的最小状态

| 位置 | 职责 |
| --- | --- |
| `transcriptions` | 以 `video_id` 为主键和外键。保存阶段、尝试序号 `attempt`（从 1 开始）、模型、时长、分离开关、可空的云端任务 ID、下次查询与截止时间、错误阶段和脱敏信息、输入输出 Token 数、全文、结果对象键和 UTC 时间 |
| `transcript_sentences` | 主键为视频 ID 和句序，句子含 `start_ms`、`end_ms`、文本、可空 `speaker_id` 和按时间排列的 `words` JSON。单词存文本、标点及毫秒区间 |
| RustFS 私有桶 | `videos/<id>/transcripts/<attempt>.json` 保留模型结果内容，去除输入 URL、签名地址及凭证。已有视频与封面键不变 |

用单行记录当前尝试，暂不提供完整任务历史。长文本用 `LONGTEXT`，区间用非负整数毫秒。按句保留词数组，避免为长访谈逐词写行。单独保存全文以忠实复制模型标点和空格。仅在文案详情查询中读取句子。

### 3. 在独立工作目录探测时长并准备音频

`internal/transcription` 负责调度，依赖任务仓储、归档读取、音频工具、百炼客户端和结果存储接口。`cmd/mirei/main.go` 将第二个 worker 纳入现有取消和等待流程。由 `internal/storage` 通过私有 S3 客户端将 `video_key` 流式下载到 `<TEMP_DIR>/transcription/<id>/<attempt>/`，不依赖原链接或归档暂存目录。一次多读一遍本地存储，换取独立恢复和避免长任务使用即将失效的播放链接。每次只清理本任务拥有的目录，重启重新准备前处理同一尝试的残留。

`internal/media` 通过带取消与超时的子进程执行 ffprobe 和 FFmpeg。先读取容器的完整时长，按精确十进制换算比较，避免浮点取整跨界。正时长且不超限时检查音轨，优先默认英语音轨，其次其他英语音轨，再选默认或首个音轨。缺少语言标签不拒绝视频。保留音轨相对视频起点的偏移，映射文案时间时补回，避免片头静音导致定位提前。

| 归档视频时长 | 结果 |
| --- | --- |
| 缺失、不可解析、非正数 | `failed`，不外传 |
| 0 < t ≤ 7,200 秒 | `diarization_enabled=true`，由模型判断人数 |
| 7,200 < t ≤ 43,200 秒 | `diarization_enabled=false`，仍保存词与句子的时间 |
| t > 43,200 秒 | `skipped`，探测后结束，不做提取与上传 |

默认导出 16 kHz 单声道、目标码率 64 kbps 的 AAC 音频，用 M4A 封装记录播放时长。保留静音，去掉视频、字幕、封面及元数据。12 小时约 346 MB。检查实际输出非空且不超过 1,000,000,000 字节。以源视频时长判定分离和跳过策略，核对输出的有效播放时长，不能因编码填充把恰好 12 小时的片源误判为超长，也不得静默截断。任务结束、出错或取消时关闭文件并清理，清理失败记录脱敏日志。

### 4. 使用百炼 HTTP 异步接口

第一版按北京地域规划。`.env.example` 只放占位符。`internal/config` 加载 `DASHSCOPE_API_KEY`、`DASHSCOPE_WORKSPACE_ID`、`FFMPEG_BIN` 与 `FFPROBE_BIN`（工具默认按 PATH 查找）。凭证缺失时保留归档和读取能力，新转写单独报配置错误。密钥和临时地址只在服务端使用。首次启用应说明自动外传音频和按量计费。

1. `internal/dashscope` 按[临时上传协议](https://help.aliyun.com/zh/model-studio/get-temporary-file-url)获取凭证，使用同一主账号、地域和模型上传音频，立即使用返回的临时 `oss://` 引用。48 小时后输入自动清理，避免提前上传排队中的音频。临时空间仅用于开发验证。
2. 按[长录音 HTTP 契约](https://help.aliyun.com/zh/model-studio/qwen-audio-asr-filetrans-http-api)向工作空间的 `POST /api/v1/services/audio/asr/transcription` 发送 `X-DashScope-Async: enable` 与 `X-DashScope-OssResourceResolve: enable`。模型为 `qwen-audio-3.1-asr-flash-filetrans`，`input.file_urls` 仅含本次音频，`parameters.language_hints` 为 `["en"]`，按时长写入 `diarization_enabled`。不启用翻译和额外文本改写。
3. 先持久化 `submitting`，然后仅发一次识别 POST。收到 `output.task_id` 后连同 `polling` 一起保存。轮询 `GET /api/v1/tasks/{task_id}`。排队或运行中按 5～60 秒退避，默认最多等待 24 小时。短暂网络错误、429、5xx 只重试查询或下载，每轮连续失败最多 5 次。云端失败、未知或超过等待期限则保留原因及已知任务 ID。
4. 任务与对应文件的 `subtask_status` 均成功才立刻下载有效期 24 小时的结果，读取 `usage`（如有）。只向百炼 API 发送 Bearer 密钥，不向上传、结果下载地址或跨域重定向转发它。错误文本只记录阶段、必要的请求标识和可读摘要，避免原样记录第三方响应或带签名的网络错误。
5. 检查 `transcripts` 中目标音轨及 `sentences[].words` 的文本和时间结构，保持原文和句序，校验区间非负且结束不早于开始。说话人编号 0 有效。有效空语音与缺失响应结构分别处理。先存脱敏 JSON，再以事务分批写入句子、更新全文和 `ready`。提交失败回滚，读取端始终只展示已发布结果。

### 5. 恢复与人工重试

- 通过视频 ID、尝试序号、旧阶段约束每次更新，受影响行数为零时放弃过期写入。重启后 `queued` 和 `preparing` 可重新准备，`polling` 或 `saving` 优先读取本次已保存 JSON，否则按原任务 ID 查询。临时输入过期不影响已提交任务的恢复。
- 若停在 `submitting` 且无可查 ID，或提交超时后无法确认是否被接受，置 `failed` 并提示可能已经计费。已拿到 ID 但写库暂时失败时仅重试本地写入。避免全自动重发 POST 带来的重复账单。
- 用户确认重试后，原子地将所见的失败尝试转为下一次 `queued`，清空当前错误和旧任务引用，保留原视频。手动重试可能产生一次新计费。已经成功、已跳过或正在处理的记录不接受重试。

### 6. 独立文案接口与播放器面板

| 接口 | 契约 |
| --- | --- |
| `GET /api/videos/{id}/transcript` | 200 返回 `video_id`、`status`、有任务时的 `attempt`。失败或跳过附 `message`。就绪附 `text`、`sentences[]`，每句含 `text/start_ms/end_ms/speaker_id/words`。未编号用 null，空结果返回空串和空数组 |
| `POST /api/videos/{id}/transcript/retry` | JSON 请求携带所见 `attempt`，成功返回 202 和新序号及 `queued`。旧序号或非失败状态返回 409。无效请求体返回 400 |
| 通用错误 | 非正整数 ID 返回 400，视频不存在返回 404，依赖错误返回 500。沿用 JSON 的 `error` 字段 |

`internal/handler` 注册子路径，复用原视频 ID 语义。文案独立查询使转写库异常不会影响列表或重新签发视频链接。浏览器仅在选中就绪视频后请求文案，仅在 `queued/processing` 时每 3 秒查询当前 ID，前次未完成不重入。收到终态或关闭、切换播放器时停止轮询，通过请求版本丢弃迟到响应。网络失败单独提供重新读取。

在 `web/index.html` 的播放器区放置可滚动文案面板。桌面并排，小屏上下排列。按句渲染文本按钮，时间转为秒赋给 `currentTime`，不强制播放。隐藏单一说话人标签，复制只用全文。复制权限不足时保留可选文本。先只展示句子，避免为数小时的每个单词创建节点。

## Risks / Trade-offs

- [临时存储时效及上传限制] → 实际采用上传上限 1 GB 和[模型时长上限 12 小时](https://help.aliyun.com/zh/model-studio/non-realtime-speech-recognition-user-guide)。正式部署前另评估 OSS。云端结果链接过期且无本地副本时明确提示失败。
- [本地临时磁盘占用] → 串行准备，使用受限目录和流式读写。磁盘不足只影响相应转写。
- [英语识别可能遗漏口语或错分角色] → 不二次润色，保留原始识别字段和原视频供回听。用真实的访谈、新闻或电影片段检查对齐情况。
- [自动上传涉及隐私和费用] → 仅在个人可信网络使用。服务端限制输入来源和领取条件，重试前提示计费。默认测试隔离付费服务和真实视频。

## Migration Plan

1. 在隔离库验证新增迁移。Compose 挂载整个 migrations 目录，新库按顺序初始化。已有库需先执行新增 SQL，验证旧行默认标记为 0，未新增任何历史任务。
2. 在开发环境配置工具和百炼凭据，先以模拟服务验证，再使用经授权的短音频核验真实请求、时间戳与 Token 用量。
3. 回退时停止新版进程并切回旧版，保留新增表、标记及结果对象。旧版新增视频按默认值不参与转写。恢复新版时检查未终结任务与结果链接时效，避免重新提交已计费任务。
