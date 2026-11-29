package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/BeatsKitano/Beatsprinter/internal/bridge"
	"github.com/BeatsKitano/Beatsprinter/internal/printing"
)

// 本地确认范围使用真实存储。模拟系统先取消一项再报告离线，验证界面能够同时
// 得到已生效的本地结果、系统的部分结果和错误，并且保留确认期间接收的新任务。
func TestClearTasksPartialSystemResult(t *testing.T) {
	store, err := bridge.Open(filepath.Join(t.TempDir(), "queue.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	d := &Desktop{store: store, clearContext: context.Background()}
	if _, err := store.EnqueueTestPage("一号打印机", "60x40", 1); err != nil {
		t.Fatal(err)
	}
	preview, err := d.PreviewClearJobs()
	if err != nil {
		t.Fatal(err)
	}
	newer, err := store.EnqueueTestPage("二号打印机", "60x40", 1)
	if err != nil {
		t.Fatal(err)
	}
	var original printing.CancelScope
	result, err := d.clearThrough(preview.Through, func(ctx context.Context, s printing.CancelScope) (printing.CancelResult, error) {
		original = s
		if !s.OwnsTitle(printing.SpoolTitle(s.Instance, 1)) || s.OwnsTitle(printing.SpoolTitle(s.Instance, 2)) {
			t.Error("系统作业范围与用户确认的任务不一致")
		}
		return printing.CancelResult{Canceled: 1}, errors.New("离线队列")
	})
	if err != nil || result.Local.Pending != 1 || result.System.Canceled != 1 || len(result.System.Problems) != 1 {
		t.Fatalf("清理部分成功时回执不完整：%+v %v", result, err)
	}
	jobs, err := store.Recent()
	if err != nil || len(jobs) != 1 || jobs[0].ID != newer.ID {
		t.Fatalf("影响了确认后接收的任务：%+v %v", jobs, err)
	}
	result, err = d.clearThrough(preview.Through, func(ctx context.Context, s printing.CancelScope) (printing.CancelResult, error) {
		if s.Instance != original.Instance || s.Through != original.Through {
			t.Error("重试扩大了操作系统的清理范围")
		}
		return printing.CancelResult{}, nil
	})
	if err != nil || result.Local.Pending != 0 || len(result.System.Problems) != 0 {
		t.Fatalf("空范围重试失败：%+v %v", result, err)
	}
}
