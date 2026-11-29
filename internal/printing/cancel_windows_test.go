package printing

import (
	"context"
	"strings"
	"testing"
	"time"
)

// 三个系统命令均替换为内存队列，连默认打印机也不会访问。
const windowsCancelMock = `
$instance = $env:BP_INSTANCE
function Get-Printer($ErrorAction) {
  [pscustomobject]@{Name='USB [A]*'}
  [pscustomobject]@{Name='Offline'}
}
function New-TestJob($id,$title,$status=0) {
  [pscustomobject]@{ID=$id;DocumentName=$title;JobStatus=$status;Queue='USB [A]*'}
}
function Get-PrintJob($PrinterObject,$ID,$ErrorAction) {
  if ($PrinterObject.Name -ceq 'Offline') { throw 'offline fixture' }
  if ($PrinterObject.Name -cne 'USB [A]*') { throw 'unexpected printer' }
  $jobs = @(
    New-TestJob 1 "Beatsprinter-$instance-2" 16
    New-TestJob 2 "Beatsprinter-$instance-3"
    New-TestJob 3 'Invoice'
    New-TestJob 4 'Beatsprinter-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-1'
    New-TestJob 5 'Beatsprinter'
    New-TestJob 6 "Beatsprinter-$instance-02"
    New-TestJob 7 "Beatsprinter-$instance-2" 128
    New-TestJob 8 "Beatsprinter-$instance-1"
    New-TestJob 9 "Beatsprinter-$instance-2"
    New-TestJob 10 "Beatsprinter-$instance-2"
    New-TestJob 11 "Beatsprinter-$instance-0"
    New-TestJob 12 "beatsprinter-$instance-1"
  )
  if (!$PSBoundParameters.ContainsKey('ID')) {
    if ($script:finished) { $jobs | Where-Object ID -ne 9 } else { $jobs }
    return
  }
  if ($ID -eq 8) { New-TestJob 8 'Reused job ID'; return }
  if ($ID -eq 9) { $script:finished = $true; throw 'job is gone' }
  $jobs | Where-Object ID -eq $ID
}
function Remove-PrintJob($InputObject,$Confirm,$ErrorAction) {
  if ($InputObject.ID -eq 10) { throw 'denied fixture' }
  if ($InputObject.ID -ne 1 -or $InputObject.Queue -cne 'USB [A]*') { throw 'unrelated job' }
}
`

func TestWindowsSelectiveCancel(t *testing.T) {
	original := windowsCancelBridge
	windowsCancelBridge = windowsCancelMock + original
	t.Cleanup(func() { windowsCancelBridge = original })
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	result, err := CancelSystemJobs(ctx, CancelScope{Instance: "0123456789abcdef0123456789abcdef", Through: 2})
	if err != nil || result.Canceled != 1 || len(result.Problems) != 3 {
		t.Fatalf("混合打印队列清理结果 %+v，错误 %v", result, err)
	}
	problems := strings.Join(result.Problems, "\n")
	for _, want := range []string{"denied fixture", "旧式 Beatsprinter", "offline fixture"} {
		if !strings.Contains(problems, want) {
			t.Errorf("清理结果缺少 %q：%s", want, problems)
		}
	}
}
