package bridge

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	"github.com/coder/websocket"
)

// 首次安装、重启及坏配置均检查最终 HTTP 响应，覆盖预检和普通 API。
func TestWebsiteRulesLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "website-rules.json")
	newAPI := func() *API {
		a := NewAPI(nil, nil, Address)
		a.LoadWebsiteRules(path)
		t.Cleanup(a.CloseSockets)
		return a
	}
	check := func(a *API, origin string, want int) {
		t.Helper()
		for _, method := range []string{"GET", "OPTIONS"} {
			req := httptest.NewRequest(method, "http://"+Address+"/v1/capabilities", nil)
			req.Header.Set("Origin", origin)
			out := httptest.NewRecorder()
			a.ServeHTTP(out, req)
			expected := want
			if want == 200 && method == "OPTIONS" {
				expected = 204
			}
			if out.Code != expected || (want == 403 && out.Header().Get("Access-Control-Allow-Origin") != "") {
				t.Fatalf("%s %s: %d, want %d", method, origin, out.Code, expected)
			}
		}
	}
	a := newAPI()
	check(a, "https://office.example", 200)
	rules, err := a.SaveWebsiteRules(WebsiteRules{true, []string{" ERP.example. ", "erp.example", "127.0.0.1", "::1"}})
	if err != nil || len(rules.Domains) != 3 {
		t.Fatalf("保存规则 %v %v", rules, err)
	}
	a = newAPI()
	check(a, "http://erp.example:8080", 200)
	check(a, "http://127.0.0.1:17862", 200)
	check(a, "http://[::1]:8080", 200)
	check(a, "https://other.erp.example", 403)
	check(a, "https://erp.example.other", 403)
	if _, err := a.SaveWebsiteRules(WebsiteRules{false, []string{"https://erp.example/path"}}); err == nil {
		t.Fatal("错误输入不应覆盖已保存规则")
	}
	check(newAPI(), "https://office.example", 403)
	if _, err := a.SaveWebsiteRules(WebsiteRules{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	check(a, "http://127.0.0.1:17862", 403)
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	a = newAPI()
	if _, issue := a.WebsiteRules(); issue == "" {
		t.Fatal("应显示配置读取失败")
	}
	check(a, "https://office.example", 403)
	if _, err := a.SaveWebsiteRules(WebsiteRules{}); err != nil {
		t.Fatal(err)
	}
	check(newAPI(), "https://office.example", 200)
}

// 在真实握手后收紧名单，已连接的指令和状态通道都必须退出；允许的域名可继续握手。
func TestWebsiteRulesRevokeSockets(t *testing.T) {
	server := httptest.NewUnstartedServer(nil)
	host := server.Listener.Addr().String()
	discover := func(context.Context) ([]printing.Printer, error) { return []printing.Printer{}, nil }
	a := NewAPIWithDiscovery(nil, nil, host, discover, discover)
	a.LoadWebsiteRules(filepath.Join(t.TempDir(), "rules.json"))
	server.Config.Handler = a
	server.Start()
	defer server.Close()
	defer a.CloseSockets()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	addr := "ws://" + host + "/v1/ws"
	dial := func(path, origin string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, addr+path, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {origin}}})
	}
	var sockets []*websocket.Conn
	for _, suffix := range []string{"", "?events=printers"} {
		c, _, err := dial(suffix, "https://old.example")
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseNow()
		sockets = append(sockets, c)
	}
	if _, err := a.SaveWebsiteRules(WebsiteRules{true, []string{"erp.example"}}); err != nil {
		t.Fatal(err)
	}
	for _, c := range sockets {
		for {
			if _, _, err := c.Read(ctx); err != nil {
				break
			}
		}
		if ctx.Err() != nil {
			t.Fatal("撤销规则后连接未及时关闭")
		}
	}
	if c, r, err := dial("", "https://old.example"); err == nil || r == nil || r.StatusCode != 403 {
		if c != nil {
			c.CloseNow()
		}
		t.Fatal("被移除的网站仍可握手")
	}
	c, _, err := dial("", "https://erp.example")
	if err != nil {
		t.Fatal(err)
	}
	c.CloseNow()
}

// 模拟网页刚上传完毕时用户收紧规则，确保入库这一刻仍重新校验权限。
type onRead struct {
	io.Reader
	before func()
}

func (r *onRead) Read(data []byte) (int, error) {
	if r.before != nil {
		r.before()
		r.before = nil
	}
	return r.Reader.Read(data)
}
func TestWebsiteRulesChangeDuringUpload(t *testing.T) {
	store := openTestQueue(t)
	a := NewAPI(store, &Worker{}, Address)
	a.LoadWebsiteRules(filepath.Join(t.TempDir(), "rules.json"))
	body := &onRead{strings.NewReader("<svg/>"), func() {
		if _, err := a.SaveWebsiteRules(WebsiteRules{Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}}
	req := httptest.NewRequest("PUT", "http://"+Address+"/v1/jobs/changed", body)
	for k, v := range map[string]string{"Origin": "https://erp.example", "Content-Type": "image/svg+xml", "X-Printer": "queue", "X-Width-mm": "60", "X-Height-mm": "40", "X-Copies": "1"} {
		req.Header.Set(k, v)
	}
	out := httptest.NewRecorder()
	a.ServeHTTP(out, req)
	if out.Code != 403 {
		t.Fatalf("白名单收紧后仍允许入库：%d", out.Code)
	}
	jobs, err := store.Recent()
	if err != nil || len(jobs) != 0 {
		t.Fatalf("已撤销网站的任务仍已保存：%v %v", jobs, err)
	}
}
