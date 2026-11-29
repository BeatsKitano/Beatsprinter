package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	bolt "go.etcd.io/bbolt"
)

func previewClear(t *testing.T, s *Store) ClearPlan {
	t.Helper()
	p, err := s.PreviewClear()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func clearSnapshot(t *testing.T, s *Store, p ClearPlan) (ClearPlan, printing.CancelScope) {
	t.Helper()
	done, scope, err := s.ClearJobs(p.Through)
	if err != nil {
		t.Fatal(err)
	}
	return done, scope
}

func TestClearDuringPrepareKeepsNewArrivalsAndStopsOldDriver(t *testing.T) {
	s := openTestQueue(t)
	opt := printing.Options{Printer: "虚拟打印机"}
	for _, id := range []string{"prepare", "waiting"} {
		if _, err := s.enqueue(site, id, opt, []byte(id)); err != nil {
			t.Fatal(err)
		}
	}
	preparingNow := make(chan struct{})
	resume := make(chan struct{})
	var calls atomic.Int32
	w := NewWorker(s, func(ctx context.Context, options printing.Options, data []byte) (*printing.Prepared, error) {
		if string(data) == "prepare" {
			close(preparingNow)
			select {
			case <-resume:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &printing.Prepared{Close: func() {}, Submit: func(context.Context) (string, error) {
			calls.Add(1)
			if string(data) != "later" {
				t.Errorf("已清理任务越过系统提交边界：%s", data)
			}
			return "virtual-123", nil
		}}, nil
	})
	defer w.Close()
	select {
	case <-preparingNow:
	case <-time.After(time.Second * 4):
		t.Fatal("未开始准备文档")
	}
	p := previewClear(t, s)
	if _, err := s.enqueue(site, "later", opt, []byte("later")); err != nil {
		t.Fatal(err)
	}
	list, err := s.list()
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	actual, scope := clearSnapshot(t, s, p)
	if actual != p || actual.Pending != 2 || scope.Through != 2 {
		t.Fatalf("清理边界或状态计数错误：%+v %+v", actual, scope)
	}
	if err := s.db.View(func(tx *bolt.Tx) error {
		var entry dedupEntry
		if err := json.Unmarshal(tx.Bucket(dedupKeys).Get(evictedKey(site, "prepare")), &entry); err != nil {
			return err
		}
		if entry.Until < before.Add(dedupTTL).Unix() || entry.Until > time.Now().Add(dedupTTL).Unix() {
			return fmt.Errorf("清空任务的去重截止时间错误：%d", entry.Until)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		if r.ID == "later" {
			continue
		}
		if _, err := s.document(r); !errors.Is(err, errMissingDocument) {
			t.Fatalf("任务 %s 清理后仍有正文：%v", r.ID, err)
		}
		if err := s.transition(&r, preparing, "", ""); !errors.Is(err, errStaleJob) {
			t.Fatalf("旧快照可以复活任务：%v", err)
		}
		for _, tc := range []struct {
			data string
			code int
		}{{r.ID, 410}, {"other", 409}} {
			_, err := s.enqueue(site, r.ID, opt, []byte(tc.data))
			var p *problem
			if !errors.As(err, &p) || p.status != tc.code {
				t.Fatalf("清理后重复任务 %s：%v", r.ID, err)
			}
		}
	}
	close(resume)
	w.Wake()
	waitForQueue(t, func() bool {
		job, _ := s.status(site, "later")
		return job.State == submitted
	})
	if calls.Load() != 1 || w.Err() != nil {
		t.Fatalf("驱动仅应收到新任务：%d 次，%v", calls.Load(), w.Err())
	}
}

func TestClearPreservesSubmittingUntilDriverReturns(t *testing.T) {
	s := openTestQueue(t)
	if _, err := s.enqueue(site, "handoff", printing.Options{Printer: "虚拟打印机"}, []byte("sample")); err != nil {
		t.Fatal(err)
	}
	inDriver := make(chan struct{})
	resume := make(chan struct{})
	var calls atomic.Int32
	w := NewWorker(s, func(context.Context, printing.Options, []byte) (*printing.Prepared, error) {
		return &printing.Prepared{Close: func() {}, Submit: func(ctx context.Context) (string, error) {
			calls.Add(1)
			close(inDriver)
			select {
			case <-resume:
			case <-ctx.Done():
				return "", ctx.Err()
			}
			return "job-12", nil
		}}, nil
	})
	defer w.Close()
	select {
	case <-inDriver:
	case <-time.After(4 * time.Second):
		t.Fatal("驱动未收到任务")
	}
	p := previewClear(t, s)
	actual, scope := clearSnapshot(t, s, p)
	if actual != p || actual.Submitting != 1 || actual.Pending+actual.History != 0 || scope.Through != 1 {
		t.Fatalf("提交中的任务应保留：%+v %+v", actual, scope)
	}
	if count, err := s.SubmittingThrough(p.Through); err != nil || count != 1 {
		t.Fatalf("等待中的驱动提交计数错误：%d %v", count, err)
	}
	close(resume)
	waitForQueue(t, func() bool {
		job, _ := s.status(site, "handoff")
		return job.State == submitted
	})
	actual, sameScope := clearSnapshot(t, s, p)
	if actual.Submitting != 0 || actual.History != 1 || calls.Load() != 1 || sameScope.Through != scope.Through {
		t.Fatalf("第二次清理未使用原上界：%+v %+v", actual, sameScope)
	}
	actual, sameScope = clearSnapshot(t, s, p)
	if actual.History != 0 || sameScope.Instance != scope.Instance || sameScope.Through != scope.Through {
		t.Fatalf("清空历史后丢失系统取消凭证：%+v %+v", actual, sameScope)
	}
}

// 模拟升级时已存在旧版去重指纹和 CUPS 回执。旧历史被淘汰后，系统取消失败、
// 助手重启、重试成功这几个环节都不能丢失凭证，也不能重新制造打印任务。
func TestClearUpgradeAndLegacyRetryAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	opt := printing.Options{Printer: "Printer", Copies: 1, Type: "application/pdf"}
	body := []byte("document")
	for _, id := range []string{"legacy-evicted", "legacy-retained", "queued", "preparing", "unknown"} {
		if _, err := s.enqueue(site, id, opt, body); err != nil {
			t.Fatal(err)
		}
	}
	// 旧版本的 Options JSON 不包含内部系统标题。升级后同一请求仍应命中同一指纹。
	digest := sha256.Sum256(append([]byte(`{"width":0,"height":0,"printer":"Printer","copies":1,"type":"application/pdf"}`+"\x00"), body...))
	oldDigest := hex.EncodeToString(digest[:])
	err = s.db.Update(func(tx *bolt.Tx) error {
		all, err := records(tx)
		if err != nil {
			return err
		}
		for _, r := range all {
			if r.Digest != oldDigest {
				return fmt.Errorf("现版本生成了与旧版不兼容的指纹：%s", r.Digest)
			}
			r.Options.SpoolTitle = ""
			switch r.ID {
			case "legacy-evicted", "legacy-retained":
				r.State = submitted
				r.Detail = fmt.Sprintf("驱动纸型 60×40 mm · 100%% request id is Printer-%d (1 file(s))", r.Seq)
			case "preparing":
				r.State = preparing
			case "unknown":
				r.State = uncertain
				r.Detail = "驱动错误 /private/path/document.pdf"
			}
			if err := put(tx.Bucket(jobs), key(site, r.ID), r); err != nil {
				return err
			}
		}
		return tx.DeleteBucket([]byte("queue-metadata"))
	})
	if err != nil {
		t.Fatal(err)
	}
	reopen := func() {
		t.Helper()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
	}
	reopen()
	list, err := s.list()
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(s.instance) {
		t.Fatalf("队列标识格式错误：%q", s.instance)
	}
	for _, r := range list {
		if r.State == queued && r.Options.SpoolTitle != printing.SpoolTitle(s.instance, r.Seq) {
			t.Fatalf("可安全重派的旧任务未补上系统标题：%+v", r)
		}
		if r.State == submitted && r.Options.SpoolTitle != "" {
			t.Fatalf("篡改了已提交的旧作业标题：%+v", r)
		}
		if _, err := s.enqueue(site, r.ID, opt, body); err != nil {
			t.Fatalf("旧指纹不再兼容：%v", err)
		}
	}
	if err := s.db.Update(func(tx *bolt.Tx) error {
		return trimHistory(tx, list, len(list)-1, time.Now())
	}); err != nil {
		t.Fatal(err)
	}
	p := previewClear(t, s)
	actual, scope := clearSnapshot(t, s, p)
	legacyCount := 2
	if runtime.GOOS == "windows" {
		legacyCount = 0 // 旧 Windows 回执没有系统作业号，无法作为撤销凭证。
	}
	if actual.History != 2 || actual.Pending != 2 || scope.Through != 5 || len(scope.Legacy) != legacyCount {
		t.Fatalf("旧凭证或本地计数不完整：%+v %+v", actual, scope)
	}
	for _, old := range scope.Legacy {
		if old.Receipt != fmt.Sprintf("Printer-%d", old.Seq) {
			t.Fatalf("保留的旧回执包含非必要的驱动详情：%+v", old)
		}
	}

	reopen()
	actual, again := clearSnapshot(t, s, p)
	if actual.Pending+actual.History+actual.Submitting != 0 || again.Instance != scope.Instance || !slices.Equal(again.Legacy, scope.Legacy) {
		t.Fatalf("重启后不能重试系统取消：%+v %+v", actual, again)
	}
	if _, err := s.enqueue(site, "preparing", opt, body); err == nil {
		t.Fatal("清理后的旧编号在重启后重复入队")
	}
	if err := s.FinishClear(again); err != nil {
		t.Fatal(err)
	}
	_, after := clearSnapshot(t, s, p)
	if len(after.Legacy) != 0 || after.Instance != scope.Instance || after.Through != scope.Through {
		t.Fatalf("成功后的系统取消范围错误：%+v", after)
	}
	if _, _, err := openTestQueue(t).ClearJobs(p.Through); err == nil {
		t.Fatal("重建数据库后不应接受旧预览")
	}
}

// 第一次状态写入失败时，用户可能在重试等待期间清空队列。
// 恢复后发现快照失效须立即结束这次派单，并解除整个助手的存储故障提示。
func TestClearDuringStorageBackoffEndsDispatch(t *testing.T) {
	w := &Worker{wake: make(chan struct{}, 1), faults: make(map[error]struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	calls := 0
	err := w.retryStorage(ctx, "准备提交", func() error {
		calls++
		if calls == 1 {
			return errors.New("临时写入失败")
		}
		return errStaleJob
	})
	if !errors.Is(err, errStaleJob) || calls != 2 || w.Err() != nil {
		t.Fatalf("已清理任务仍在重试：%v，次数 %d，状态 %v", err, calls, w.Err())
	}
}
