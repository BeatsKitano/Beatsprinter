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
	shutdownGrace         = 3 * time.Second
)

// 单调递增序号决定同一队列的提交顺序。调度器只串行分配，独立打印机可并行工作。
type Worker struct {
	wake     chan struct{}
	stop     context.CancelFunc
	done     chan struct{}
	drain    context.Context
	endDrain context.CancelFunc

	// 多个打印机可能同时等待写盘。全部故障恢复后才允许继续派单。
	mu     sync.Mutex
	faults map[error]struct{}
}

func NewWorker(store *Store, prepare Prepare) *Worker { return startWorker(store, prepare) }

func startWorker(store dispatchStore, prepare Prepare) *Worker {
	ctx, cancel := context.WithCancel(context.Background())
	drain, endDrain := context.WithCancel(context.Background())
	w := &Worker{
		wake: make(chan struct{}, 1), stop: cancel, done: make(chan struct{}),
		drain: drain, endDrain: endDrain, faults: make(map[error]struct{}),
	}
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

// Close 立即停止派单和准备。已经交给系统的任务共用一次宽限期，尽量保存真实回执。
func (w *Worker) Close() {
	w.stop()
	timer := time.AfterFunc(shutdownGrace, w.endDrain)
	<-w.done
	timer.Stop()
	w.endDrain()
}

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
	if err == nil || errors.Is(err, errStaleJob) {
		return err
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
			// 等待存储恢复期间也可能清空队列。旧快照应正常退出，不能一直
			// 重试并暂停其他打印机，也不能将缺失的任务再次写回数据库。
			if err := action(); err == nil || errors.Is(err, errStaleJob) {
				return err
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
	var deadline <-chan time.Time
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-deadline:
		case <-w.wake:
		case printer := <-finished:
			delete(active, printer)
		}
		if timer != nil {
			timer.Stop()
			deadline = nil
		}
		if ctx.Err() != nil {
			return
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
		// 同台后续任务已入队时，前一批立即封口，按原顺序提交。
		last := make(map[string]uint64)
		for _, r := range list {
			if r.State == queued {
				last[r.Printer] = r.Seq
			}
		}
		var next time.Time
		now := time.Now()
		for _, r := range list {
			if r.State != queued || active[r.Printer] || ctx.Err() != nil {
				continue
			}
			if last[r.Printer] == r.Seq && now.Before(r.TestReadyAt) {
				if next.IsZero() || r.TestReadyAt.Before(next) {
					next = r.TestReadyAt
				}
				continue
			}
			active[r.Printer] = true
			go func() {
				defer func() { finished <- r.Printer }()
				w.dispatch(ctx, store, r, prepare)
			}()
		}
		if !next.IsZero() {
			if timer == nil {
				timer = time.NewTimer(time.Until(next))
			} else {
				timer.Reset(time.Until(next))
			}
			deadline = timer.C
		}
	}
}

func (w *Worker) dispatch(ctx context.Context, store dispatchStore, r record, prepare Prepare) {
	transition := func(ctx context.Context, state, code, detail string) error {
		return w.retryStorage(ctx, "写入打印任务状态失败", func() error {
			return store.transition(&r, state, code, detail)
		})
	}
	if transition(ctx, preparing, "", "") != nil {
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
		transition(ctx, failed, "prepare-failed", readErr.Error())
		return
	}
	if ctx.Err() != nil {
		transition(ctx, queued, "", "")
		return
	}
	// 驱动协程独占临时文件，不接触数据库。即使系统调用在退出期限后才返回，
	// 它也只会清理文件，不能改写回执或再次发起打印。
	results := make(chan driverResult, 1)
	submit := make(chan context.Context)
	finished := make(chan struct{})
	go func(id string, options printing.Options) {
		defer close(finished)
		runDriver(ctx, prepare, id, options, body, submit, results)
	}(r.ID, r.Options)
	defer func() {
		close(submit)
		select {
		case <-finished:
		case <-w.drain.Done():
		}
	}()
	var ready driverResult
	select {
	case ready = <-results:
	case <-ctx.Done():
	}
	if ctx.Err() != nil {
		transition(ctx, queued, "", "")
		return
	}
	if ready.err != nil {
		transition(ctx, failed, "prepare-failed", ready.err.Error())
		return
	}
	if transition(ctx, submitting, "", ready.detail) != nil {
		return
	}
	if ctx.Err() != nil {
		transition(ctx, queued, "", "")
		return
	}
	call, cancel := context.WithTimeout(w.drain, driverSubmitTimeout)
	defer cancel()
	// 只有 preparing 与 submitting 都成功落盘后才允许调用驱动。
	select {
	case submit <- call:
	case <-ctx.Done():
		transition(ctx, queued, "", "")
		return
	}
	// 收到回执后也要在剩余宽限期内重试写盘。
	var receipt driverResult
	select {
	case receipt = <-results:
	case <-w.drain.Done():
		select {
		case receipt = <-results:
		default:
			transition(w.drain, uncertain, "check-output", "助手退出前未收到系统回执，请核对出纸")
			return
		}
	}
	if receipt.err != nil {
		transition(w.drain, uncertain, "check-output", receipt.err.Error())
		return
	}
	transition(w.drain, submitted, "", ready.detail+" "+receipt.detail)
}

type driverResult struct {
	detail string
	err    error
}

func runDriver(ctx context.Context, prepare Prepare, id string, options printing.Options, body []byte, submit <-chan context.Context, results chan<- driverResult) {
	// 准备或提交发生异常时回复当前阶段。完成后即使清理异常也要保留原回执。
	panicDetail := "准备打印文档时发生异常"
	defer func() {
		if p := recover(); p != nil {
			log.Printf("任务 %s 调用打印驱动时发生异常：%v\n%s", id, p, debug.Stack())
			if panicDetail != "" {
				results <- driverResult{err: errors.New(panicDetail)}
			}
		}
	}()
	doc, err := prepare(ctx, options, body)
	if err != nil {
		results <- driverResult{err: err}
		return
	}
	defer doc.Close()
	results <- driverResult{detail: doc.Notes}
	panicDetail = ""
	call, ok := <-submit
	if !ok {
		return
	}
	panicDetail = "系统提交期间发生异常，请核对出纸"
	receipt, err := doc.Submit(call)
	results <- driverResult{detail: receipt, err: err}
	panicDetail = ""
}
