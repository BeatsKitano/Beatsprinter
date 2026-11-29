package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// 两个协议重试同一个任务只产生一次驱动调用，回执仍按握手时的网站来源隔离。
func TestSocketHTTPSharedJob(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var submitted atomic.Int32
	w := NewWorker(s, func(context.Context, printing.Options, []byte) (*printing.Prepared, error) {
		return &printing.Prepared{Close: func() {}, Submit: func(context.Context) (string, error) { submitted.Add(1); return "test", nil }}, nil
	})
	defer w.Close()
	server := httptest.NewUnstartedServer(nil)
	host := server.Listener.Addr().String()
	a := NewAPI(s, w, host)
	server.Config.Handler = a
	server.Start()
	defer server.Close()
	defer a.CloseSockets()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	connect := func(origin string) *websocket.Conn {
		c, _, err := websocket.Dial(ctx, "ws://"+host+"/v1/ws", &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {origin}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.CloseNow() })
		return c
	}
	c := connect(site)
	headers := map[string]string{"Content-Type": "image/svg+xml", "X-Printer": "test", "X-Width-mm": "60", "X-Height-mm": "40", "X-Copies": "1"}
	meta := socketRequest{ID: "1", Path: "/jobs/ws-first", Headers: headers}
	header, _ := json.Marshal(meta)
	doc := []byte("<svg/>")
	if err := c.Write(ctx, websocket.MessageBinary, append(append(header, '\n'), doc...)); err != nil {
		t.Fatal(err)
	}
	check := func(c *websocket.Conn, want int) {
		var r socketReply
		if err := wsjson.Read(ctx, c, &r); err != nil || r.Status != want || r.ID != "1" {
			t.Fatalf("回执 %+v, %v", r, err)
		}
	}
	check(c, 202)
	query := func(c *websocket.Conn) {
		if err := wsjson.Write(ctx, c, socketRequest{ID: "1", Path: meta.Path}); err != nil {
			t.Fatal(err)
		}
	}
	other := connect("https://other.example")
	query(other)
	check(other, 404)
	req := httptest.NewRequest("PUT", "http://"+host+"/v1"+meta.Path, bytes.NewReader(doc))
	req.Header.Set("Origin", site)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res := httptest.NewRecorder()
	a.ServeHTTP(res, req)
	if res.Code != 202 {
		t.Fatalf("HTTP 重试 %s", res.Body.String())
	}
	query(c)
	check(c, 200)
	deadline := time.Now().Add(time.Second)
	for submitted.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if submitted.Load() != 1 {
		t.Fatalf("驱动调用 %d", submitted.Load())
	}
}

// 两个长连接共享一次系统查询；状态变化主动送达，重连得到当前快照。
func TestSocketPrinterSnapshots(t *testing.T) {
	server := httptest.NewUnstartedServer(nil)
	host := server.Listener.Addr().String()
	a := NewAPI(nil, nil, host)
	reports := make(chan string)

	a.statuses = newPrinterFeed(func(ctx context.Context) ([]printing.Printer, error) {

		select {
		case status := <-reports:
			return []printing.Printer{{ID: "usb", Status: status}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}, time.Millisecond)
	server.Config.Handler = a
	server.Start()
	defer server.Close()
	defer a.CloseSockets()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	connect := func() *websocket.Conn {
		c, _, err := websocket.Dial(ctx, "ws://"+host+"/v1/ws?events=printers", &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {site}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.CloseNow() })
		return c
	}
	read := func(c *websocket.Conn, status string) {
		var data struct {
			Event    string
			Printers []printing.Printer
		}
		if err := wsjson.Read(ctx, c, &data); err != nil || data.Event != "printers" || len(data.Printers) != 1 || data.Printers[0].Status != status {
			t.Fatalf("状态 %+v，错误 %v", data, err)
		}
	}
	send := func(status string) {
		select {
		case reports <- status:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	first := connect()
	send("online")
	read(first, "online")
	second := connect()
	read(second, "online")
	send("offline")
	read(first, "offline")
	read(second, "offline")
	first.CloseNow()
	third := connect()
	read(third, "offline")
}
