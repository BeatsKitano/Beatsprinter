package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// 图标只在启动时合成一次。圆点在右上角，白色描边使其在深浅菜单栏中都清晰。
func badgedTrayIcon(original []byte) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(original))
	if err != nil {
		return nil, err
	}
	bounds := src.Bounds()
	dst := image.NewRGBA(bounds)
	draw.Draw(dst, bounds, src, bounds.Min, draw.Src)
	radius := bounds.Dx() / 6
	center := image.Pt(bounds.Max.X-radius-1, bounds.Min.Y+radius+1)
	blue := color.RGBA{R: 0, G: 136, B: 255, A: 255}
	inner := radius - max(1, radius/6)
	for y := -radius; y <= radius; y++ {
		for x := -radius; x <= radius; x++ {
			dist := x*x + y*y
			switch {
			case dist <= inner*inner:
				dst.Set(center.X+x, center.Y+y, blue)
			case dist <= radius*radius:
				dst.Set(center.X+x, center.Y+y, color.White)
			}
		}
	}
	var out bytes.Buffer
	err = png.Encode(&out, dst)
	return out.Bytes(), err
}

// 集中消费接单事件，所有换图都在同一个协程按序执行。空闲时没有轮询或活动计时器。
func showJobActivity(ctx context.Context, arrivals <-chan []string, notify func([]string), setBadge func(bool)) {
	const phaseDuration = 650 * time.Millisecond
	const phases = 3 // 已点亮后依次熄灭、点亮、熄灭。
	var tick <-chan time.Time
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	remaining := 0
	for {
		select {
		case <-ctx.Done():
			return
		case printers := <-arrivals:
			notify(printers)
			setBadge(true)
			remaining = phases
			if timer == nil {
				timer = time.NewTimer(phaseDuration)
			} else {
				timer.Reset(phaseDuration)
			}
			tick = timer.C
		case <-tick:
			remaining--
			setBadge(remaining%2 == 1)
			if remaining > 0 {
				timer.Reset(phaseDuration)
			} else {
				tick = nil
			}
		}
	}
}

// trayActivity 管理托盘协程的启动与退出，兼容启动事件尚未送达时用户就退出的情况。
type trayActivity struct {
	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
	done   chan struct{}
}

func newTrayActivity() *trayActivity {
	ctx, cancel := context.WithCancel(context.Background())
	return &trayActivity{ctx: ctx, cancel: cancel, done: make(chan struct{})}
}
func (a *trayActivity) start(arrivals <-chan []string, notify func([]string), badge func(bool)) {
	// 只异步投递绘制，防止 UI 线程执行退出钩子时与同步 SetIcon 互相等待。
	onUI := func(f func()) {
		application.InvokeAsync(func() {
			if a.ctx.Err() == nil {
				f()
			}
		})
	}
	a.once.Do(func() {
		go func() {
			defer close(a.done)
			showJobActivity(a.ctx, arrivals, func(printers []string) {
				onUI(func() { notify(printers) })
			}, func(active bool) {
				onUI(func() { badge(active) })
			})
		}()
	})
}
func (a *trayActivity) stop() {
	a.cancel()
	a.once.Do(func() { close(a.done) })
	<-a.done
}
