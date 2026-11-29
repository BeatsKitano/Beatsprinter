package bridge

import (
	"context"
	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	"log"
	"sort"
	"time"
)

type Prepare func(context.Context, printing.Options, []byte) (*printing.Prepared, error)

// 单调递增序号决定同一队列的提交顺序。调度器只串行分配，独立队列的耗时操作可并行执行。
type Worker struct {
	wake chan struct{}
	stop context.CancelFunc
	done chan struct{}
}

func NewWorker(store *Store, prepare Prepare) *Worker {
	ctx, cancel := context.WithCancel(context.Background())
	w := &Worker{make(chan struct{}, 1), cancel, make(chan struct{})}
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

type completion struct {
	printer string
	err     error
}

func (w *Worker) loop(ctx context.Context, store *Store, prepare Prepare) {
	defer close(w.done)
	active := map[string]bool{}
	finished := make(chan completion, maxActive)
	defer func() {
		for len(active) > 0 {
			result := <-finished
			delete(active, result.printer)
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		case res := <-finished:
			delete(active, res.printer)
			if res.err != nil {
				log.Print("任务持久化失败，暂停派单：", res.err)
				return
			}
		}
		list, err := store.list()
		if err != nil {
			log.Print("读取队列失败：", err)
			return
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Seq < list[j].Seq })
		for _, r := range list {
			if r.State != queued || active[r.Printer] || ctx.Err() != nil {
				continue
			}
			active[r.Printer] = true
			go func() { finished <- completion{r.Printer, dispatch(ctx, store, r, prepare)} }()
		}
	}
}
func dispatch(ctx context.Context, store *Store, r record, prepare Prepare) error {
	if err := store.transition(&r, preparing, "", ""); err != nil {
		return err
	}
	body, err := store.document(r)
	if err != nil {
		return store.transition(&r, failed, "prepare-failed", err.Error())
	}
	doc, err := prepare(ctx, r.Options, body)
	if err != nil {
		return store.transition(&r, failed, "prepare-failed", err.Error())
	}
	defer doc.Close()
	if ctx.Err() != nil {
		return store.transition(&r, queued, "", "")
	}
	if err := store.transition(&r, submitting, "", doc.Notes); err != nil {
		return err
	}
	call, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	receipt, err := doc.Submit(call)
	if err != nil {
		return store.transition(&r, uncertain, "check-output", err.Error())
	}
	return store.transition(&r, submitted, "", doc.Notes+" "+receipt)
}
