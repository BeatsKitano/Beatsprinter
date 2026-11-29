package printing

import (
	"sync"
	"time"
)

// 只缓存成功的初始化结果。暂时失败后短暂退避，同时到达的打印机共用一次重建。
func retryInitialization[T any](cooldown time.Duration, init func() (T, error)) func() (T, error) {
	var mu sync.Mutex
	var value T
	var err error
	var retryAfter time.Time
	var ready bool
	return func() (T, error) {
		mu.Lock()
		defer mu.Unlock()
		if !ready && !time.Now().Before(retryAfter) {
			value, err = init()
			ready = err == nil
			if !ready {
				retryAfter = time.Now().Add(cooldown)
			}
		}
		return value, err
	}
}
