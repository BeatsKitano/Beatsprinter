package bridge

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
)

type Prepare func(context.Context, printing.Options, []byte) (*printing.Prepared, error)

type dispatchStore interface {
	list() ([]record, error)
	document(record) ([]byte, error)
	transition(*record, string, string, string) error
}

const (
	initialStorageBackoff = 250 * time.Millisecond
	maxStorageBackoff     = 5 * time.Second
	driverSubmitTimeout   = 2 * time.Minute
)

// 单调递增序号决定同一队列的提交顺序。调度器只串行分配，独立打印机可并行工作。
type Worker struct {
	wake chan struct{}
	stop context.CancelFunc
	done chan struct{}

	// 多个打印机可能同时等待写盘。全部故障恢复后才允许继续派单。
	mu     sync.Mutex
	faults map[error]struct{}
}

func NewWorker(store *Store, prepare Prepare) *Worker { return startWorker(store, prepare) }

func startWorker(store dispatchStore, prepare Prepare) *Worker {
	ctx, cancel := context.WithCancel(context.Background())
	w := &Worker{wake: make(chan struct{}, 1), stop: cancel, done: make(chan struct{}), faults: make(map[error]struct{})}
	go w.loop(ctx, store, prepare)
	w.Wake()
	return w
}

func (w *Worker) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *Worker) Close() { w.stop(); <-w.done }

// Err 供桌面状态和接单接口读取。此处返回本地诊断，网页应使用固定错误码。
func (w *Worker) Err() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	for err := range w.faults {
		return err
	}
	return nil
}

// 只重试当前读写事务，从不重新调用打印驱动。即使故障持续存在也能及时退出；
// 最后一次落盘的 preparing/submitting 状态足以让下一次启动安全恢复。
func (w *Worker) retryStorage(ctx context.Context, operation string, action func() error) error {
	err := action()
	if err == nil {
		return nil
	}
	fault := fmt.Errorf("%s：%w", operation, err)
	log.Print(fault)
	w.mu.Lock()
	w.faults[fault] = struct{}{}
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		delete(w.faults, fault)
		w.mu.Unlock()
		w.Wake()
	}()
	for delay := initialStorageBackoff; ; delay = min(2*delay, maxStorageBackoff) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
			if err := action(); err == nil {
				return nil
			}
		}
	}
}

func (w *Worker) loop(ctx context.Context, store dispatchStore, prepare Prepare) {
	defer close(w.done)
	active := map[string]bool{}
	finished := make(chan string, maxActive)
	defer func() {
		for len(active) > 0 {
			delete(active, <-finished)
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		case printer := <-finished:
			delete(active, printer)
		}
		if w.Err() != nil {
			continue
		}
		var list []record
		err := w.retryStorage(ctx, "读取任务队列失败", func() error {
			var err error
			list, err = store.list()
			return err
		})
		if err != nil {
			return // 只有退出助手才会取消存储重试。
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Seq < list[j].Seq })
		for _, r := range list {
			if r.State != queued || active[r.Printer] || ctx.Err() != nil {
				continue
			}
			active[r.Printer] = true
			go func() {
				defer func() { finished <- r.Printer }()
				w.dispatch(ctx, store, r, prepare)
			}()
		}
	}
}

func (w *Worker) dispatch(ctx context.Context, store dispatchStore, r record, prepare Prepare) {
	transition := func(state, code, detail string) error {
		return w.retryStorage(ctx, "写入打印任务状态失败", func() error {
			return store.transition(&r, state, code, detail)
		})
	}
	// 解析、提交及清理都可能调用第三方代码。提交边界已落盘时必须保留核对提示；
	// 完成后的清理即使异常，也不能改写回执或再次提交任务。
	defer func() {
		if p := recover(); p != nil {
			log.Printf("任务 %s 在 %s 阶段异常：%v\n%s", r.ID, r.State, p, debug.Stack())
			switch r.State {
			case preparing, queued:
				transition(failed, "prepare-failed", "准备打印文档时发生异常")
			case submitting:
				transition(uncertain, "check-output", "系统提交期间发生异常，请核对出纸")
			}
		}
	}()
	if transition(preparing, "", "") != nil {
		return
	}
	var body []byte
	var readErr error
	if err := w.retryStorage(ctx, "读取打印任务正文失败", func() error {
		body, readErr = store.document(r)
		if errors.Is(readErr, errMissingDocument) {
			return nil // 缺失是单个文档的问题，不能因此暂停其他打印机。
		}
		return readErr
	}); err != nil {
		return
	}
	if readErr != nil {
		transition(failed, "prepare-failed", readErr.Error())
		return
	}
	doc, err := prepare(ctx, r.Options, body)
	if err != nil {
		if ctx.Err() != nil {
			transition(queued, "", "")
		} else {
			transition(failed, "prepare-failed", err.Error())
		}
		return
	}
	defer doc.Close()
	if ctx.Err() != nil {
		transition(queued, "", "")
		return
	}
	if transition(submitting, "", doc.Notes) != nil {
		return
	}
	if ctx.Err() != nil {
		transition(queued, "", "")
		return
	}
	call, cancel := context.WithTimeout(ctx, driverSubmitTimeout)
	defer cancel()
	receipt, err := doc.Submit(call)
	if err != nil {
		transition(uncertain, "check-output", err.Error())
		return
	}
	transition(submitted, "", doc.Notes+" "+receipt)
}
