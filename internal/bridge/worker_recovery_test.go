package bridge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
)

func openTestQueue(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "queue.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func waitForQueue(t *testing.T, accept func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for !accept() {
		if time.Now().After(deadline) {
			t.Fatal("队列未能在规定时间内转入预期状态")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// 在真实队列外只替换选定的一次读写，确保测试可以精确跨过系统提交边界。
type interruptedStore struct {
	*Store
	failList  atomic.Bool
	failWrite atomic.Bool
}

func (s *interruptedStore) list() ([]record, error) {
	if s.failList.Load() {
		return nil, errors.New("模拟队列暂不可读")
	}
	return s.Store.list()
}

func (s *interruptedStore) transition(r *record, state, code, detail string) error {
	if state == submitted && s.failWrite.Load() {
		return errors.New("模拟回执暂不可写")
	}
	return s.Store.transition(r, state, code, detail)
}

func TestWorkerRecoversStorageWithoutRepeatingDriverSubmit(t *testing.T) {
	s := &interruptedStore{Store: openTestQueue(t)}
	s.failList.Store(true)
	s.failWrite.Store(true)
	opt := printing.Options{Printer: "虚拟打印机"}
	for _, id := range []string{"first", "next"} {
		if _, err := s.enqueue(site, id, opt, []byte(id)); err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	w := startWorker(s, func(context.Context, printing.Options, []byte) (*printing.Prepared, error) {
		return &printing.Prepared{Close: func() {}, Submit: func(context.Context) (string, error) {
			calls.Add(1)
			return "driver-job", nil
		}}, nil
	})
	defer w.Close()

	waitForQueue(t, func() bool { return w.Err() != nil })
	s.failList.Store(false)
	waitForQueue(t, func() bool { return calls.Load() == 1 && w.Err() != nil })
	job, err := s.status(site, "first")
	if err != nil || job.State != submitting {
		t.Fatalf("驱动已接单，回执写盘失败：%+v %v", job, err)
	}
	s.failWrite.Store(false)
	waitForQueue(t, func() bool {
		job, _ := s.status(site, "next")
		return w.Err() == nil && job.State == submitted
	})
	if got := calls.Load(); got != 2 {
		t.Fatalf("期望两份不同任务各提交一次，实际 %d 次", got)
	}
}

func TestWorkerCloseDuringStorageOutage(t *testing.T) {
	s := &interruptedStore{Store: openTestQueue(t)}
	s.failList.Store(true)
	w := startWorker(s, nil)
	waitForQueue(t, func() bool { return w.Err() != nil })
	done := make(chan struct{})
	go func() { w.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("退出时没有取消存储重试")
	}
}

func TestWorkerContainsPerJobPanicsAndRetriesOnlyBeforeSubmit(t *testing.T) {
	s := openTestQueue(t)
	opt := printing.Options{Printer: "虚拟打印机"}
	var prepares, calls atomic.Int32
	w := NewWorker(s, func(_ context.Context, _ printing.Options, data []byte) (*printing.Prepared, error) {
		id := string(data)
		if id == "prepare" && prepares.Add(1) == 1 {
			panic("模拟解析器异常")
		}
		return &printing.Prepared{
			Close: func() {
				if id == "cleanup" {
					panic("模拟清理异常")
				}
			},
			Submit: func(context.Context) (string, error) {
				calls.Add(1)
				if id == "submit" {
					panic("模拟驱动异常")
				}
				return "driver-job", nil
			},
		}, nil
	})
	defer w.Close()
	send := func(id string) Job {
		t.Helper()
		job, err := s.enqueue(site, id, opt, []byte(id))
		if err != nil {
			t.Fatal(err)
		}
		w.Wake()
		return job
	}
	waitForState := func(id, state string) {
		t.Helper()
		waitForQueue(t, func() bool { job, _ := s.status(site, id); return job.State == state })
	}
	for _, outcome := range []struct{ id, want string }{{"prepare", failed}, {"submit", uncertain}, {"cleanup", submitted}} {
		send(outcome.id)
		waitForState(outcome.id, outcome.want)
	}
	if got := send("submit").State; got != uncertain {
		t.Fatalf("已尝试交给驱动的任务被重新排队：%s", got)
	}
	if _, err := s.enqueue(site, "prepare", opt, []byte("changed")); err == nil {
		t.Fatal("准备失败的编号也必须校验内容指纹")
	}
	if got := send("prepare").State; got != queued {
		t.Fatalf("准备失败后同号重试未入队：%s", got)
	}
	waitForState("prepare", submitted)
	if got := calls.Load(); got != 3 {
		t.Fatalf("交给驱动的次数 %d，期望 3", got)
	}
}

func TestOriginQueueBudgetsAndRetryAtCapacity(t *testing.T) {
	s := openTestQueue(t)
	data := []byte("单笔任务")
	opt := printing.Options{}
	queue := func(origin, id string, body []byte) error {
		_, err := s.enqueue(origin, id, opt, body)
		return err
	}
	if err := queue(site, "failed", data); err != nil {
		t.Fatal(err)
	}
	records, err := s.list()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.transition(&records[0], failed, "prepare-failed", ""); err != nil {
		t.Fatal(err)
	}
	for i := range maxOriginActive {
		if err := queue(site, fmt.Sprint(i), data); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"extra", "failed"} {
		var p *problem
		if err := queue(site, id, data); !errors.As(err, &p) || p.code != "origin-queue-full" || p.status != 429 {
			t.Fatalf("已占满单站名额 %s：%v", id, err)
		}
	}
	if err := queue(site, "0", data); err != nil {
		t.Fatalf("重复任务不应占用新名额：%v", err)
	}
	if _, err := s.EnqueueTestPage("虚拟打印机", "60x40", 1); err != nil {
		t.Fatalf("单站满额影响桌面任务：%v", err)
	}

	other := "http://other.example.org"
	chunk := bytes.Repeat([]byte{'x'}, printing.MaxBytes)
	for i := range maxOriginBytes / printing.MaxBytes {
		if err := queue(other, fmt.Sprint(i), chunk); err != nil {
			t.Fatal(err)
		}
	}
	var p *problem
	if err := queue(other, "too-big", []byte{'x'}); !errors.As(err, &p) || p.code != "origin-queue-full" {
		t.Fatalf("超过单站字节配额：%v", err)
	}
}

func TestInterruptedReceiptWriteReopensAsUncertain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s := &interruptedStore{Store: store}
	s.failWrite.Store(true)
	if _, err := s.enqueue(site, "pending-receipt", printing.Options{}, []byte("pdf")); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	w := startWorker(s, func(context.Context, printing.Options, []byte) (*printing.Prepared, error) {
		return &printing.Prepared{Close: func() {}, Submit: func(context.Context) (string, error) {
			calls.Add(1)
			return "job-1", nil
		}}, nil
	})
	waitForQueue(t, func() bool { return w.Err() != nil })
	w.Close()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	job, err := reopened.enqueue(site, "pending-receipt", printing.Options{}, []byte("pdf"))
	if err != nil || job.State != uncertain || calls.Load() != 1 {
		t.Fatalf("回执写入中断后重启并重发：%+v，驱动调用 %d 次，错误 %v", job, calls.Load(), err)
	}
}
