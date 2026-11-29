package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// 查询使用 JSON 文本。提交使用一个二进制消息：一行 JSON 请求头、换行和文档原件。
// 整个文档由公共提交入口在上传名额内读取，多个并发任务的请求头与文件不会串包。
const socketHeaderLimit = 8 << 10

type socketRequest struct {
	ID      string            `json:"id"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers,omitempty"`
}
type socketReply struct {
	ID     string `json:"id"`
	Status int    `json:"status"`
	Data   any    `json:"data"`
}

func (a *API) serveSocket(w http.ResponseWriter, r *http.Request) {
	a.socketLifetime.RLock()
	defer a.socketLifetime.RUnlock()
	if a.socketContext.Err() != nil {
		http.Error(w, "助手正在退出", 503)
		return
	}
	origin := r.Header.Get("Origin")
	if !a.slots.acquire(origin) {
		writeError(w, issue("socket-limit", "连接数已达上限，请稍后重连", http.StatusTooManyRequests))
		return
	}
	defer a.slots.release(origin)
	ctx, cancel := context.WithCancel(a.socketContext)
	defer cancel()
	conn := &siteConnection{origin, cancel}
	if !a.access.register(conn) {
		writeError(w, siteDenied())
		return
	}
	defer a.access.remove(conn)
	// Origin 已由公共入口校验，此处按桌面策略管理连接整个生命周期。
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer c.CloseNow()
	if r.URL.Query().Get("events") == "printers" {
		ctx = c.CloseRead(ctx)
		snapshots, remove := a.statuses.subscribe()
		defer remove()
		for {
			select {
			case <-ctx.Done():
				return
			case list := <-snapshots:
				if !socketWrite(ctx, c, map[string]any{"event": "printers", "printers": list}) {
					return
				}
			}
		}
	}
	c.SetReadLimit(printing.MaxBytes + socketHeaderLimit)
	for {
		kind, reader, err := c.Reader(ctx)
		if err != nil {
			return
		}
		// 首个数据帧到达后限制读完单次请求的时间；空闲长连接不占上传名额。
		deadline := time.AfterFunc(30*time.Second, cancel)
		reply, err := a.socketCall(ctx, origin, kind, reader)
		deadline.Stop()
		if err != nil {
			c.Close(websocket.StatusInvalidFramePayloadData, "请求格式无效")
			return
		}
		if !socketWrite(ctx, c, reply) {
			return
		}
	}
}
func socketWrite(ctx context.Context, c *websocket.Conn, data any) bool {
	write, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	return wsjson.Write(write, c, data) == nil
}

func (a *API) socketCall(ctx context.Context, origin string, kind websocket.MessageType, reader io.Reader) (socketReply, error) {
	var meta socketRequest
	var body io.Reader
	var header []byte
	var err error
	method := "GET"
	if kind == websocket.MessageBinary {
		buffer := bufio.NewReaderSize(reader, socketHeaderLimit)
		header, err = buffer.ReadSlice('\n')
		body = buffer
		method = "PUT"
	} else {
		header, err = io.ReadAll(io.LimitReader(reader, socketHeaderLimit+1))
	}
	if err != nil || len(header) > socketHeaderLimit || json.Unmarshal(header, &meta) != nil || !jobID.MatchString(meta.ID) || !strings.HasPrefix(meta.Path, "/") {
		return socketReply{}, errors.New("无效请求头")
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+a.Host+"/v1"+meta.Path, body)
	if err != nil {
		return socketReply{}, err
	}
	for name, value := range meta.Headers {
		switch http.CanonicalHeaderKey(name) {
		case "Content-Type", "X-Printer", "X-Width-Mm", "X-Height-Mm", "X-Copies":
			req.Header.Set(name, value)
		}
	}
	status, data, err := a.dispatch(req, origin)
	// 参数被拒绝时也消耗该消息余下的数据，使后续查询仍可使用同一连接。
	if body != nil {
		if _, drainErr := io.Copy(io.Discard, body); drainErr != nil {
			return socketReply{}, drainErr
		}
	}
	if err != nil {
		problem := asProblem(err)
		status = problem.status
		data = map[string]string{"errorCode": problem.code, "message": problem.message}
	}
	return socketReply{meta.ID, status, data}, nil
}
