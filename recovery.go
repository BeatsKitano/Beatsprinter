package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"

	"github.com/BeatsKitano/Beatsprinter/internal/bridge"
	bolt "go.etcd.io/bbolt"
)

// 只允许备份启动时已确认格式损坏的文件。锁冲突、权限问题和较新数据库版本应保留原队列。
type queueRecovery struct {
	mu      sync.Mutex
	path    string
	damaged os.FileInfo
	backup  string
}

func (q *queueRecovery) inspect(err error) {
	var syntax *json.SyntaxError
	var shape *json.UnmarshalTypeError
	if !errors.Is(err, bolt.ErrInvalid) && !errors.Is(err, bolt.ErrChecksum) && !errors.As(err, &syntax) && !errors.As(err, &shape) {
		return
	}
	if file, e := os.Lstat(q.path); e == nil && file.Mode().IsRegular() {
		q.damaged = file
	}
}

func (q *queueRecovery) status() (bool, string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.damaged != nil && q.backup == "", q.backup
}

// 同一文件系统内原子改名，完整保留旧任务和回执。下次正常启动时才创建新库。
func (q *queueRecovery) archive() (string, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.backup != "" {
		return q.backup, nil
	}
	if q.damaged == nil {
		return "", errors.New("当前队列无需重建")
	}
	file, err := os.Lstat(q.path)
	if err != nil {
		return "", err
	}
	if !os.SameFile(file, q.damaged) || file.Size() != q.damaged.Size() || !file.ModTime().Equal(q.damaged.ModTime()) {
		return "", errors.New("队列文件已变化，请重新启动助手检查")
	}
	dir, err := os.MkdirTemp(filepath.Dir(q.path), "queue-backup-")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "queue.db")
	if err := os.Rename(q.path, path); err != nil {
		os.Remove(dir)
		return "", err
	}
	q.backup = path
	return path, nil
}

// BackupDamagedQueue 仅供桌面设置调用；失败的实例重新取得本机服务端口，避免移动另一实例正在使用的队列。
func (d *Desktop) BackupDamagedQueue() (string, error) {
	l, err := net.Listen("tcp4", bridge.Address)
	if err != nil {
		return "", fmt.Errorf("本机打印服务正在运行或端口被占用：%w", err)
	}
	defer l.Close()
	return d.recovery.archive()
}
