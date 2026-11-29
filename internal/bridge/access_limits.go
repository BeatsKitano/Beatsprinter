// 浏览器无需配对。按网站共享资源预算，让多个网页可以同时使用同一个助手。
package bridge

import (
	"sync"
	"time"
)

const (
	maxSockets        = 32
	maxOriginSockets  = 6 // 一个页面可同时使用命令连接与状态订阅。
	maxTrackedOrigins = 256
	discoveryBurst    = 12
	discoveryInterval = time.Second / 2
	submitBurst       = 16
	submitInterval    = time.Second
)

// 每个来源只保留一个时间戳：已花掉的额度在相应时间之后补齐。
// 来源表达到上限时回收已补齐额度的条目，限制常驻内存。
type originBudget struct {
	mu     sync.Mutex
	fullAt map[string]time.Time
}

func (b *originBudget) allow(origin string, now time.Time, burst int, interval time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fullAt == nil {
		b.fullAt = make(map[string]time.Time)
	}
	fullAt, exists := b.fullAt[origin]
	if !exists && len(b.fullAt) >= maxTrackedOrigins {
		for site, expires := range b.fullAt {
			if !expires.After(now) {
				delete(b.fullAt, site)
			}
		}
		if len(b.fullAt) >= maxTrackedOrigins {
			return false
		}
	}
	if fullAt.Before(now) {
		fullAt = now
	}
	next := fullAt.Add(interval)
	if next.Sub(now) > time.Duration(burst)*interval {
		return false
	}
	b.fullAt[origin] = next
	return true
}

type socketSlots struct {
	mu       sync.Mutex
	byOrigin map[string]int
	total    int
}

// 升级握手前预约名额；握手失败、浏览器断开及助手关闭都走同一个释放路径。
func (s *socketSlots) acquire(origin string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.total >= maxSockets || s.byOrigin[origin] >= maxOriginSockets {
		return false
	}
	if s.byOrigin == nil {
		s.byOrigin = make(map[string]int)
	}
	s.total++
	s.byOrigin[origin]++
	return true
}

func (s *socketSlots) release(origin string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total--
	s.byOrigin[origin]--
	if s.byOrigin[origin] == 0 {
		delete(s.byOrigin, origin)
	}
}
