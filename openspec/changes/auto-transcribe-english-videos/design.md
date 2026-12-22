# Design

## Context

动机见 [proposal.md](proposal.md)。[转写规格](specs/video-transcription/spec.md)规定自动处理与计费边界，[视频库增量](specs/video-library/spec.md)规定用户如何读稿和回听。

现有 `internal/worker/worker.go` 按 FIFO 串行处理归档，`processOne` 返回后删除下载目录，任何返回错误都会交给 `markFailed`。`internal/storage/s3.go` 已有上传和预签名能力。`web/app.js` 每 3 秒重建列表，播放器在列表外，仅选中就绪视频时请求详情。转写不应延长上述归档路径或使每次列表刷新携带数小时的词表。

## Goals / Non-Goals

**Goals**

- 用 RabbitMQ 分别分发下载归档和英语转写任务。保留归档 FIFO 和单条执行约束，数据库提交后即使进程退出也能补发消息。
- 使已计费的识别任务可恢复，保留本地时间轴，降低重复提交和原始音视频外传的风险。
- 现有播放接口和归档状态不依赖百炼配置、网络或转写进度。

**Non-Goals**

- 暂限单进程、一个串行归档 worker 和一个串行转写 worker。不引入跨实例锁、平台字幕、人工编辑器或音频切片。
- 不做下载断点续传，不对历史视频补录文案，不承诺对外部计费请求实现严格的恰好一次执行。

## Decisions

### 1. RabbitMQ 分发任务，MySQL 保存状态

#### 两条独立队列

`internal/queue` 封装 AMQP 发布和消费。使用默认交换机，以队列名路由持久消息。每条队列持久化、独立通道、单消费者、手动确认、预取 1。消息只含标识，下载链接、媒体、云端凭证和文案均不进队列。

| 持久队列 | 消息字段 | 领取条件与持久化结果 |
| --- | --- | --- |
| `mirei.archive` | `video_id` | 仅最早的待归档记录可从 `queued` 变为 `downloading` |
| `mirei.transcribe` | `video_id`、`attempt` | 仅已就绪、已请求、当前尝试且处于 `queued` 的任务可变为 `preparing` |

使用两条队列让耗时的音频工作不占用下载消费者。相比两个 worker 定时查库，新增了消息服务和投递恢复逻辑，换来独立的消费、确认与重投机制。MySQL 仍是业务状态的依据。

#### 提交与补发

采用业务表内的事务发件箱。`migrations/003_task_dispatch.sql` 给 `videos` 增加 `archive_dispatched_at`，给 `transcriptions` 增加 `dispatched_at`，均为可空的 UTC `DATETIME(3)`，默认 NULL。为待投递查询建立匹配状态、投递时间和排序字段的索引。每条记录进入 `queued` 时在同一次写入清空投递时间，故升级前排队的视频自动具备投递资格。无需在数据库事务内连接 RabbitMQ。

1. 新建视频和手动重试在 MySQL 提交后即可返回 202。提交成功后通知后台发布器。归档完成先独立提交 `ready`，再通知后台建立转写行。转写建行或通知失败不走归档的 `markFailed`。
2. 两条发布路径独立运行。启动、重连和低频对账时补建缺失的转写行、补发仍为 `queued` 且投递时间为空的任务。正常执行由消费消息触发，补偿查询不得直接启动下载或转写。归档按 `created_at, id` 升序发布，前一条确认失败时暂停该路后续发布。旧 `POLL_INTERVAL` 不再控制归档领取，补偿检查与百炼查询独立计时。
3. 发布设置 `mandatory` 并等待 publisher confirm。收到确认且没有路由退回后，按 ID、原状态及转写尝试序号条件写入投递时间。退回、否认、超时或断线均保留待发状态，退避后重试。确认后写库前崩溃可能重复投递，由领取条件去重。[RabbitMQ 发布确认](https://www.rabbitmq.com/docs/confirms)

#### 领取与确认

- 归档消费者在事务中按 `created_at, id` 核对队首，条件更新后才能下载。若消息乱序，由同一个串行归档发布器在处理完在途确认后，将仍在排队的该项恢复为待投递，消费者再 ACK。等队首被领取后按序补发，避免迟到的发布确认覆盖补发标记。消费者串行执行到终态才领取下一条，取消原 `Run` 定时领取循环。
- 两路消费者仅在空闲时领取。事务提交领取状态后手动 ACK，耗时处理由当前 worker 继续。重连不能另起并行执行。重复、过期或已终结的消息确认后忽略，非法消息拒绝且不重新入队。数据库暂时不可用时暂停消费并关闭通道，退避重连，让未确认消息重投。ACK 失败不能撤销已提交的领取或再次执行同一工作。
- ACK 后进程退出由 MySQL 状态恢复。单进程启动时先将上次遗留的 `downloading/uploading` 标为中断失败并清理对应临时目录，避免重复下载和永久卡住。已领取的转写按第 5 节恢复。已领取任务不依赖 RabbitMQ 持续在线。

#### 用新提交标记隔离历史视频

在 `migrations/002_video_transcriptions.sql` 中给 `videos` 新增布尔列 `transcription_requested`，默认 0。新版 `internal/repo/mysql_video.go` 的 Create 在创建视频时显式写 1，不接受前端覆盖。旧行和旧版应用创建的行保持 0。组合索引按标记、归档状态和视频 ID 支持补建遗漏转写任务。

后台发布器通过 `internal/repo` 仅为标记为 1、归档为 `ready`、还没有任务的记录建立 `queued` 行。以 `video_id` 唯一约束防止重复。满足条件但尚未建行时查询接口直接显示 `queued`，查询本身无副作用。尚未归档成功及历史视频显示 `none`。

```text
video.ready + requested --> queued --> preparing --> submitting --> polling
                                         |                            |
                                         v                            v
                                      skipped                     saving --> ready
```

任一执行阶段均可进入 `failed`。对外将 preparing、submitting、polling、saving 统一映射为 `processing`。同一尝试只领取一次，后续由转写 worker 按 `next_poll_at` 查询百炼。优先恢复已领取任务，完成前不领取下一条转写，归档消费者独立运行。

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

- 通过视频 ID、尝试序号、旧阶段约束每次更新，受影响行数为零时放弃过期写入。重启后 `queued` 等待队列投递，已领取的 `preparing` 可重新准备，`polling` 或 `saving` 优先读取本次已保存 JSON，否则按原任务 ID 查询。临时输入过期不影响已提交任务的恢复。
- 若停在 `submitting` 且无可查 ID，或提交超时后无法确认是否被接受，置 `failed` 并提示可能已经计费。已拿到 ID 但写库暂时失败时仅重试本地写入。避免全自动重发 POST 带来的重复账单。
- 用户确认重试后，原子地将所见的失败尝试转为下一次 `queued`，清空投递时间、当前错误和旧任务引用，保留原视频。新消息使用递增后的 `attempt`。手动重试可能产生一次新计费。已经成功、已跳过或正在处理的记录不接受重试。

### 6. 独立文案接口与播放器面板

| 接口 | 契约 |
| --- | --- |
| `GET /api/videos/{id}/transcript` | 200 返回 `video_id`、`status`、有任务时的 `attempt`。失败或跳过附 `message`。就绪附 `text`、`sentences[]`，每句含 `text/start_ms/end_ms/speaker_id/words`。未编号用 null，空结果返回空串和空数组 |
| `POST /api/videos/{id}/transcript/retry` | JSON 请求携带所见 `attempt`，成功返回 202 和新序号及 `queued`。旧序号或非失败状态返回 409。无效请求体返回 400 |
| 通用错误 | 非正整数 ID 返回 400，视频不存在返回 404，依赖错误返回 500。沿用 JSON 的 `error` 字段 |

`internal/handler` 注册子路径，复用原视频 ID 语义。文案独立查询使转写库异常不会影响列表或重新签发视频链接。浏览器仅在选中就绪视频后请求文案，仅在 `queued/processing` 时每 3 秒查询当前 ID，前次未完成不重入。收到终态或关闭、切换播放器时停止轮询，通过请求版本丢弃迟到响应。网络失败单独提供重新读取。

在 `web/index.html` 的播放器区放置可滚动文案面板。桌面并排，小屏上下排列。按句渲染文本按钮，时间转为秒赋给 `currentTime`，不强制播放。隐藏单一说话人标签，复制只用全文。复制权限不足时保留可选文本。先只展示句子，避免为数小时的每个单词创建节点。

## Risks / Trade-offs

- [消息服务不可用] → `RABBITMQ_URL` 缺失或无效时给出脱敏配置提示，暂停分发。临时断线时后台退避重连并恢复队列与消费者。保留 HTTP 提交、查询与播放。若消息卷丢失或被清空，需停发并核实队列后仅重置仍为 `queued` 的投递时间，再启动补发。

- [临时存储时效及上传限制] → 实际采用上传上限 1 GB 和[模型时长上限 12 小时](https://help.aliyun.com/zh/model-studio/non-realtime-speech-recognition-user-guide)。正式部署前另评估 OSS。云端结果链接过期且无本地副本时明确提示失败。
- [本地临时磁盘占用] → 串行准备，使用受限目录和流式读写。磁盘不足只影响相应转写。
- [英语识别可能遗漏口语或错分角色] → 不二次润色，保留原始识别字段和原视频供回听。用真实的访谈、新闻或电影片段检查对齐情况。
- [自动上传涉及隐私和费用] → 仅在个人可信网络使用。服务端限制输入来源和领取条件，重试前提示计费。默认测试隔离付费服务和真实视频。

## Migration Plan

1. 在隔离库验证新增迁移。Compose 挂载整个 migrations 目录，新库按顺序初始化。模拟升级时验证旧行默认标记为 0，未新增任何历史转写任务。
2. 停止旧 worker，依次应用 002 和 003，配置 Compose 的 RabbitMQ 持久卷、健康检查、服务账号及应用的 `RABBITMQ_URL`。验证旧的排队视频按序接续且不触发转写，禁止新旧 worker 并行领取。
3. 在开发环境配置工具和百炼凭据，先以模拟服务验证，再使用经授权的短音频核验真实请求、时间戳与 Token 用量。
4. 回退时先停止新版发布和消费，等待在途归档结束，再切回旧版。保留队列、表、标记及结果对象。旧版新增视频默认不参与转写。恢复新版时按数据库状态过滤陈旧消息并恢复未终结任务，避免重新提交已计费任务。
