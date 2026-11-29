package printing

import (
	"context"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// LegacyJob 来自本机已有的旧版回执，供能再次验证系统作业归属的平台使用。
type LegacyJob struct {
	Seq              uint64
	Printer, Receipt string
	Created, Updated time.Time
}

// Through 是用户打开确认界面时的最后接单序号。实例标识随队列代际变化，防止跨库误删。
type CancelScope struct {
	Instance string
	Through  uint64
	Legacy   []LegacyJob
}

const spoolTitlePrefix = "Beatsprinter-"

// SpoolTitle 由服务端写入驱动作业标题，网页任务号、显示名称均不作为作业归属依据。
func SpoolTitle(instance string, seq uint64) string {
	return spoolTitlePrefix + instance + "-" + strconv.FormatUint(seq, 10)
}

func (s CancelScope) OwnsTitle(title string) bool {
	if len(s.Instance) != 32 {
		return false
	}
	seqText, ok := strings.CutPrefix(title, spoolTitlePrefix+s.Instance+"-")
	if !ok {
		return false
	}
	seq, err := strconv.ParseUint(seqText, 10, 64)
	return err == nil && seq > 0 && seq <= s.Through && title == SpoolTitle(s.Instance, seq)
}

type CancelResult struct {
	Canceled int      `json:"canceled"`
	Problems []string `json:"problems"`
}

// 取消由当前桌面会话明确发起，批量操作只遍历和核对仍在系统中的作业。
func CancelSystemJobs(ctx context.Context, scope CancelScope) (CancelResult, error) {
	if _, err := hex.DecodeString(scope.Instance); err != nil || len(scope.Instance) != 32 {
		return CancelResult{}, errors.New("无法验证本机队列标识")
	}
	return cancelSystemJobs(ctx, scope)
}
