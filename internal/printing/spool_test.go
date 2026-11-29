package printing

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// 同时到达的任务共享同一次失败，冷却期结束后只重建一次，后续复用成功结果。
func TestPDFPoolInitRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transient := errors.New("临时故障")
		var attempts atomic.Int32
		get := retryInitialization(5*time.Second, func() (int, error) {
			if attempts.Add(1) == 1 {
				return 0, transient
			}
			return 42, nil
		})
		batch := func(want int, wantErr error) {
			var wg sync.WaitGroup
			for range 16 {
				wg.Go(func() {
					if n, err := get(); n != want || err != wantErr {
						t.Errorf("初始化结果 %d, %v", n, err)
					}
				})
			}
			wg.Wait()
		}
		batch(0, transient)
		time.Sleep(5*time.Second - time.Nanosecond)
		batch(0, transient)
		time.Sleep(time.Nanosecond)
		batch(42, nil)
		time.Sleep(time.Hour)
		batch(42, nil)
		if n := attempts.Load(); n != 2 {
			t.Fatalf("实际初始化次数 %d", n)
		}
	})
}

// 分页写入和并行任务共用硬配额，超限数据不会先落盘；清理后空间可立即复用。
func TestSpoolQuota(t *testing.T) {
	sp := spoolStore{root: t.TempDir(), perJob: 6, capacity: 9}
	a, err := sp.newJob()
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	b, err := sp.newJob()
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	if _, err := a.writeBytes("page-0.png", []byte("1234")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.writeBytes("page-1.png", []byte("567")); err == nil {
		t.Fatal("第二页应触发单任务限额")
	}
	if info, err := os.Stat(filepath.Join(a.dir, "page-1.png")); err != nil || info.Size() != 0 {
		t.Fatalf("超限写入漏到磁盘：%v, %v", info, err)
	}
	if _, err := b.writeBytes("page-0.png", []byte("12345")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.writeBytes("pages.json", []byte("6")); err == nil {
		t.Fatal("清单应计入总限额")
	}
	a.close()
	a.close()
	if _, err := b.writeBytes("page-1.png", []byte("6")); err != nil {
		t.Fatal(err)
	}
}

// 模拟上次启动中断，恢复只清理助手私有空间内生成的单据目录。
func TestSpoolStartupCleanup(t *testing.T) {
	dir := t.TempDir()
	var r Renderer
	if err := r.OpenSpool(dir); err != nil {
		t.Fatal(err)
	}
	job, err := r.spool.newJob()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := job.writeBytes("document.pdf", []byte("private")); err != nil {
		t.Fatal(err)
	}
	if err := r.OpenSpool(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(job.dir); err != nil {
		t.Fatal("不能清理本次启动的活动单据", err)
	}
	unrelated := filepath.Join(r.spool.root, "job-manual")
	if err := os.Mkdir(unrelated, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(dir, "job-123")
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	mixed := filepath.Join(r.spool.root, "job-456")
	if err := os.Mkdir(mixed, 0700); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(mixed, "个人文件.txt")
	if err := os.WriteFile(note, []byte("保留"), 0600); err != nil {
		t.Fatal(err)
	}
	var restarted Renderer
	if err := restarted.OpenSpool(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(job.dir); !os.IsNotExist(err) {
		t.Fatalf("中断任务未清理：%v", err)
	}
	for _, path := range []string{unrelated, outside, note} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("清理误触 %s：%v", path, err)
		}
	}
}

// 同时预留最后一块空间时只允许一个任务写入；各任务释放后占用归零。
func TestSpoolConcurrentWrites(t *testing.T) {
	s := spoolStore{root: t.TempDir(), perJob: 8, capacity: 8}
	var wg sync.WaitGroup
	var written atomic.Int32
	var jobs []*spoolJob
	for range 16 {
		job, err := s.newJob()
		if err != nil {
			t.Fatal(err)
		}
		jobs = append(jobs, job)
		wg.Go(func() {
			if _, err := job.writeBytes("document.pdf", []byte("12345678")); err == nil {
				written.Add(1)
			}
		})
	}
	wg.Wait()
	if written.Load() != 1 || s.used != 8 {
		t.Fatalf("磁盘限额未生效：成功任务 %d，总用量 %d", written.Load(), s.used)
	}
	for _, job := range jobs {
		job.close()
	}
	if s.used != 0 {
		t.Fatalf("清理后仍占用 %d 字节", s.used)
	}
}
