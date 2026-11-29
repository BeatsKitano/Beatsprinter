package bridge

import (
	"crypto/rand"
	"embed"
	"encoding/binary"
	"errors"
	"strings"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	bolt "go.etcd.io/bbolt"
)

// 内置网页与桌面从同一批 PDF 取样。规格标识只允许查表，不接受外部文件路径。
//
//go:embed testpage.pdf samples/*.pdf
var sampleFiles embed.FS

var testPageSamples = map[string]struct {
	size printing.Size
	path string
}{
	"80x100": {printing.Size{Width: 80, Height: 100}, "samples/80x100.pdf"},
	"60x40":  {printing.Size{Width: 60, Height: 40}, "testpage.pdf"},
	"40x30":  {printing.Size{Width: 40, Height: 30}, "samples/40x30.pdf"},
}

// EnqueueTestPage 为一台设备保存一笔任务，由驱动按份数打印同一张样张。
func (s *Store) EnqueueTestPage(printer, paper string, copies int) (Job, error) {
	if strings.TrimSpace(printer) == "" {
		return Job{}, errors.New("请选择打印机")
	}
	sample, ok := testPageSamples[paper]
	if !ok {
		return Job{}, errors.New("请选择有效的测试标签尺寸")
	}
	if copies < 1 || copies > printing.MaxSheets {
		return Job{}, errors.New("每台打印张数须在 1 至 100 之间")
	}
	pdf, err := sampleFiles.ReadFile(sample.path)
	if err != nil {
		return Job{}, err
	}
	opt := printing.Options{Printer: printer, Copies: copies, Type: "application/pdf", Size: sample.size}
	return s.enqueue(desktopOrigin, rand.Text(), opt, pdf)
}

// 现场三次点击相邻约 1.6–1.8 秒。逐次立即持久化，在短窗口内合并相同样张；
// 从第一份接单算起最多等待四秒。显式填写多张时，数量已经确定，直接派单。
const testClickGap = 2 * time.Second
const maxTestClickWait = 4 * time.Second

var clearPreviewSeq = []byte("clear-preview-seq")

// 只追加到同一打印机队尾的桌面测试任务。网页任务、尺寸切换、清空预览和
// 正在提交的作业都是边界。新序号也让 worker 无法领取合并前的旧快照。
func (s *Store) mergeTestClick(tx *bolt.Tx, list []record, opt printing.Options, data []byte, now time.Time) (*record, error) {
	var tail *record
	for i := range list {
		r := &list[i]
		if r.Printer == opt.Printer && (tail == nil || r.Seq > tail.Seq) {
			tail = r
		}
	}
	if tail == nil || tail.Origin != desktopOrigin || tail.State != queued || tail.Options.Size != opt.Size ||
		!now.Before(tail.TestReadyAt) || tail.Options.Copies >= printing.MaxSheets {
		return nil, nil
	}
	// 跨版本重启时，同尺寸的内置 PDF 也可能更新。只合并相同内容。
	if tail.Digest != contentDigest(tail.Options, data) {
		return nil, nil
	}
	if cutoff := tx.Bucket([]byte("queue-metadata")).Get(clearPreviewSeq); len(cutoff) == 8 && tail.Seq <= binary.BigEndian.Uint64(cutoff) {
		return nil, nil
	}
	b := tx.Bucket(jobs)
	seq, err := b.NextSequence()
	if err != nil {
		return nil, err
	}
	tail.Seq = seq
	tail.Options.SpoolTitle = printing.SpoolTitle(s.instance, seq)
	tail.Options.Copies++
	tail.TestCopies = tail.Options.Copies
	tail.Digest = contentDigest(tail.Options, data)
	tail.Updated = now
	tail.TestReadyAt = now.Add(testClickGap)
	limit := tail.Created.Add(maxTestClickWait)
	if limit.Before(tail.TestReadyAt) {
		tail.TestReadyAt = limit
	}
	if tail.Options.Copies == printing.MaxSheets {
		tail.TestReadyAt = now
	}
	return tail, put(b, key(tail.Origin, tail.ID), tail)
}
