package main

import (
	"bytes"
	"context"
	"path/filepath"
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
		if opt.Printer != queue || opt.Copies != 1 || opt.Type != "application/pdf" {
			t.Errorf("测试页任务参数异常：%+v", opt)
		}
		var renderer printing.Renderer
		pdf, err := renderer.Document(ctx, opt, data, printing.Size{Width: 60, Height: 40})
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
