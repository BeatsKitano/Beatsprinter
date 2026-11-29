package bridge

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	bolt "go.etcd.io/bbolt"
)

// 模拟旧版数据库：最早一单仍在排队，后续已超过 100 条。启动迁移和每次接单
// 都必须实际清理旧回执，同时保住在途正文以及被删回执的重试保护。
func TestHistoryLimitAcrossUpgradeAndNewJobs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	opt := printing.Options{Printer: "test", Copies: 1}
	body := []byte("sample")
	if _, err = s.enqueue(site, "pending", opt, body); err != nil {
		t.Fatal(err)
	}
	all, err := s.list()
	if err != nil {
		t.Fatal(err)
	}
	seed := all[0]
	err = s.db.Update(func(tx *bolt.Tx) error {
		for i := 0; i < maxRecentJobs+6; i++ {
			r := seed
			r.ID = fmt.Sprintf("old-%03d", i)
			r.State = submitted
			r.Seq, err = tx.Bucket(jobs).NextSequence()
			if err != nil {
				return err
			}
			if err := put(tx.Bucket(jobs), key(site, r.ID), r); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	checkCount := func() {
		t.Helper()
		actual, err := s.list()
		if err != nil || len(actual) != maxRecentJobs {
			t.Fatalf("数据库记录数 %d：%v", len(actual), err)
		}
	}
	checkCount()
	if _, err = s.enqueue(site, "next", opt, body); err != nil {
		t.Fatal(err)
	}
	checkCount()
	list, err := s.Recent()
	if err != nil || list[0].ID != "next" || list[len(list)-1].ID != "pending" {
		t.Fatalf("历史排序或在途任务异常：%v", err)
	}
	if data, err := s.document(seed); err != nil || string(data) != "sample" {
		t.Fatalf("在途正文丢失：%v", err)
	}
	for _, tc := range []struct {
		content string
		code    int
	}{{"sample", 410}, {"changed", 409}} {
		_, err := s.enqueue(site, "old-000", opt, []byte(tc.content))
		var problem *problem
		if !errors.As(err, &problem) || problem.status != tc.code {
			t.Fatalf("清理后重试应返回 %d：%v", tc.code, err)
		}
	}
	// 过期的保护键也会清理。与普通历史隔离的指纹不会长期增长。
	err = s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(dedupKeys)
		if err := b.SetSequence(0); err != nil {
			return err
		}
		for _, id := range []string{"expired-a", "expired-b"} {
			if err := put(b, evictedKey(site, id), dedupEntry{Until: time.Now().Add(-time.Hour).Unix()}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.enqueue(site, "later", opt, body); err != nil {
		t.Fatal(err)
	}
	if err := s.db.View(func(tx *bolt.Tx) error {
		for _, id := range []string{"expired-a", "expired-b"} {
			if tx.Bucket(dedupKeys).Get(evictedKey(site, id)) != nil {
				return fmt.Errorf("过期键 %s 仍存在", id)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// 仅新任务的提交事务触发蓝点；同号重试、冲突和重开数据库均不能伪造接单事件。
func TestJobArrivalNotification(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	opt := printing.Options{Printer: "virtual", Copies: 3}
	check := func(want bool) {
		t.Helper()
		select {
		case <-store.Arrivals():
			if !want {
				t.Fatal("意外的接单提示")
			}
		default:
			if want {
				t.Fatal("新任务缺少接单提示")
			}
		}
	}
	check(false)
	if _, err := store.enqueue("site", "first", opt, []byte("pdf")); err != nil {
		t.Fatal(err)
	}
	check(true)
	if _, err := store.enqueue("site", "first", opt, []byte("pdf")); err != nil {
		t.Fatal(err)
	}
	check(false)
	if _, err := store.enqueue("site", "first", opt, []byte("changed")); err == nil {
		t.Fatal("未拒绝任务号冲突")
	}
	check(false)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	check(false)
	if _, err := store.EnqueueTestPage("virtual"); err != nil {
		t.Fatal(err)
	}
	check(true)
}
