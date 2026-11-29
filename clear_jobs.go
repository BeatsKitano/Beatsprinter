package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/bridge"
	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	clearHandoffGrace   = 3 * time.Second
	clearHandoffPoll    = 150 * time.Millisecond
	systemCancelTimeout = 30 * time.Second
)

// 预览只读取队列。快照令牌限定接单上界，用户阅读确认内容期间进入的新任务继续打印。
func (d *Desktop) PreviewClearJobs() (bridge.ClearPlan, error) {
	if err := d.ready(); err != nil {
		return bridge.ClearPlan{}, err
	}
	return d.store.PreviewClear()
}

type ClearJobsResult struct {
	Local  bridge.ClearPlan      `json:"local"`
	System printing.CancelResult `json:"system"`
}

// 只暴露给桌面窗口。先取消尚未交给驱动的任务，再按系统作业归属逐一请求取消。
// 跨系统操作无法合并成一个事务，系统阶段出错时仍将已完成的本地结果返回给用户。
func (d *Desktop) ClearJobs(through string) (ClearJobsResult, error) {
	if err := d.ready(); err != nil {
		return ClearJobsResult{}, err
	}
	if !d.clearMu.TryLock() {
		return ClearJobsResult{}, errors.New("正在清理任务，请稍候")
	}
	defer d.clearMu.Unlock()
	if err := d.clearContext.Err(); err != nil {
		return ClearJobsResult{}, err
	}
	return d.clearThrough(through, printing.CancelSystemJobs)
}

// 可替换系统取消调用以核验本地与驱动之间的交接，全流程测试使用独立临时数据库。
func (d *Desktop) clearThrough(through string, cancelSystem func(context.Context, printing.CancelScope) (printing.CancelResult, error)) (ClearJobsResult, error) {
	local, scope, err := d.store.ClearJobs(through)
	if err != nil {
		return ClearJobsResult{}, err
	}
	result := ClearJobsResult{Local: local}
	// 作业可能正在从助手转移到系统。给驱动短暂时间返回，再扫描系统队列；
	// 超时仍保留正在提交的回执，界面会提示需要复核的数量。
	if local.Submitting > 0 {
		if err := d.waitForHandoff(through); err != nil {
			result.System.Problems = append(result.System.Problems, err.Error())
			return result, nil
		}
		final, updatedScope, err := d.store.ClearJobs(through)
		if err != nil {
			result.System.Problems = append(result.System.Problems, err.Error())
			return result, nil
		}
		result.Local.Pending += final.Pending
		result.Local.History += final.History
		result.Local.Submitting = final.Submitting
		scope = updatedScope
	}
	ctx, cancel := context.WithTimeout(d.clearContext, systemCancelTimeout)
	defer cancel()
	result.System, err = cancelSystem(ctx, scope)
	if err != nil {
		result.System.Problems = append(result.System.Problems, fmt.Sprintf("系统队列：%v", err))
	}
	if len(result.System.Problems) == 0 {
		if err := d.store.FinishClear(scope); err != nil {
			result.System.Problems = append(result.System.Problems, fmt.Sprintf("保存系统清理结果失败：%v", err))
		}
	}
	return result, nil
}

func (d *Desktop) waitForHandoff(through string) error {
	timer := time.NewTimer(clearHandoffGrace)
	defer timer.Stop()
	poll := time.NewTicker(clearHandoffPoll)
	defer poll.Stop()
	for {
		select {
		case <-d.clearContext.Done():
			return d.clearContext.Err()
		case <-timer.C:
			return nil
		case <-poll.C:
			count, err := d.store.SubmittingThrough(through)
			if err != nil || count == 0 {
				return err
			}
		}
	}
}

// 打开操作系统自带的打印管理入口，让用户核对无法可靠识别的旧作业或已开始出纸的任务。
func (d *Desktop) OpenSystemPrinters() error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("/usr/bin/open", "-b", "com.apple.printcenter").Run()
	case "windows":
		return application.Get().Browser.OpenURL("ms-settings:printers")
	default:
		return errors.New("请在系统打印机设置中查看打印队列")
	}
}
