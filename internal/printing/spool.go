package printing

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

const (
	maxJobSpoolBytes = 128 << 20
	maxSpoolBytes    = 384 << 20
)

var spoolJobName = regexp.MustCompile(`^job-[0-9]+$`)
var spoolFileName = regexp.MustCompile(`^(document\.pdf|pages\.json|page-[0-9]+\.png)$`)

type spoolStore struct {
	root             string
	perJob, capacity int64
	mu               sync.Mutex
	used             int64
	// Windows 提交子进程可能在助手崩溃后继续读取页面。
	finishing map[string]int64
}

type spoolJob struct {
	store   *spoolStore
	dir     string
	used    int64
	cleanup sync.Once
}

// OpenSpool 在取得同目录队列独占锁后、启动调度前调用。锁由桌面层持有到全部任务退出，
// 因而此时私有目录里只可能有上次异常退出留下的文件。
func (r *Renderer) OpenSpool(configDir string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	root := filepath.Join(configDir, "spool-v1")
	if r.spool.root == root {
		return nil
	}
	if r.spool.root != "" {
		return errors.New("打印临时目录已初始化")
	}
	if err := os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("打印临时路径不是独立目录：%s", root)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	s := &r.spool
	finishing := make(map[string]int64)
	var used int64
	for _, entry := range entries {
		if !entry.IsDir() || !spoolJobName.MatchString(entry.Name()) {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		owned := true
		for _, file := range files {
			if !file.Type().IsRegular() || !spoolFileName.MatchString(file.Name()) {
				owned = false
				break
			}
		}
		if !owned {
			continue
		}
		busy, err := removeAbandonedJob(dir)
		if err != nil {
			return err
		}
		if busy {
			var size int64
			for _, file := range files {
				info, err := file.Info()
				if err != nil {
					return err
				}
				size += info.Size()
			}
			finishing[dir] = size
			used += size
		}
	}
	s.root, s.perJob, s.capacity = root, maxJobSpoolBytes, maxSpoolBytes
	s.used, s.finishing = used, finishing
	return nil
}

func (s *spoolStore) newJob() (*spoolJob, error) {
	if s.root == "" {
		return nil, errors.New("打印临时目录尚未初始化")
	}
	// 只复查启动时仍由旧系统子进程读取的目录，释放后才能为新任务折抵容量。
	s.mu.Lock()
	for dir, size := range s.finishing {
		busy, err := removeAbandonedJob(dir)
		if err != nil {
			s.mu.Unlock()
			return nil, err
		}
		if !busy {
			delete(s.finishing, dir)
			s.used -= size
		}
	}
	s.mu.Unlock()
	dir, err := os.MkdirTemp(s.root, "job-")
	if err != nil {
		return nil, err
	}
	return &spoolJob{dir: dir, store: s}, nil
}

func (j *spoolJob) close() {
	j.cleanup.Do(func() {
		if err := os.RemoveAll(j.dir); err != nil {
			// 删除失败时保留占用，防止相同故障反复消耗磁盘；下次启动再清理。
			log.Printf("无法清理打印临时文件：%v", err)
			return
		}
		j.store.mu.Lock()
		j.store.used -= j.used
		j.store.mu.Unlock()
	})
}

type spoolWriter struct {
	job  *spoolJob
	file *os.File
}

// 按实际编码块预留空间，覆盖 PDF、每页 PNG 和清单；并行磁盘写入不持配额锁。
func (w spoolWriter) Write(p []byte) (int, error) {
	j := w.job
	s := j.store
	size := int64(len(p))
	s.mu.Lock()
	if size > s.perJob-j.used {
		s.mu.Unlock()
		return 0, fmt.Errorf("单个任务的打印临时文件超过 %d MiB，请拆分文档", s.perJob>>20)
	}
	if size > s.capacity-s.used {
		s.mu.Unlock()
		return 0, fmt.Errorf("打印临时文件总量达到 %d MiB，请等待其他任务完成后重试", s.capacity>>20)
	}
	j.used += size
	s.used += size
	s.mu.Unlock()
	return w.file.Write(p)
}

func (j *spoolJob) writeFile(name string, encode func(io.Writer) error) (path string, err error) {
	path = filepath.Join(j.dir, name)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	return path, encode(spoolWriter{j, file})
}

func (j *spoolJob) writeBytes(name string, data []byte) (string, error) {
	return j.writeFile(name, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}
