package downloader

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirei/internal/config"
)

const testSourceURL = "https://example.invalid/watch?v=12&list=abc"

// 让测试二进制充当 yt-dlp 子进程，直接接收 buildArgs 生成的参数。
func TestMain(m *testing.M) {
	mode := os.Getenv("MIREI_TEST_YTDLP")
	if mode == "" || len(os.Args) < 2 || os.Args[1] != "--no-playlist" {
		os.Exit(m.Run())
	}
	if os.Args[len(os.Args)-1] != testSourceURL {
		os.Exit(2)
	}
	switch mode {
	case "with-cover", "without-cover", "bad-json", "no-video":
		if err := writeDownloadFixture(mode, os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		os.Exit(0)
	case "success":
		fmt.Fprintln(os.Stderr, "warning")
		os.Exit(0)
	case "failure":
		fmt.Fprintln(os.Stdout, "download started")
		fmt.Fprintln(os.Stderr, "ERROR: 下载失败")
	case "long":
		fmt.Fprint(os.Stderr, "discard-me", strings.Repeat("中🎬", 1100), "尾部\n")
	case "wait":
		if err := os.WriteFile(os.Getenv("MIREI_TEST_READY"), nil, 0600); err != nil {
			os.Exit(2)
		}
		time.Sleep(15 * time.Second)
		os.Exit(0)
	default:
		os.Exit(2)
	}
	os.Exit(7)
}

func TestRun(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	d := NewYTDLPDownloader(config.Config{YTDLPBin: bin})
	t.Run("success with stderr", func(t *testing.T) {
		t.Setenv("MIREI_TEST_YTDLP", "success")
		if err := d.run(t.Context(), testSourceURL, t.TempDir()); err != nil {
			t.Fatal(err)
		}
	})
	for _, mode := range []string{"failure", "long"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("MIREI_TEST_YTDLP", mode)
			err := d.run(t.Context(), testSourceURL, t.TempDir())
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 7 {
				t.Fatalf("expected wrapped exit code 7, got %v", err)
			}
			msg := err.Error()
			if mode == "failure" {
				if !strings.Contains(msg, "download started") || !strings.Contains(msg, "ERROR: 下载失败") {
					t.Errorf("missing stdout or stderr in %q", msg)
				}
				return
			}
			tail := strings.Repeat("中🎬", 999) + "尾部"
			if !strings.HasSuffix(msg, tail) || strings.Count(msg, "🎬") != 999 ||
				strings.ContainsAny(strings.TrimSuffix(msg, tail), "中🎬�") || strings.Contains(msg, "discard-me") {
				t.Error("expected only the last 2000 runes of the trimmed output")
			}
		})
	}
	t.Run("missing executable", func(t *testing.T) {
		dir := t.TempDir()
		missing := NewYTDLPDownloader(config.Config{YTDLPBin: filepath.Join(dir, "missing.exe")})
		if err := missing.run(t.Context(), testSourceURL, dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected missing executable error, got %v", err)
		}
	})
	t.Run("cancel before start", func(t *testing.T) {
		t.Setenv("MIREI_TEST_YTDLP", "success")
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := d.run(ctx, testSourceURL, t.TempDir()); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context cancellation, got %v", err)
		}
	})
	t.Run("cancel running process", func(t *testing.T) {
		dir := t.TempDir()
		ready := filepath.Join(dir, "started")
		t.Setenv("MIREI_TEST_YTDLP", "wait")
		t.Setenv("MIREI_TEST_READY", ready)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- d.run(ctx, testSourceURL, dir) }()
		deadline := time.After(5 * time.Second)
		for {
			if _, err := os.Stat(ready); err == nil {
				break
			}
			select {
			case err := <-done:
				t.Fatalf("process exited before cancellation: %v", err)
			case <-deadline:
				t.Fatal("process did not start")
			case <-time.After(10 * time.Millisecond):
			}
		}
		cancel()
		select {
		case err := <-done:
			if err == nil {
				t.Error("expected error after cancellation")
			}
		case <-time.After(5 * time.Second):
			t.Error("canceled process did not exit promptly")
		}
	})
}
