package worker

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"mirei/internal/config"
	"mirei/internal/model"
	"mirei/internal/repo"
)

type pollingRepo struct {
	repo.VideoRepository
	find func(context.Context) (*model.Video, error)
}

func (r *pollingRepo) FindNextQueued(ctx context.Context) (*model.Video, error) {
	return r.find(ctx)
}

func TestRunPolling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const interval = 350 * time.Millisecond
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var calls int
		r := &pollingRepo{find: func(queryCtx context.Context) (*model.Video, error) {
			calls++
			if queryCtx.Err() != nil {
				t.Error("unexpected query after cancellation")
			}
			if calls == 2 {
				return nil, errors.New("temporary database failure")
			}
			return nil, nil
		}}
		w := NewWorker(config.Config{PollInterval: interval}, r, nil, nil)
		done := make(chan struct{})
		go func() {
			defer close(done)
			w.Run(ctx)
		}()

		checkCalls := func(want int) {
			t.Helper()
			synctest.Wait()
			if calls != want {
				t.Fatalf("got %d queue queries, want %d", calls, want)
			}
		}
		checkCalls(0)
		for tick := 1; tick <= 3; tick++ {
			time.Sleep(interval - time.Nanosecond)
			checkCalls(tick - 1)
			time.Sleep(time.Nanosecond)
			checkCalls(tick)
		}

		cancel()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("Run did not return on cancellation")
		}
		time.Sleep(2 * interval)
		checkCalls(3)
	})
}

func TestRunAlreadyCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		r := &pollingRepo{find: func(context.Context) (*model.Video, error) {
			t.Fatal("queried the queue with an already canceled context")
			return nil, nil
		}}
		NewWorker(config.Config{PollInterval: time.Second}, r, nil, nil).Run(ctx)
	})
}
