package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatsKitano/Beatsprinter/internal/bridge"
	bolt "go.etcd.io/bbolt"
)

func TestArchiveDamagedQueue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.db")
	content := bytes.Repeat([]byte("unreadable queue\n"), 2048)
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := bridge.Open(path)
	if err == nil {
		store.Close()
		t.Fatal("损坏队列被当作有效文件打开")
	}
	q := queueRecovery{path: path}
	q.inspect(err)
	backup, err := q.archive()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(backup)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("原任务文件未完整保留：%v", err)
	}
	again, err := q.archive()
	if err != nil || again != backup {
		t.Fatal("重复操作未返回相同备份")
	}
	store, err = bridge.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rows, err := store.Recent()
	if err != nil || len(rows) != 0 {
		t.Fatalf("重启后应当使用空队列：%v", err)
	}
}

func TestArchiveRefusesHealthyBusyOrChangedQueue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.db")
	if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	q := queueRecovery{path: path}
	for _, err := range []error{nil, bolt.ErrTimeout, os.ErrPermission, bolt.ErrVersionMismatch} {
		q.inspect(err)
		if _, err := q.archive(); err == nil {
			t.Fatal("误归档健康、占用或版本不兼容的队列")
		}
	}
	q.inspect(bolt.ErrInvalid)
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := q.archive(); err == nil {
		t.Fatal("误归档用户替换的文件")
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		t.Fatal("用户的文件已被移动")
	}
}

func TestActivityCanStopBeforeOrAfterStartup(t *testing.T) {
	for _, early := range []bool{true, false} {
		a := newTrayActivity()
		if early {
			a.stop()
		}
		a.start(make(chan []string), func([]string) {}, func(bool) {})
		a.stop()
		if !errors.Is(a.ctx.Err(), context.Canceled) {
			t.Fatal("退出应终止活动通知")
		}
	}
}
