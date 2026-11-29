package bridge

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
)

// 一个助手共用一次系统状态读取。首个订阅启动采样，最后一个订阅退出时取消采样。
// 每个消费者最多缓存一份完整快照，因此慢页面也不会积压已经过时的变化。
type printerFeed struct {
	mu       sync.Mutex
	read     func(context.Context) ([]printing.Printer, error)
	interval time.Duration
	clients  map[chan []printing.Printer]struct{}
	last     []printing.Printer
	stop     context.CancelFunc
}

func newPrinterFeed(read func(context.Context) ([]printing.Printer, error), interval time.Duration) *printerFeed {
	return &printerFeed{read: read, interval: interval, clients: make(map[chan []printing.Printer]struct{})}
}

func (f *printerFeed) subscribe() (<-chan []printing.Printer, func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch := make(chan []printing.Printer, 1)
	f.clients[ch] = struct{}{}
	if f.last != nil {
		ch <- f.last
	}
	if f.stop == nil {
		ctx, cancel := context.WithCancel(context.Background())
		f.stop = cancel
		go f.run(ctx)
	}
	return ch, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.clients, ch)
		if len(f.clients) == 0 && f.stop != nil {
			f.stop()
			f.stop = nil
			f.last = nil
		}
	}
}

func (f *printerFeed) run(ctx context.Context) {
	for {
		list, err := f.read(ctx)
		// 空快照使界面上已有设备全部回到未知。恢复后照常发布真实快照。
		if err != nil || list == nil {
			list = []printing.Printer{}
		}
		f.mu.Lock()
		if ctx.Err() != nil {
			f.mu.Unlock()
			return
		}
		if f.last == nil || !slices.Equal(f.last, list) {
			f.last = list
			for ch := range f.clients {
				select {
				case <-ch:
				default:
				}
				ch <- list
			}
		}
		f.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(f.interval):
		}
	}
}
