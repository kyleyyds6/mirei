ALTER TABLE videos
  ADD COLUMN transcription_requested BOOLEAN NOT NULL DEFAULT FALSE,
  ADD INDEX idx_videos_transcription_requested_status_id
    (transcription_requested, status, id);
    
CREATE TABLE transcriptions (
  video_id   BIGINT UNSIGNED NOT NULL,
  phase      VARCHAR(32)     NOT NULL DEFAULT 'queued',
  attempt    INT UNSIGNED    NOT NULL DEFAULT 1,
  created_at DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3)
                             ON UPDATE CURRENT_TIMESTAMP(3),

  PRIMARY KEY (video_id),
  CONSTRAINT fk_transcriptions_video
    FOREIGN KEY (video_id) REFERENCES videos(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;