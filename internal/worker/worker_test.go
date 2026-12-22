package worker

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mirei/internal/config"
	"mirei/internal/downloader"
	"mirei/internal/repo"
	"mirei/internal/storage"
)

func TestNewWorker(t *testing.T) {
	cfg := config.Config{
		TempDir:      filepath.Join(t.TempDir(), "归档 任务"),
		PollInterval: 350 * time.Millisecond,
	}
	r := &struct{ repo.VideoRepository }{}
	d := &struct{ downloader.Downloader }{}
	s := &struct{ storage.ObjectStorage }{}

	w := NewWorker(cfg, r, d, s)
	if w == nil {
		t.Fatal("NewWorker returned nil")
	}
	if w.repo != r || w.downloader != d || w.storage != s {
		t.Error("NewWorker did not preserve the injected dependencies")
	}
	if w.tempDir != cfg.TempDir || w.pollInterval != cfg.PollInterval {
		t.Errorf("worker tempDir, pollInterval = %q, %v, want %q, %v",
			w.tempDir, w.pollInterval, cfg.TempDir, cfg.PollInterval)
	}
}

func TestCreateJobDir(t *testing.T) {
	root := filepath.Join(t.TempDir(), "归档 任务", "mirei")
	w := NewWorker(config.Config{TempDir: root}, nil, nil, nil)
	for _, tc := range []struct {
		id   int64
		name string
	}{
		{12, "12"},
		{4294967297, "4294967297"},
	} {
		path, err := w.createJobDir(tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(root, tc.name); path != want {
			t.Fatalf("createJobDir(%d) = %q, want %q", tc.id, path, want)
		}
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() {
			t.Fatalf("expected a directory at %q, stat error: %v", path, err)
		}
	}
}

func TestCreateJobDirExistingDirectory(t *testing.T) {
	root := t.TempDir()
	w := NewWorker(config.Config{TempDir: root}, nil, nil, nil)
	dir := filepath.Join(root, "12")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(file, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := w.createJobDir(12); err != nil || got != dir {
		t.Fatalf("got %q, %v, want %q, nil", got, err, dir)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "sample" {
		t.Fatalf("existing file changed: data = %q, error = %v", data, err)
	}
}

func TestCreateJobDirFileConflict(t *testing.T) {
	root := t.TempDir()
	w := NewWorker(config.Config{TempDir: root}, nil, nil, nil)
	path := filepath.Join(root, "12")
	if err := os.WriteFile(path, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := w.createJobDir(12)
	var pathErr *os.PathError
	if got != "" || !errors.As(err, &pathErr) {
		t.Fatalf("got %q, %v, want empty path and a wrapped filesystem error", got, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "sample" {
		t.Fatalf("conflicting file changed: data = %q, error = %v", data, err)
	}
}
