package bridge

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
)

func TestWorkerShutdownPersistsReceiptAndKeepsNextJobQueued(t *testing.T) {
	s := &interruptedStore{Store: openTestQueue(t)}
	for _, id := range []string{"first", "next"} {
		if _, err := s.enqueue(site, id, printing.Options{Printer: "虚拟打印机"}, []byte(id)); err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	w := startWorker(s, func(preparing context.Context, _ printing.Options, _ []byte) (*printing.Prepared, error) {
		return &printing.Prepared{Close: func() {}, Submit: func(call context.Context) (string, error) {
			calls.Add(1)
			started <- preparing
			<-release
			if err := call.Err(); err != nil {
				return "", err
			}
			return "receipt-77", nil
		}}, nil
	})
	preparing := <-started
	s.failWrite.Store(true)
	done := make(chan struct{})
	go func() { w.Close(); close(done) }()
	<-preparing.Done()
	close(release)
	waitForQueue(t, func() bool {
		select {
		case <-done:
			return true
		default:
			return w.Err() != nil
		}
	})
	s.failWrite.Store(false)
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("退出时未能持久化驱动回执")
	}
	first, err := s.status(site, "first")
	if err != nil || first.State != submitted || !strings.Contains(first.Detail, "receipt-77") {
		t.Fatalf("宽限期内收到的系统回执未保存：%+v %v", first, err)
	}
	next, err := s.status(site, "next")
	if err != nil || next.State != queued || calls.Load() != 1 {
		t.Fatalf("退出时又提交了同一台打印机的下一单：%+v %v，提交次数 %d", next, err, calls.Load())
	}
}

func TestWorkerShutdownDeadlineWithUnresponsiveDriver(t *testing.T) {
	for _, phase := range []string{preparing, submitting} {
		t.Run(phase, func(t *testing.T) {
			t.Parallel()
			s := openTestQueue(t)
			opt := printing.Options{Printer: "虚拟打印机"}
			if _, err := s.enqueue(site, "slow", opt, []byte("slow")); err != nil {
				t.Fatal(err)
			}
			started := make(chan struct{})
			release := make(chan struct{})
			cleaned := make(chan struct{})
			var calls atomic.Int32
			w := NewWorker(s, func(context.Context, printing.Options, []byte) (*printing.Prepared, error) {
				if phase == preparing {
					close(started)
					<-release
				}
				return &printing.Prepared{Close: func() { close(cleaned) }, Submit: func(context.Context) (string, error) {
					calls.Add(1)
					close(started)
					<-release
					return "late receipt", nil
				}}, nil
			})
			<-started
			done := make(chan struct{})
			go func() { w.Close(); close(done) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				close(release)
				<-done
				t.Fatal("驱动未响应时退出超过了宽限期")
			}
			close(release)
			select {
			case <-cleaned:
			case <-time.After(time.Second):
				t.Fatal("驱动返回后未释放文档")
			}
			job, err := s.enqueue(site, "slow", opt, []byte("slow"))
			if err != nil {
				t.Fatal(err)
			}
			if phase == preparing {
				if job.State != queued || calls.Load() != 0 {
					t.Fatalf("准备中退出后任务应留在队列：%+v，提交次数 %d", job, calls.Load())
				}
			} else if job.State != uncertain || calls.Load() != 1 {
				t.Fatalf("超时退出后同号重试应保留核对提示：%+v，提交次数 %d", job, calls.Load())
			}
		})
	}
}
