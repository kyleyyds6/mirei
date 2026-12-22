CREATE TABLE IF NOT EXISTS videos (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  source_url    VARCHAR(2048)   NOT NULL,
  title         VARCHAR(512)    NOT NULL DEFAULT '',
  status        VARCHAR(32)     NOT NULL DEFAULT 'queued',
  video_key     VARCHAR(512)    NOT NULL DEFAULT '',
  cover_key     VARCHAR(512)    NOT NULL DEFAULT '',
  error_message VARCHAR(2048)   NOT NULL DEFAULT '',
  created_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_videos_status_created (status, created_at, id) -- 供 worker 按最早 queued 顺序轮询
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;