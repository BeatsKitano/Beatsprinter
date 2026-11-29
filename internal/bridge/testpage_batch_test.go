package bridge

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
)

// 三次点击都先取得持久回执；用真正的派单器验证驱动只收到一个三份作业。
func TestDesktopBurstSubmitsOneDriverJob(t *testing.T) {
	s := openTestQueue(t)
	var calls, copies atomic.Int32
	w := NewWorker(s, func(_ context.Context, o printing.Options, _ []byte) (*printing.Prepared, error) {
		return &printing.Prepared{Close: func() {}, Submit: func(context.Context) (string, error) {
			copies.Add(int32(o.Copies))
			calls.Add(1)
			return "virtual-1", nil
		}}, nil
	})
	defer w.Close()
	var job Job
	for n := 1; n <= 3; n++ {
		r, err := s.EnqueueTestPage("test", "60x40", 1)
		if err != nil || r.TestCopies != n || (n > 1 && r.ID != job.ID) {
			t.Fatalf("第 %d 次点击回执异常：%+v %v", n, r, err)
		}
		job = r
		w.Wake()
	}
	waitForQueue(t, func() bool { r, _ := s.status(desktopOrigin, job.ID); return r.State == submitted })
	if calls.Load() != 1 || copies.Load() != 3 {
		t.Fatalf("提交 %d 次，共 %d 张", calls.Load(), copies.Load())
	}
}

// 确认合并遵循每台打印机的队尾、清空预览的范围及每个作业的份数上限。
func TestDesktopBurstBoundaries(t *testing.T) {
	s := openTestQueue(t)
	click := func(printer, paper string, copies int) Job {
		t.Helper()
		r, err := s.EnqueueTestPage(printer, paper, copies)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a := click("A", "60x40", 1)
	b := click("B", "60x40", 1)
	if click("A", "60x40", 1).ID != a.ID || click("B", "60x40", 1).ID != b.ID {
		t.Fatal("两台打印机未独立累计")
	}
	plan, err := s.PreviewClear()
	if err != nil {
		t.Fatal(err)
	}
	newA := click("A", "60x40", 1)
	if newA.ID == a.ID {
		t.Fatal("跨清空范围合并")
	}
	if _, _, err = s.ClearJobs(plan.Through); err != nil {
		t.Fatal(err)
	}
	if _, err = s.status(desktopOrigin, newA.ID); err != nil {
		t.Fatal("新点击已被清空", err)
	}
	click("A", "40x30", 1)
	if click("A", "60x40", 1).ID == newA.ID {
		t.Fatal("跨尺寸合并")
	}
	if _, err := s.enqueue(site, "web", printing.Options{Printer: "A"}, []byte("web")); err != nil {
		t.Fatal(err)
	}
	if r := click("A", "60x40", 1); r.TestCopies != 1 {
		t.Fatal("跨网页任务合并")
	}
	if r := click("A", "60x40", 100); r.TestCopies != 100 {
		t.Fatal("显式份数异常")
	}
	if r := click("A", "60x40", 1); r.TestCopies != 1 {
		t.Fatal("超过单次张数上限")
	}
}
