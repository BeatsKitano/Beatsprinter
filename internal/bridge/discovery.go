package bridge

import (
	"context"
	"errors"
	"log"
	"runtime/debug"
	"sync"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
)

const discoveryTTL = 2 * time.Second
const discoveryTimeout = 10 * time.Second

type discoveryCall struct {
	done     chan struct{}
	printers []printing.Printer
	err      error
	expires  time.Time
}

type printerCache struct {
	mu      sync.Mutex
	current *discoveryCall
	service context.Context
	read    func(context.Context) ([]printing.Printer, error)
}

// 快速列表和带设备状态的列表分别缓存；HTTP、WS 命令、WS 订阅共享同类读取。
// 等待者断开只取消自己的等待，仍在读取的系统进程受服务生命周期和超时约束。
func (c *printerCache) get(ctx context.Context) ([]printing.Printer, error) {
	c.mu.Lock()
	call := c.current
	if call == nil || (!call.expires.IsZero() && !time.Now().Before(call.expires)) {
		call = &discoveryCall{done: make(chan struct{})}
		c.current = call
		go c.refresh(call)
	}
	c.mu.Unlock()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-call.done:
		return call.printers, call.err
	}
}

func (c *printerCache) refresh(call *discoveryCall) {
	ctx, cancel := context.WithTimeout(c.service, discoveryTimeout)
	defer cancel()
	printers, err := c.sample(ctx)
	if printers == nil && err == nil {
		printers = []printing.Printer{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// 失败也短暂缓存，断开的系统打印服务不会被多个网页同步反复唤起。
	call.printers, call.err, call.expires = printers, err, time.Now().Add(discoveryTTL)
	close(call.done)
}

// 异步探测运行在独立 goroutine 内。平台枚举异常转换为可恢复的查询失败，
// 并唤醒这一轮的所有等待者，下一次刷新仍可正常读取。
func (c *printerCache) sample(ctx context.Context) (printers []printing.Printer, err error) {
	defer func() {
		if failure := recover(); failure != nil {
			log.Printf("读取打印机发生异常：%v\n%s", failure, debug.Stack())
			err = errors.New("无法读取系统打印机")
		}
	}()
	return c.read(ctx)
}
