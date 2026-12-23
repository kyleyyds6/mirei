package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testDSN = "mirei:mireipassword@tcp(127.0.0.1:3306)/mirei?charset=utf8mb4&parseTime=true&loc=UTC"

func setValidEnv(t *testing.T) {
	t.Helper()
	t.Setenv("MYSQL_DSN", "  "+testDSN+"  ")
	t.Setenv("S3_ENDPOINT", "  127.0.0.1:9000  ")
	t.Setenv("S3_BUCKET", "  test-videos  ")
	t.Setenv("S3_ACCESS_KEY", "  test-access  ")
	t.Setenv("S3_SECRET_KEY", "  test-secret  ")
	t.Setenv("S3_REGION", "")
	t.Setenv("S3_USE_SSL", "")
	t.Setenv("YTDLP_BIN", "")
	t.Setenv("YTDLP_PROXY", "")
	t.Setenv("YTDLP_COOKIES_FILE", "")
	t.Setenv("FFMPEG_BIN", "")
	t.Setenv("FFPROBE_BIN", "")
	t.Setenv("DASHSCOPE_API_KEY", "")
	t.Setenv("DASHSCOPE_WORKSPACE_ID", "")
	t.Setenv("TEMP_DIR", "")
	t.Setenv("POLL_INTERVAL", "")
	t.Setenv("HTTP_ADDR", "")
	t.Setenv("PRESIGN_TTL", "")
}

func TestLoadSuccess(t *testing.T) {
	setValidEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.MySQLDSN != testDSN {
		t.Fatalf("MySQLDSN = %q, want %q", cfg.MySQLDSN, testDSN)
	}
	if cfg.S3Endpoint != "127.0.0.1:9000" || cfg.S3Bucket != "test-videos" {
		t.Errorf("unexpected endpoint %q or bucket %q", cfg.S3Endpoint, cfg.S3Bucket)
	}
	if cfg.S3AccessKey != "test-access" || cfg.S3SecretKey != "test-secret" {
		t.Error("Load() did not return the expected trimmed S3 credentials")
	}
}

func TestLoadS3Options(t *testing.T) {
	setValidEnv(t)
	for _, tc := range []struct {
		name, region, ssl string
		wantRegion        string
		wantSSL           bool
	}{
		{"defaults", "", "", "us-east-1", false},
		{"whitespace", "  ", "\t", "us-east-1", false},
		{"custom region", "  eu-west-1  ", "false", "eu-west-1", false},
		{"enable TLS", "", " true ", "us-east-1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("S3_REGION", tc.region)
			t.Setenv("S3_USE_SSL", tc.ssl)
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() unexpected error: %v", err)
			}
			if cfg.S3Region != tc.wantRegion || cfg.S3UseSSL != tc.wantSSL {
				t.Errorf("S3Region, S3UseSSL = %q, %t, want %q, %t",
					cfg.S3Region, cfg.S3UseSSL, tc.wantRegion, tc.wantSSL)
			}
		})
	}
}

func TestLoadYTDLPOptions(t *testing.T) {
	setValidEnv(t)
	const (
		bin     = "C:/Program Files/yt-dlp/yt-dlp.exe"
		proxy   = "http://127.0.0.1:7890"
		cookies = "D:/测试目录/browser cookies.txt"
	)
	for _, tc := range []struct {
		name, bin, proxy, cookies       string
		wantBin, wantProxy, wantCookies string
	}{
		{"defaults", "", "", "", "yt-dlp", "", ""},
		{"whitespace", "  ", "\t", "  ", "yt-dlp", "", ""},
		{"proxy only", "", proxy, "", "yt-dlp", proxy, ""},
		{"cookies only", "", "", cookies, "yt-dlp", "", cookies},
		{"custom", " " + bin + " ", " " + proxy + " ", " " + cookies + " ", bin, proxy, cookies},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("YTDLP_BIN", tc.bin)
			t.Setenv("YTDLP_PROXY", tc.proxy)
			t.Setenv("YTDLP_COOKIES_FILE", tc.cookies)
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.YTDLPBin != tc.wantBin || cfg.YTDLPProxy != tc.wantProxy || cfg.YTDLPCookiesFile != tc.wantCookies {
				t.Errorf("got bin=%q proxy=%q cookies=%q, want %q %q %q",
					cfg.YTDLPBin, cfg.YTDLPProxy, cfg.YTDLPCookiesFile, tc.wantBin, tc.wantProxy, tc.wantCookies)
			}
		})
	}
}

func TestLoadMediaTools(t *testing.T) {
	setValidEnv(t)
	const (
		ffmpeg  = "C:/Program Files/FFmpeg/bin/ffmpeg.exe"
		ffprobe = "D:/媒体工具/ffprobe.exe"
	)
	for _, tc := range []struct {
		name, encoder, probe, wantEncoder, wantProbe string
	}{
		{"defaults", "", "", "ffmpeg", "ffprobe"},
		{"whitespace", "  ", "\t", "ffmpeg", "ffprobe"},
		{"ffmpeg only", ffmpeg, "", ffmpeg, "ffprobe"},
		{"ffprobe only", "", ffprobe, "ffmpeg", ffprobe},
		{"both", " " + ffmpeg + " ", "\t" + ffprobe + " ", ffmpeg, ffprobe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("FFMPEG_BIN", tc.encoder)
			t.Setenv("FFPROBE_BIN", tc.probe)
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.FFmpegBin != tc.wantEncoder || cfg.FFprobeBin != tc.wantProbe {
				t.Errorf("FFmpegBin, FFprobeBin = %q, %q, want %q, %q",
					cfg.FFmpegBin, cfg.FFprobeBin, tc.wantEncoder, tc.wantProbe)
			}
		})
	}
}

func TestLoadDashScopeCredentials(t *testing.T) {
	setValidEnv(t)
	for _, tc := range []struct{ name, key, workspace string }{
		{"neither", "", ""},
		{"key only", "test-key", ""},
		{"workspace only", "", "test-workspace"},
		{"whitespace", "  ", "\t"},
		{"both", "  test-key  ", "\ttest-workspace "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DASHSCOPE_API_KEY", tc.key)
			t.Setenv("DASHSCOPE_WORKSPACE_ID", tc.workspace)
			cfg, err := Load()
			if err != nil {
				t.Fatal("optional transcription credentials blocked configuration loading")
			}
			if cfg.DashScopeAPIKey != strings.TrimSpace(tc.key) || cfg.DashScopeWorkspaceID != strings.TrimSpace(tc.workspace) {
				t.Error("unexpected DashScope credentials after trimming")
			}
		})
	}
}

func TestLoadErrorOmitsDashScopeKey(t *testing.T) {
	setValidEnv(t)
	const key = "test-only-dashscope-secret"
	t.Setenv("DASHSCOPE_API_KEY", key)
	t.Setenv("DASHSCOPE_WORKSPACE_ID", "test-workspace")
	t.Setenv("POLL_INTERVAL", "invalid")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "POLL_INTERVAL") {
		t.Fatal("expected an error identifying POLL_INTERVAL")
	} else if strings.Contains(err.Error(), key) {
		t.Fatal("configuration error disclosed the DashScope API key")
	}
}

func TestLoadWorkerOptions(t *testing.T) {
	setValidEnv(t)
	defaultDir := filepath.Join(os.TempDir(), "mirei")
	customDir := filepath.Join(t.TempDir(), "视频 归档")
	for _, tc := range []struct {
		name, dir, interval, wantDir string
		wantInterval                 time.Duration
	}{
		{"defaults", "", "", defaultDir, 2 * time.Second},
		{"whitespace", "  ", "\t", defaultDir, 2 * time.Second},
		{"custom directory", " " + customDir + " ", "", customDir, 2 * time.Second},
		{"milliseconds", "", " 500ms ", defaultDir, 500 * time.Millisecond},
		{"compound duration", customDir, "1m30s", customDir, 90 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TEMP_DIR", tc.dir)
			t.Setenv("POLL_INTERVAL", tc.interval)
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.TempDir != tc.wantDir || cfg.PollInterval != tc.wantInterval {
				t.Errorf("TempDir, PollInterval = %q, %v, want %q, %v",
					cfg.TempDir, cfg.PollInterval, tc.wantDir, tc.wantInterval)
			}
		})
	}
}

func TestLoadInvalidPollInterval(t *testing.T) {
	setValidEnv(t)
	for _, value := range []string{"0s", "-1s", "2", "abc"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("POLL_INTERVAL", value)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), "POLL_INTERVAL") {
				t.Fatalf("Load() error = %v, want error mentioning POLL_INTERVAL", err)
			}
		})
	}
}

func TestLoadHTTPOptions(t *testing.T) {
	setValidEnv(t)
	for _, tc := range []struct {
		name, addr, ttl, wantAddr string
		wantTTL                   time.Duration
	}{
		{"defaults", "", "", ":8080", 15 * time.Minute},
		{"whitespace", "  ", "\t", ":8080", 15 * time.Minute},
		{"custom address", " 127.0.0.1:9090 ", "", "127.0.0.1:9090", 15 * time.Minute},
		{"custom TTL", "", " 1m30s ", ":8080", 90 * time.Second},
		{"both custom", ":3000", "1h", ":3000", time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HTTP_ADDR", tc.addr)
			t.Setenv("PRESIGN_TTL", tc.ttl)
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.HTTPAddr != tc.wantAddr || cfg.PresignTTL != tc.wantTTL {
				t.Errorf("HTTPAddr, PresignTTL = %q, %v, want %q, %v",
					cfg.HTTPAddr, cfg.PresignTTL, tc.wantAddr, tc.wantTTL)
			}
		})
	}
}

func TestLoadInvalidPresignTTL(t *testing.T) {
	setValidEnv(t)
	for _, value := range []string{"0s", "-1m", "15", "abc"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("PRESIGN_TTL", value)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), "PRESIGN_TTL") {
				t.Fatalf("Load() error = %v, want error mentioning PRESIGN_TTL", err)
			}
		})
	}
}

func TestLoadInvalidS3UseSSL(t *testing.T) {
	setValidEnv(t)
	t.Setenv("S3_USE_SSL", "abc")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "S3_USE_SSL") {
		t.Fatalf("Load() error = %v, want error mentioning S3_USE_SSL", err)
	}
}

func TestLoadMissingRequiredEnv(t *testing.T) {
	setValidEnv(t)
	for _, key := range []string{"MYSQL_DSN", "S3_ENDPOINT", "S3_BUCKET", "S3_ACCESS_KEY", "S3_SECRET_KEY"} {
		for _, tc := range []struct{ name, val string }{
			{"empty", ""},
			{"whitespace", "   "},
		} {
			t.Run(key+"/"+tc.name, func(t *testing.T) {
				t.Setenv(key, tc.val)

				_, err := Load()
				if err == nil {
					t.Fatalf("Load() expected error for %s %s, got nil", tc.name, key)
				}
				if !strings.Contains(err.Error(), key) {
					t.Fatalf("error = %q, want mention of %s", err.Error(), key)
				}
			})
		}
	}
}
