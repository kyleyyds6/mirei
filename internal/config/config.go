package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	MySQLDSN string

	S3Endpoint  string
	S3Bucket    string
	S3AccessKey string
	S3SecretKey string
	S3Region    string
	S3UseSSL    bool

	YTDLPBin         string
	YTDLPProxy       string
	YTDLPCookiesFile string

	TempDir      string
	PollInterval time.Duration

	HTTPAddr   string
	PresignTTL time.Duration

	FFmpegBin  string
	FFprobeBin string

	DashScopeAPIKey      string
	DashScopeWorkspaceID string
}

func Load() (Config, error) {
	var cfg Config
	var err error
	//MySQL
	cfg.MySQLDSN, err = requireEnv("MYSQL_DSN")
	if err != nil {
		return Config{}, err
	}
	//S3
	cfg.S3Endpoint, err = requireEnv("S3_ENDPOINT")
	if err != nil {
		return Config{}, err
	}

	cfg.S3Bucket, err = requireEnv("S3_BUCKET")
	if err != nil {
		return Config{}, err
	}

	cfg.S3AccessKey, err = requireEnv("S3_ACCESS_KEY")
	if err != nil {
		return Config{}, err
	}

	cfg.S3SecretKey, err = requireEnv("S3_SECRET_KEY")
	if err != nil {
		return Config{}, err
	}

	cfg.S3Region = getEnvDefault("S3_REGION", "us-east-1")

	cfg.S3UseSSL, err = strconv.ParseBool(
		getEnvDefault("S3_USE_SSL", "false"),
	)
	if err != nil {
		return Config{}, fmt.Errorf("invalid S3_USE_SSL: %w", err)
	}

	//yt-dlp
	cfg.YTDLPBin = getEnvDefault("YTDLP_BIN", "yt-dlp")
	cfg.YTDLPProxy = getEnv("YTDLP_PROXY")
	cfg.YTDLPCookiesFile = getEnv("YTDLP_COOKIES_FILE")

	// FFmpeg
	cfg.FFmpegBin = getEnvDefault("FFMPEG_BIN", "ffmpeg")
	cfg.FFprobeBin = getEnvDefault("FFPROBE_BIN", "ffprobe")

	// DashScope
	cfg.DashScopeAPIKey = getEnv("DASHSCOPE_API_KEY")
	cfg.DashScopeWorkspaceID = getEnv("DASHSCOPE_WORKSPACE_ID")

	// Worker
	cfg.TempDir = getEnvDefault(
		"TEMP_DIR",
		filepath.Join(os.TempDir(), "mirei"),
	)

	cfg.PollInterval, err = time.ParseDuration(
		getEnvDefault("POLL_INTERVAL", "2s"),
	)
	if err != nil {
		return Config{}, fmt.Errorf("invalid POLL_INTERVAL: %w", err)
	}

	if cfg.PollInterval <= 0 {
		return Config{}, fmt.Errorf("POLL_INTERVAL must be positive")
	}

	// HTTP
	cfg.HTTPAddr = getEnvDefault("HTTP_ADDR", ":8080")

	cfg.PresignTTL, err = time.ParseDuration(
		getEnvDefault("PRESIGN_TTL", "15m"),
	)
	if err != nil {
		return Config{}, fmt.Errorf("invalid PRESIGN_TTL: %w", err)
	}

	if cfg.PresignTTL <= 0 {
		return Config{}, fmt.Errorf("PRESIGN_TTL must be positive")
	}
	return cfg, nil
}

func getEnv(key string) string {
	return strings.TrimSpace(os.Getenv(key))
}

func requireEnv(key string) (string, error) {
	v := getEnv(key)
	if v == "" {
		return "", fmt.Errorf("missing required env %s", key)
	}
	return v, nil
}

func getEnvDefault(key, defaultValue string) string {
	v := getEnv(key)
	if v == "" {
		return defaultValue
	}
	return v
}
