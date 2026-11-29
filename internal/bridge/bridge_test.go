package bridge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
)

const site = "https://print.example.org"

// 模拟驱动只记录调用次数，不接触本机打印机。并发重复提交必须共用首个系统回执。
func TestBrowserRequestsAreIdempotent(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "queue.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var calls atomic.Int32
	worker := NewWorker(s, func(context.Context, printing.Options, []byte) (*printing.Prepared, error) {
		return &printing.Prepared{Close: func() {}, Submit: func(context.Context) (string, error) { calls.Add(1); return "virtual-1", nil }}, nil
	})
	defer worker.Close()
	api := NewAPI(s, worker, Address)
	request := func(origin, body string) int {
		r := httptest.NewRequest("PUT", "http://"+Address+"/v1/jobs/sample-1", strings.NewReader(body))
		r.Header.Set("Origin", origin)
		for k, v := range map[string]string{"Content-Type": "image/svg+xml", "X-Printer": "virtual", "X-Width-mm": "60", "X-Height-mm": "40", "X-Copies": "3"} {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w.Code
	}
	var group sync.WaitGroup
	for range 3 {
		group.Go(func() {
			if code := request(site, "<svg/>"); code != http.StatusAccepted {
				t.Errorf("重试状态 %d", code)
			}
		})
	}
	group.Wait()
	deadline := time.Now().Add(3 * time.Second)
	for {
		job, err := s.status(site, "sample-1")
		if err != nil {
			t.Fatal(err)
		}
		if job.State == submitted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待回执超时：%+v", job)
		}
		time.Sleep(time.Millisecond)
	}
	if calls.Load() != 1 {
		t.Fatalf("实际提交次数 %d", calls.Load())
	}
	if request(site, "different") != 409 {
		t.Fatal("同站点任务编号不能覆盖其他内容")
	}
	// 第二个 HTTP 来源可以立即枚举和提交，查询同名任务时只能看到自己的回执。
	other := "http://warehouse.example.org"
	q := httptest.NewRequest("GET", "http://"+Address+"/v1/jobs/sample-1", nil)
	q.Header.Set("Origin", other)
	w := httptest.NewRecorder()
	api.ServeHTTP(w, q)
	if w.Code != 404 {
		t.Fatalf("跨站读取任务：%d", w.Code)
	}
	if request(other, "new") != 202 {
		t.Fatal("新网站首次提交失败")
	}
}
func TestCrashRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{preparing, submitting} {
		_, err := s.enqueue(site, phase, printing.Options{}, []byte("data"))
		if err != nil {
			t.Fatal(err)
		}
		list, err := s.list()
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range list {
			if r.ID == phase {
				if err = s.transition(&r, phase, "", ""); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for id, want := range map[string]string{preparing: queued, submitting: uncertain} {
		job, err := s.status(site, id)
		if err != nil || job.State != want {
			t.Fatalf("%s: %+v %v", id, job, err)
		}
	}
}
