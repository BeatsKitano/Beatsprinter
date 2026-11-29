// Package bridge 实现可恢复的本地打印队列及 v1 浏览器协议。
package bridge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	bolt "go.etcd.io/bbolt"
)

const (
	maxActive       = 32
	maxQueuedBytes  = 96 << 20
	maxOriginActive = 8
	maxOriginBytes  = 32 << 20
	maxRecentJobs   = 100
	dedupTTL        = 30 * 24 * time.Hour
)
const (
	queued     = "queued"
	preparing  = "preparing"
	submitting = "submitting"
	submitted  = "submitted"
	failed     = "failed"
	uncertain  = "uncertain"
)

const desktopOrigin = "本机测试页"

var errMissingDocument = errors.New("任务正文缺失")
var errStaleJob = errors.New("任务已清理或已重新接单")

var jobs = []byte("jobs")
var bodies = []byte("documents")
var dedupKeys = []byte("evicted-job-keys")

type problem struct {
	code, message string
	status        int
}

func (p *problem) Error() string               { return p.message }
func issue(code, msg string, status int) error { return &problem{code, msg, status} }

// Job 是浏览器可读取的回执；文档正文不进入任务列表或诊断信息。
type Job struct {
	ID         string    `json:"id"`
	Origin     string    `json:"origin"`
	Printer    string    `json:"printer"`
	State      string    `json:"state"`
	Detail     string    `json:"detail,omitempty"`
	Code       string    `json:"errorCode,omitempty"`
	Created    time.Time `json:"created"`
	Updated    time.Time `json:"updated"`
	TestCopies int       `json:"testCopies,omitempty"` // 桌面测试回执显示同一系统作业的总份数。
	AcceptedAt time.Time `json:"acceptedAt,omitzero"`  // 仅失败后重新接单时另记，首次接单沿用 Created。
}
type record struct {
	Job
	Options     printing.Options
	Digest      string
	Seq         uint64
	Length      int
	TestReadyAt time.Time `json:",omitzero"` // 桌面单张测试的合并截止时间，重启后继续使用。
}
type Store struct {
	db        *bolt.DB
	instance  string // 与数据库序号一起持久化，重建队列时重新生成。
	arrivalMu sync.Mutex
	arrivals  chan []string
}

// Arrivals 仅通知本次运行期间成功写入的新任务。密集到达可合并为一次界面提示。
func (s *Store) Arrivals() <-chan []string { return s.arrivals }

// 同时提交的事务可能并行执行 OnCommit。只合并尚未被界面取走的队列名。
func (s *Store) notifyArrival(printer string) {
	s.arrivalMu.Lock()
	defer s.arrivalMu.Unlock()
	var pending []string
	select {
	case pending = <-s.arrivals:
	default:
	}
	if !slices.Contains(pending, printer) {
		pending = append(pending, printer)
	}
	s.arrivals <- pending
}

// Windows 的可写内存映射会在 bbolt 校验元数据前扩大文件。先以只读
// 模式检查已有文件及待迁移记录，保证格式损坏时仍可逐字节归档原件。
func checkExistingQueue(path string) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || info.Size() == 0 {
		return err
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second, ReadOnly: true})
	if err != nil {
		return err
	}
	defer db.Close()
	return db.View(func(tx *bolt.Tx) error {
		if tx.Bucket(jobs) == nil {
			return nil
		}
		_, err := records(tx)
		return err
	})
}

func Open(path string) (*Store, error) {
	if err := checkExistingQueue(path); err != nil {
		return nil, err
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, arrivals: make(chan []string, 1)}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, bucket := range [][]byte{jobs, bodies, dedupKeys, legacyReceipts} {
			if _, e := tx.CreateBucketIfNotExists(bucket); e != nil {
				return e
			}
		}
		instance, err := queueIdentity(tx)
		if err != nil {
			return err
		}
		s.instance = instance
		list, err := records(tx)
		if err != nil {
			return err
		}
		for i := range list {
			r := &list[i]
			switch r.State {
			case queued:
				if r.Options.SpoolTitle != "" {
					continue
				}
			case preparing:
				r.State = queued // 没有调用系统打印，恢复后可安全继续。
				r.Updated = time.Now()
			case submitting:
				r.State = uncertain
				r.Updated = time.Now()
				r.Detail = "助手在系统提交期间退出，请核对出纸"
				r.Code = "interrupted"
				if err := tx.Bucket(bodies).Delete(key(r.Origin, r.ID)); err != nil {
					return err
				}
			default:
				continue
			}
			// 升级前排队或正在准备的任务尚未送入系统，可以安全补写标题。
			// 已经尝试提交的旧任务保留原回执，避免把新标题认作旧作业的凭证。
			if r.State == queued {
				r.Options.SpoolTitle = printing.SpoolTitle(instance, r.Seq)
			}
			if err := put(tx.Bucket(jobs), key(r.Origin, r.ID), r); err != nil {
				return err
			}
		}
		return trimHistory(tx, list, maxRecentJobs, time.Now())
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) Close() error { return s.db.Close() }
func put(b *bolt.Bucket, k []byte, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return b.Put(k, data)
}
func key(origin, id string) []byte { return []byte(origin + "\x00" + id) }
func records(tx *bolt.Tx) ([]record, error) {
	var list []record
	err := tx.Bucket(jobs).ForEach(func(_, v []byte) error {
		var r record
		if err := json.Unmarshal(v, &r); err != nil {
			return err
		}
		list = append(list, r)
		return nil
	})
	return list, err
}

// 淘汰可查看的回执后，短期保留哈希键、内容指纹和截止时间，防止网络重试再次出纸。
// 这份去重信息不含队列、任务详情或文档，不参与任务历史和调度。
type dedupEntry struct {
	Digest string
	Until  int64
}

func evictedKey(origin, id string) []byte {
	digest := sha256.Sum256(key(origin, id))
	return digest[:]
}

func evictedJob(tx *bolt.Tx, origin, id, digest string) error {
	value := tx.Bucket(dedupKeys).Get(evictedKey(origin, id))
	if value == nil {
		return nil
	}
	var entry dedupEntry
	if err := json.Unmarshal(value, &entry); err != nil {
		return err
	}
	if time.Now().Unix() >= entry.Until {
		return nil
	}
	if digest != "" && digest != entry.Digest {
		return issue("id-conflict", "此编号已用于其他打印内容", 409)
	}
	return issue("receipt-expired", "本地历史已清理，此任务不会重复提交", 410)
}

// 保留所有进行中的任务，再按接单顺序从最早的终态回执开始清理。
// 队列最多有 32 个在途任务，因此总能在 100 个名额内完整保留它们。
func trimHistory(tx *bolt.Tx, list []record, capacity int, now time.Time) error {
	keys := tx.Bucket(dedupKeys)
	// 用桶自己的序号保存上次清理时刻，避免每次接单遍历整个月的去重键。
	if now.Unix()-int64(keys.Sequence()) >= int64(time.Hour/time.Second) {
		var expired [][]byte
		cursor := keys.Cursor()
		for k, v := cursor.First(); k != nil; k, v = cursor.Next() {
			var entry dedupEntry
			if err := json.Unmarshal(v, &entry); err != nil {
				return err
			}
			if entry.Until <= now.Unix() {
				expired = append(expired, bytes.Clone(k))
			}
		}
		for _, k := range expired {
			if err := keys.Delete(k); err != nil {
				return err
			}
		}
		if err := keys.SetSequence(uint64(now.Unix())); err != nil {
			return err
		}
	}
	excess := len(list) - capacity
	if excess <= 0 {
		return nil
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Seq < list[j].Seq })
	for _, r := range list {
		switch r.State {
		case submitted, failed, uncertain:
		default:
			continue
		}
		if err := removeJob(tx, r, now, r.Updated.Add(dedupTTL)); err != nil {
			return err
		}
		excess--
		if excess == 0 {
			break
		}
	}
	return nil
}

// 正文、可见回执和去重保护必须原子更新。自动淘汰从任务结束计时，
// 用户显式清空从操作时刻计时，防止清空之后网页重发旧编号再次出纸。
func removeJob(tx *bolt.Tx, r record, now, protectedUntil time.Time) error {
	if protectedUntil.After(now) {
		if err := put(tx.Bucket(dedupKeys), evictedKey(r.Origin, r.ID), dedupEntry{r.Digest, protectedUntil.Unix()}); err != nil {
			return err
		}
	}
	if err := saveLegacyReceipt(tx, r); err != nil {
		return err
	}
	k := key(r.Origin, r.ID)
	if err := tx.Bucket(bodies).Delete(k); err != nil {
		return err
	}
	return tx.Bucket(jobs).Delete(k)
}

func contentDigest(opt printing.Options, data []byte) string {
	opt.SpoolTitle = ""
	opts, _ := json.Marshal(opt)
	h := sha256.New()
	h.Write(opts)
	h.Write([]byte{0})
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

// 任务号与站点组成唯一键。检查预算、去重和持久写入同一事务，让并发重试只占一单。
func (s *Store) enqueue(origin, id string, opt printing.Options, data []byte) (Job, error) {
	var r record
	sum := contentDigest(opt, data)
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(jobs)
		k := key(origin, id)
		if old := b.Get(k); old != nil {
			if err := json.Unmarshal(old, &r); err != nil {
				return err
			}
			if r.Digest != sum {
				return issue("id-conflict", "此编号已用于其他打印内容", 409)
			}
			if r.State != failed {
				return nil
			}
			// failed 只在交给驱动前写入。调用方主动重发相同内容时可复用编号并重新排队。
		} else if err := evictedJob(tx, origin, id, sum); err != nil {
			return err
		}
		list, err := records(tx)
		if err != nil {
			return err
		}
		active, total := 0, len(data)
		originActive, originBytes := 0, len(data)
		now := time.Now()
		if origin == desktopOrigin && opt.Copies == 1 {
			merged, err := s.mergeTestClick(tx, list, opt, data, now)
			if err != nil {
				return err
			}
			if merged != nil {
				r = *merged
				tx.OnCommit(func() { s.notifyArrival(opt.Printer) })
				return nil
			}
		}
		for _, old := range list {
			switch old.State {
			case queued, preparing, submitting:
				active++
				total += old.Length
				if old.Origin == origin {
					originActive++
					originBytes += old.Length
				}
			}
		}
		if active >= maxActive || total > maxQueuedBytes {
			return issue("queue-full", "本机队列已满，请稍后重试", 429)
		}
		if origin != desktopOrigin && (originActive >= maxOriginActive || originBytes > maxOriginBytes) {
			return issue("origin-queue-full", "本站点的在途任务已满，请稍后重试", 429)
		}
		created := now
		var acceptedAt time.Time
		if r.State == failed {
			// 重试覆盖原记录，无需腾出历史名额；领取新序号以排在已接收的任务之后。
			created = r.Created
			acceptedAt = now
		} else if err := trimHistory(tx, list, maxRecentJobs-1, now); err != nil {
			return err
		}
		seq, err := b.NextSequence()
		if err != nil {
			return err
		}
		opt.SpoolTitle = printing.SpoolTitle(s.instance, seq)
		r = record{Job: Job{ID: id, Origin: origin, Printer: opt.Printer, State: queued, Created: created, Updated: now, AcceptedAt: acceptedAt}, Options: opt, Digest: sum, Seq: seq, Length: len(data)}
		if origin == desktopOrigin {
			r.TestCopies = opt.Copies
		}
		if origin == desktopOrigin && opt.Copies == 1 {
			r.TestReadyAt = now.Add(testClickGap)
		}
		if err := tx.Bucket(bodies).Put(k, data); err != nil {
			return err
		}
		// 幂等命中在上方提前返回。事务提交成功后再唤醒界面，托盘绘制不会阻塞队列。
		tx.OnCommit(func() { s.notifyArrival(opt.Printer) })
		return put(b, k, r)
	})
	return r.Job, err
}
func (s *Store) list() ([]record, error) {
	var out []record
	err := s.db.View(func(tx *bolt.Tx) error { var e error; out, e = records(tx); return e })
	return out, err
}
func (s *Store) status(origin, id string) (Job, error) {
	var r record
	err := s.db.View(func(tx *bolt.Tx) error {
		v := tx.Bucket(jobs).Get(key(origin, id))
		if v == nil {
			if err := evictedJob(tx, origin, id, ""); err != nil {
				return err
			}
			return issue("not-found", "没有找到本站点的任务", 404)
		}
		return json.Unmarshal(v, &r)
	})
	return r.Job, err
}

// 存储边界必须早于系统提交。终态回执与清理任务正文同事务持久化。
func (s *Store) transition(r *record, state, code, detail string) error {
	next := *r
	next.State = state
	next.Code = code
	next.Detail = detail
	next.Updated = time.Now()
	err := s.db.Update(func(tx *bolt.Tx) error {
		k := key(r.Origin, r.ID)
		// 领取和提交都必须核对磁盘上的同一代任务。清空与状态切换共用写事务，
		// 所以正在合成的旧快照既不能重建正文，也不能越过 submitting 边界。
		v := tx.Bucket(jobs).Get(k)
		if v == nil {
			return errStaleJob
		}
		var current record
		if err := json.Unmarshal(v, &current); err != nil {
			return err
		}
		if current.Seq != r.Seq || current.State != r.State {
			return errStaleJob
		}
		if state == failed || state == submitted || state == uncertain {
			if err := tx.Bucket(bodies).Delete(k); err != nil {
				return err
			}
		}
		return put(tx.Bucket(jobs), k, next)
	})
	if err == nil {
		*r = next // 内存中的阶段始终代表已经成功持久化的阶段。
	}
	return err
}
func (s *Store) document(r record) ([]byte, error) {
	var data []byte
	err := s.db.View(func(tx *bolt.Tx) error {
		data = bytes.Clone(tx.Bucket(bodies).Get(key(r.Origin, r.ID)))
		if data == nil {
			return errMissingDocument
		}
		return nil
	})
	return data, err
}
