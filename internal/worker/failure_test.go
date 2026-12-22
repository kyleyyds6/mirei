package worker

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"testing"
	"unicode/utf8"

	"mirei/internal/repo"
)

func TestTruncateError(t *testing.T) {
	limit := strings.Repeat("🎬中", 1000)
	for _, tc := range []struct{ name, input, want string }{
		{"empty", "", ""},
		{"short", "下载失败 🎬", "下载失败 🎬"},
		{"exactly 2000 runes", limit, limit},
		{"one extra rune", "前" + limit, limit},
		{"keep diagnostic tail", strings.Repeat("x", 3000) + "上传失败", strings.Repeat("x", 1996) + "上传失败"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := truncateError(tc.input)
			if !utf8.ValidString(got) || got != tc.want {
				t.Errorf("unexpected truncated error, got %d runes, want %d", utf8.RuneCountInString(got), utf8.RuneCountInString(tc.want))
			}
		})
	}
}

type failureRepo struct {
	repo.VideoRepository
	calls int
	id    int64
	msg   string
	err   error
}

func (r *failureRepo) MarkFailed(_ context.Context, id int64, msg string) error {
	r.calls++
	r.id, r.msg = id, msg
	return r.err
}

func TestMarkFailed(t *testing.T) {
	r := &failureRepo{}
	w := &Worker{repo: r}
	tail := strings.Repeat("🎬", 1996) + "下载失败"
	w.markFailed(t.Context(), 42, errors.New("discard this prefix "+tail))
	if r.calls != 1 || r.id != 42 || r.msg != tail {
		t.Errorf("MarkFailed calls=%d id=%d message length=%d, want one call for 42 with the final 2000 runes",
			r.calls, r.id, utf8.RuneCountInString(r.msg))
	}
}

func TestMarkFailedLogsBothErrors(t *testing.T) {
	var output bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(prev) })

	r := &failureRepo{err: errors.New("database unavailable")}
	w := &Worker{repo: r}
	cause := errors.New("upload denied")
	w.markFailed(t.Context(), 98765, cause)
	if r.calls != 1 || r.id != 98765 || r.msg != cause.Error() {
		t.Fatalf("unexpected failure update: calls=%d id=%d msg=%q", r.calls, r.id, r.msg)
	}
	for _, want := range []string{"98765", cause.Error(), r.err.Error()} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("log %q missing %q", output.String(), want)
		}
	}
}
