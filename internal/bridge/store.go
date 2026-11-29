// Package bridge 实现可恢复的本地打印队列及 v1 浏览器协议。
package bridge

import (
	"bytes"

	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"fmt"

	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	bolt "go.etcd.io/bbolt"
)

const (
	maxActive      = 32
	maxQueuedBytes = 96 << 20
	historyTTL     = 30 * 24 * time.Hour
)
const (
	queued     = "queued"
	preparing  = "preparing"
	submitting = "submitting"
	submitted  = "submitted"
	failed     = "failed"
	uncertain  = "uncertain"
)

var jobs = []byte("jobs")
var bodies = []byte("documents")

type problem struct {
	code, message string
	status        int
}

func (p *problem) Error() string               { return p.message }
func issue(code, msg string, status int) error { return &problem{code, msg, status} }

// Job 是浏览器可读取的回执；文档正文不进入任务列表或诊断信息。
type Job struct {
	ID      string    `json:"id"`
	Origin  string    `json:"origin"`
	Printer string    `json:"printer"`
	State   string    `json:"state"`
	Detail  string    `json:"detail,omitempty"`
	Code    string    `json:"errorCode,omitempty"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}
type record struct {
	Job
	Options printing.Options
	Digest  string
	Seq     uint64
	Length  int
}
type Store struct{ db *bolt.DB }

func Open(path string) (*Store, error) {
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, bucket := range [][]byte{jobs, bodies} {
			if _, e := tx.CreateBucketIfNotExists(bucket); e != nil {
				return e
			}
		}
		list, err := records(tx)
		if err != nil {
			return err
		}
		for _, r := range list {
			switch r.State {
			case preparing:
				r.State = queued // 没有调用系统打印，恢复后可安全继续。
			case submitting:
				r.State = uncertain
				r.Detail = "助手在系统提交期间退出，请核对出纸"
				r.Code = "interrupted"
				if err := tx.Bucket(bodies).Delete(key(r.Origin, r.ID)); err != nil {
					return err
				}
			default:
				continue
			}
			r.Updated = time.Now()
			if err := put(tx.Bucket(jobs), key(r.Origin, r.ID), r); err != nil {
				return err
			}
		}
		return nil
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

// 任务号与站点组成唯一键。检查预算、去重和持久写入同一事务，让并发重试只占一单。
func (s *Store) enqueue(origin, id string, opt printing.Options, data []byte) (Job, error) {
	var r record
	opts, _ := json.Marshal(opt)
	h := sha256.New()
	h.Write(opts)
	h.Write([]byte{0})
	h.Write(data)
	sum := hex.EncodeToString(h.Sum(nil))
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
			return nil
		}
		list, err := records(tx)
		if err != nil {
			return err
		}
		active, total := 0, len(data)
		now := time.Now()
		for _, old := range list {
			switch old.State {
			case queued, preparing, submitting:
				active++
				total += old.Length
			default:
				if now.Sub(old.Updated) > historyTTL {
					if err := b.Delete(key(old.Origin, old.ID)); err != nil {
						return err
					}
				}
			}
		}
		if active >= maxActive || total > maxQueuedBytes {
			return issue("queue-full", "本机队列已满，请稍后重试", 429)
		}
		seq, err := b.NextSequence()
		if err != nil {
			return err
		}
		r = record{Job: Job{ID: id, Origin: origin, Printer: opt.Printer, State: queued, Created: now, Updated: now}, Options: opt, Digest: sum, Seq: seq, Length: len(data)}
		if err := tx.Bucket(bodies).Put(k, data); err != nil {
			return err
		}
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
			return issue("not-found", "没有找到本站点的任务", 404)
		}
		return json.Unmarshal(v, &r)
	})
	return r.Job, err
}

// 存储边界必须早于系统提交。终态回执与清理任务正文同事务持久化。
func (s *Store) transition(r *record, state, code, detail string) error {
	r.State = state
	r.Code = code
	r.Detail = detail
	r.Updated = time.Now()
	return s.db.Update(func(tx *bolt.Tx) error {
		k := key(r.Origin, r.ID)
		if state == failed || state == submitted || state == uncertain {
			if err := tx.Bucket(bodies).Delete(k); err != nil {
				return err
			}
		}
		return put(tx.Bucket(jobs), k, r)
	})
}
func (s *Store) document(r record) ([]byte, error) {
	var data []byte
	err := s.db.View(func(tx *bolt.Tx) error {
		data = bytes.Clone(tx.Bucket(bodies).Get(key(r.Origin, r.ID)))
		if data == nil {
			return fmt.Errorf("任务正文缺失")
		}
		return nil
	})
	return data, err
}
