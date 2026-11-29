package bridge

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	bolt "go.etcd.io/bbolt"
)

// ClearPlan 的 Through 原样从预览带回确认操作。用字符串穿过 JS 可以完整
// 保留 64 位序号，附带数据库身份可防止旧窗口清理重建后的同号任务。
type ClearPlan struct {
	Through    string `json:"through"`
	Pending    int    `json:"pending"`
	History    int    `json:"history"`
	Submitting int    `json:"submitting"`
}

var legacyReceipts = []byte("legacy-spool-receipts")

func queueIdentity(tx *bolt.Tx) (string, error) {
	b, err := tx.CreateBucketIfNotExists([]byte("queue-metadata"))
	if err != nil {
		return "", err
	}
	k := []byte("instance")
	value := b.Get(k)
	if value == nil {
		value = make([]byte, 16)
		if _, err := rand.Read(value); err != nil {
			return "", err
		}
		if err := b.Put(k, value); err != nil {
			return "", err
		}
	}
	if len(value) != 16 {
		return "", errors.New("本机队列标识损坏")
	}
	return hex.EncodeToString(value), nil
}

func (s *Store) cutoff(tx *bolt.Tx, through string) (uint64, error) {
	instance, number, ok := strings.Cut(through, ":")
	seq, err := strconv.ParseUint(number, 10, 64)
	if !ok || instance != s.instance || err != nil || strconv.FormatUint(seq, 10) != number || seq > tx.Bucket(jobs).Sequence() {
		return 0, errors.New("清空范围无效，请重新预览")
	}
	return seq, nil
}

// 预览、确认和等待提交结束时使用同一套状态计数；高水位之后的任务始终保留。
func (s *Store) clearPlan(tx *bolt.Tx, seq uint64) (ClearPlan, []record, error) {
	list, err := records(tx)
	if err != nil {
		return ClearPlan{}, nil, err
	}
	list = slices.DeleteFunc(list, func(r record) bool { return r.Seq > seq })
	p := ClearPlan{Through: s.instance + ":" + strconv.FormatUint(seq, 10)}
	for _, r := range list {
		switch r.State {
		case queued, preparing:
			p.Pending++
		case submitting:
			p.Submitting++
		case submitted, uncertain, failed:
			p.History++
		default:
			return ClearPlan{}, nil, errors.New("任务状态异常，请重新检查队列")
		}
	}
	return p, list, nil
}

func (s *Store) PreviewClear() (ClearPlan, error) {
	var plan ClearPlan
	err := s.db.Update(func(tx *bolt.Tx) error {
		seq := tx.Bucket(jobs).Sequence()
		var err error
		plan, _, err = s.clearPlan(tx, seq)
		if err != nil {
			return err
		}
		// 预览前后的点击必须能分别清空和保留，因此冻结预览范围内的合并。
		return tx.Bucket([]byte("queue-metadata")).Put(clearPreviewSeq, binary.BigEndian.AppendUint64(nil, seq))
	})
	return plan, err
}

func (s *Store) SubmittingThrough(through string) (int, error) {
	var count int
	err := s.db.View(func(tx *bolt.Tx) error {
		seq, err := s.cutoff(tx, through)
		if err != nil {
			return err
		}
		p, _, err := s.clearPlan(tx, seq)
		count = p.Submitting
		return err
	})
	return count, err
}

// 旧系统作业没有独有标题。仅保存操作系统核对身份需要的回执、队列和时间，
// 正文和来源站点不保留。即使历史已被自动淘汰，显式清空时仍能查到这些凭证。
func saveLegacyReceipt(tx *bolt.Tx, r record) error {
	if r.Options.SpoolTitle != "" || (r.State != submitted && r.State != uncertain) || r.Printer == "" {
		return nil
	}
	requestID := printing.LegacySpoolReceipt(r.Printer, r.Detail)
	if requestID == "" {
		return nil // 系统无法验证的回执、准备说明和驱动错误随可见历史一同删除。
	}
	start := r.Created
	if !r.AcceptedAt.IsZero() {
		start = r.AcceptedAt
	}
	receipt := printing.LegacyJob{Seq: r.Seq, Printer: r.Printer, Receipt: requestID, Created: start, Updated: r.Updated}
	return put(tx.Bucket(legacyReceipts), binary.BigEndian.AppendUint64(nil, r.Seq), receipt)
}

// ClearJobs 先在同一事务写入三十天去重保护并删除正文和回执，再将操作系统清理
// 范围交给桌面层。submitting 可能已被驱动接走，须保留原记录供回执落盘和复核。
func (s *Store) ClearJobs(through string) (ClearPlan, printing.CancelScope, error) {
	var plan ClearPlan
	var scope printing.CancelScope
	err := s.db.Update(func(tx *bolt.Tx) error {
		seq, err := s.cutoff(tx, through)
		if err != nil {
			return err
		}
		p, list, err := s.clearPlan(tx, seq)
		if err != nil {
			return err
		}
		now := time.Now()
		for _, r := range list {
			if r.State == submitting {
				continue
			}
			if err := removeJob(tx, r, now, now.Add(dedupTTL)); err != nil {
				return err
			}
		}
		plan = p
		// 系统队列可能比本地历史保留得久，即使没有任何本地任务也须交出范围。
		scope = printing.CancelScope{Instance: s.instance, Through: seq}
		return tx.Bucket(legacyReceipts).ForEach(func(_, v []byte) error {
			var old printing.LegacyJob
			if err := json.Unmarshal(v, &old); err != nil {
				return err
			}
			if old.Seq <= seq {
				scope.Legacy = append(scope.Legacy, old)
			}
			return nil
		})
	})
	if err != nil {
		return ClearPlan{}, printing.CancelScope{}, err
	}
	return plan, scope, nil
}

// FinishClear 仅确认这一次成功交给系统层的旧回执。部分失败或中途退出时
// 不执行确认，下次显式清空会重查仍待处理的系统作业，后台不自动重试取消。
func (s *Store) FinishClear(scope printing.CancelScope) error {
	if scope.Instance != s.instance {
		return errors.New("本机队列已重建，请重新预览")
	}
	if len(scope.Legacy) == 0 {
		return nil
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(legacyReceipts)
		for _, old := range scope.Legacy {
			if old.Seq > scope.Through {
				return errors.New("旧回执超出清空范围")
			}
			if err := b.Delete(binary.BigEndian.AppendUint64(nil, old.Seq)); err != nil {
				return err
			}
		}
		return nil
	})
}
