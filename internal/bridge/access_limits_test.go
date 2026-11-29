package bridge

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// HTTP 和 WS 来自同一网站时共用额度，且额度只影响发现查询，不影响任务回执。
func TestDiscoveryBudgetSharedAcrossTransports(t *testing.T) {
	var calls atomic.Int32
	list := func(context.Context) ([]printing.Printer, error) {
		calls.Add(1)
		return []printing.Printer{{ID: "virtual"}}, nil
	}
	a := NewAPIWithDiscovery(nil, nil, Address, list, list)
	defer a.CloseSockets()
	for i := 0; i < discoveryBurst; i++ {
		res := getFrom(t, a, "/v1/printers", site)
		if res.Code != 200 || res.Header().Get("Access-Control-Allow-Origin") != site || res.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("查询 %d: %d %v", i, res.Code, res.Header())
		}
	}
	meta := `{"id":"test","path":"/printers?status=1"}`
	reply, err := a.socketCall(t.Context(), site, websocket.MessageText, strings.NewReader(meta))
	if err != nil || reply.Status != 429 {
		t.Fatalf("WS 应与 HTTP 共享额度：%+v %v", reply, err)
	}
	if res := getFrom(t, a, "/v1/printers", "http://new.example"); res.Code != 200 || calls.Load() != 1 {
		t.Fatalf("新网站应该复用一次已有查询：%d / %d", res.Code, calls.Load())
	}
}

func getFrom(t *testing.T, a *API, path, origin string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", "http://"+a.Host+path, nil)
	req.Header.Set("Origin", origin)
	res := httptest.NewRecorder()
	a.ServeHTTP(res, req)
	return res
}

// 同一状态采样可由 HTTP、事件订阅同时等待；首个页面离开不应中断其余订阅者。
func TestDiscoveryCacheKeepsSharedScanOnDisconnect(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	read := func(ctx context.Context) ([]printing.Printer, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-finish:
			return []printing.Printer{{ID: "virtual", Status: "online"}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	a := NewAPIWithDiscovery(nil, nil, Address, read, read)
	defer a.CloseSockets()
	first, cancel := context.WithCancel(t.Context())
	defer cancel()
	disconnected := make(chan error, 1)
	go func() { _, err := a.printerStates.get(first); disconnected <- err }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("状态读取未启动")
	}
	sub, unsubscribe := a.statuses.subscribe()
	defer unsubscribe()
	cancel()
	if err := <-disconnected; err != context.Canceled {
		t.Fatalf("网页关闭：%v", err)
	}
	close(finish)
	select {
	case snapshot := <-sub:
		if len(snapshot) != 1 || snapshot[0].Status != "online" || calls.Load() != 1 {
			t.Fatalf("状态订阅未共享探测：%+v / %d", snapshot, calls.Load())
		}
	case <-time.After(time.Second):
		t.Fatal("订阅未收到探测结果")
	}
	// 快速列表仍单独读取，不继承设备状态探测的结果。
	getFrom(t, a, "/v1/printers", site)
	if calls.Load() != 2 {
		t.Fatalf("快速列表应使用自己的缓存，读取 %d 次", calls.Load())
	}
}

func TestResourceBudgetsRecover(t *testing.T) {
	now := time.Now()
	var b originBudget
	for range submitBurst {
		if !b.allow(site, now, submitBurst, submitInterval) {
			t.Fatal("初始额度不足")
		}
	}
	if b.allow(site, now, submitBurst, submitInterval) || !b.allow(site, now.Add(submitInterval), submitBurst, submitInterval) {
		t.Fatal("拒绝过量提交，恢复后必须能够继续")
	}
	for i := 1; i < maxTrackedOrigins; i++ {
		b.allow(fmt.Sprint(i), now, submitBurst, submitInterval)
	}
	if b.allow("new", now, submitBurst, submitInterval) || !b.allow("new", now.Add(time.Minute), submitBurst, submitInterval) {
		t.Fatal("来源表应有界且能释放闲置名额")
	}

	var slots socketSlots
	for i := range maxSockets {
		if !slots.acquire(fmt.Sprint(i)) {
			t.Fatal("全局连接额度提前耗尽")
		}
	}
	if slots.acquire(site) {
		t.Fatal("超出全局连接上限")
	}
	slots.release("0")
	if !slots.acquire(site) {
		t.Fatal("断开后未释放名额")
	}
}

func TestSocketSlotsIncludeEventStreams(t *testing.T) {
	server := httptest.NewUnstartedServer(nil)
	host := server.Listener.Addr().String()
	list := func(context.Context) ([]printing.Printer, error) { return []printing.Printer{}, nil }
	a := NewAPIWithDiscovery(nil, nil, host, list, list)
	server.Config.Handler = a
	server.Start()
	defer server.Close()
	defer a.CloseSockets()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	url := "ws://" + host + "/v1/ws"
	opt := &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {site}}}
	for range maxOriginSockets {
		c, _, err := websocket.Dial(ctx, url+"?events=printers", opt)
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseNow()
		var snapshot struct{ Event string }
		if err := wsjson.Read(ctx, c, &snapshot); err != nil || snapshot.Event != "printers" {
			t.Fatalf("真实订阅握手：%v %v", snapshot, err)
		}
	}
	refused, res, err := websocket.Dial(ctx, url, opt)
	if refused != nil {
		refused.CloseNow()
	}
	if err == nil || res == nil || res.StatusCode != 429 {
		t.Fatalf("同站点订阅和命令连接应共享名额：%v %v", res, err)
	}
}

func TestBrowserErrorDetailAndOriginSize(t *testing.T) {
	a := NewAPI(nil, nil, Address)
	defer a.CloseSockets()
	if getFrom(t, a, "/v1/capabilities", "https://"+strings.Repeat("a", 2048)).Code != 403 {
		t.Fatal("过长来源应在进入存储前拒绝")
	}
	for _, state := range []string{failed, uncertain} {
		local := Job{State: state, Detail: "/private/tmp/print-output.pdf", Code: "sample"}
		web := browserReceipt(local)
		if web.Detail == "" || web.Detail == local.Detail || web.Code != local.Code {
			t.Fatalf("网页回执泄露系统诊断或丢失错误码：%+v", web)
		}
	}
	req := httptest.NewRequest("PUT", "http://"+Address+"/v1/jobs/demo", strings.NewReader("content"))
	req.Header.Set("Origin", site)
	res := httptest.NewRecorder()
	a.ServeHTTP(res, req)
	if res.Code != 503 || !strings.Contains(res.Body.String(), "queue-unavailable") {
		t.Fatalf("无派单服务仍接单：%d %s", res.Code, res.Body.String())
	}
}

// 驱动枚举失败时 HTTP 暂时返回 503；过期后的新查询应能恢复，且空列表的 JSON 类型稳定。
func TestDiscoveryRetriesAfterProbeFailure(t *testing.T) {
	var calls atomic.Int32
	list := func(context.Context) ([]printing.Printer, error) {
		if calls.Add(1) == 1 {
			panic("测试平台枚举异常")
		}
		return nil, nil
	}
	a := NewAPIWithDiscovery(nil, nil, Address, list, list)
	defer a.CloseSockets()
	for range 2 {
		res := getFrom(t, a, "/v1/printers", site)
		if res.Code != 503 || strings.Contains(res.Body.String(), "测试平台") {
			t.Fatalf("异常回执：%d %s", res.Code, res.Body.String())
		}
	}
	if calls.Load() != 1 {
		t.Fatal("失败的探测应短时缓存")
	}
	a.printers.mu.Lock()
	a.printers.current.expires = time.Now().Add(-time.Second)
	a.printers.mu.Unlock()
	res := getFrom(t, a, "/v1/printers", site)
	if res.Code != 200 || !strings.Contains(res.Body.String(), `"printers":[]`) || calls.Load() != 2 {
		t.Fatalf("刷新失败：%d %s / %d", res.Code, res.Body.String(), calls.Load())
	}
}
