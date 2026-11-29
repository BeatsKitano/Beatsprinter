package main

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/bridge"
	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	"github.com/pdfcpu/pdfcpu/pkg/api"
)

// 从实际的 Wails 方法接单，在系统提交边界用内存回执替代实体设备。
// 同时检查准备好的文档页数和份数，避免“单次点击打印多张”的回归。
func TestDesktopPrintTestPage(t *testing.T) {
	store, err := bridge.Open(filepath.Join(t.TempDir(), "queue.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const queue = "标签队列"
	worker := bridge.NewWorker(store, func(ctx context.Context, opt printing.Options, data []byte) (*printing.Prepared, error) {
		if opt.Size != (printing.Size{Width: 60, Height: 40}) || opt.Printer != queue || opt.Copies != 1 || opt.Type != "application/pdf" {
			t.Errorf("测试页任务参数异常：%+v", opt)
		}
		var renderer printing.Renderer
		pdf, err := renderer.Document(ctx, opt, data, opt.Size)
		if err != nil {
			return nil, err
		}
		pages, err := api.PageCount(ctx, bytes.NewReader(pdf), nil)
		if err != nil {
			return nil, err
		}
		if pages != 1 {
			t.Errorf("实际页数 %d", pages)
		}
		return &printing.Prepared{Close: func() {}, Submit: func(context.Context) (string, error) { return "virtual-1", nil }}, nil
	})
	defer worker.Close()
	desk := Desktop{store: store, worker: worker}
	if _, err := desk.PrintTestPage(""); err == nil {
		t.Fatal("未选打印机却已接单")
	}
	job, err := desk.PrintTestPage(queue)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		state, err := desk.State()
		if err != nil {
			t.Fatal(err)
		}
		if len(state.Jobs) != 1 || state.Jobs[0].ID != job.ID || state.Jobs[0].Origin != "本机测试页" {
			t.Fatalf("任务回执不匹配：%+v", state.Jobs)
		}
		switch state.Jobs[0].State {
		case "submitted":
			return
		case "failed", "uncertain":
			t.Fatalf("提交失败：%+v", state.Jobs[0])
		}
		if time.Now().After(deadline) {
			t.Fatalf("任务未在截止时间内提交：%+v", state.Jobs)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// 只替换托盘绘制和网页通知，验证提示重新计时并最终回到空闲图标，不触碰打印队列。
func TestActivityReturnsToIdle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	arrivals := make(chan []string, 1)
	badges := make(chan bool, 8)
	notifications := make(chan []string, 2)
	done := make(chan struct{})
	go func() {
		defer close(done)
		showJobActivity(ctx, arrivals, func(printers []string) { notifications <- printers }, func(active bool) { badges <- active })
	}()
	expect := func(want bool) {
		t.Helper()
		select {
		case got := <-badges:
			if got != want {
				t.Fatalf("托盘状态 %v，预期 %v", got, want)
			}
		case <-time.After(4 * time.Second):
			t.Fatal("托盘未更新")
		}
	}
	for _, queues := range [][]string{{"甲", "乙"}, {"丙"}} {
		arrivals <- queues
		expect(true)
		if got := <-notifications; !slices.Equal(got, queues) {
			t.Fatalf("通知队列 %v，预期 %v", got, queues)
		}
		expect(false)
	}
	expect(true)
	expect(false)
	if len(notifications) != 0 {
		t.Fatal("提示数与新任务数不一致")
	}
	cancel()
	<-done
}

// 使用真实的 Wails 菜单模型，验证版本来自安装包并位于第一行，不能触发操作。
func TestTrayMenuVersion(t *testing.T) {
	version, err := buildVersion()
	if err != nil {
		t.Fatal(err)
	}
	menu := trayMenu(func() { t.Fatal("查看版本时触发了退出") })
	defer menu.Destroy()
	header := menu.ItemAt(0)
	if header == nil || header.Label() != "Beatsprinter v"+version || header.Enabled() {
		t.Fatal("菜单首行应为只读的已安装版本")
	}
	if open := menu.FindByLabel("打开 Beatsprinter"); open == nil || !open.Enabled() {
		t.Fatal("打开主界面的独立入口不可用")
	}
}
