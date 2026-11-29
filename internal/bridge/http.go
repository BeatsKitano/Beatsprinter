// HTTP 接口只对本机开放。每个任务的来源取自浏览器 Origin，网页不能自行指定任务所有者。
package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/printing"
)

const ProtocolVersion = 1
const Address = "127.0.0.1:17861"

var jobID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,128}$")

type API struct {
	access          websiteAccess
	Store           *Store
	Worker          *Worker
	Host            string
	uploads         chan struct{}
	statuses        *printerFeed
	printers        *printerCache
	printerStates   *printerCache
	discoveryBudget originBudget
	submitBudget    originBudget
	slots           socketSlots
	socketContext   context.Context
	stopSockets     context.CancelFunc
	socketLifetime  sync.RWMutex
}

func NewAPI(s *Store, w *Worker, host string) *API {
	return NewAPIWithDiscovery(s, w, host, printing.Printers, printing.PrinterStatuses)
}

// NewAPIWithDiscovery 允许平台接入或无纸集成测试提供打印机列表与设备状态。
func NewAPIWithDiscovery(s *Store, w *Worker, host string, list, status func(context.Context) ([]printing.Printer, error)) *API {
	ctx, cancel := context.WithCancel(context.Background())
	printers := &printerCache{service: ctx, read: list}
	states := &printerCache{service: ctx, read: status}
	return &API{
		Store: s, Worker: w, Host: host,
		uploads:  make(chan struct{}, 4),
		printers: printers, printerStates: states,
		statuses:      newPrinterFeed(states.get, 5*time.Second),
		socketContext: ctx, stopSockets: cancel,
	}
}

// http.Server.Close 不负责升级后的连接；等待长连接退出后才能安全关闭任务库。
func (a *API) CloseSockets() {
	a.stopSockets()
	a.socketLifetime.Lock()
	a.socketLifetime.Unlock()
}
func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func asProblem(err error) *problem {
	var p *problem
	if !errors.As(err, &p) {
		p = &problem{"internal", "本地打印服务处理失败", 500}
	}
	return p
}
func writeError(w http.ResponseWriter, err error) {
	p := asProblem(err)
	respond(w, p.status, map[string]string{"errorCode": p.code, "message": p.message})
}

// 校验 HTTP/HTTPS 网页来源的格式，白名单和任务归属在通过格式校验后处理。
func validOrigin(origin string) bool {
	const maxOriginBytes = 2048 // 保证来源和任务号组成的持久化键有界。
	if len(origin) > maxOriginBytes {
		return false
	}
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.Scheme+"://"+u.Host == origin
}

// 先校验 Host 再处理跨域，避免任意域名解析到回环地址后获得访问权限。
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Host != a.Host || len(r.Header.Values("Origin")) != 1 || !validOrigin(origin) {
		writeError(w, issue("origin-denied", "只接受有效网站来源和本机服务地址", 403))
		return
	}
	if !a.access.allowed(origin) {
		writeError(w, siteDenied())
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Vary", "Origin")
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Methods", "GET, PUT, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Printer, X-Width-mm, X-Height-mm, X-Copies")
		w.Header().Set("Access-Control-Allow-Private-Network", "true")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/v1/ws" {
		a.serveSocket(w, r)
		return
	}
	code, data, err := a.dispatch(r, origin)
	if err != nil {
		writeError(w, err)
		return
	}
	respond(w, code, data)
}

// 两个协议复用同一套版本化操作、参数限制、并发上限和持久化幂等记录。
func (a *API) dispatch(r *http.Request, origin string) (int, any, error) {
	if r.Method == "GET" && r.URL.Path == "/v1/capabilities" {
		return 200, map[string]any{"protocol": ProtocolVersion, "transports": []string{"http", "ws"}, "formats": []string{"application/pdf", "image/svg+xml", "image/png"}, "maxBytes": printing.MaxBytes, "maxSheets": printing.MaxSheets}, nil
	}
	if r.Method == "GET" && r.URL.Path == "/v1/printers" {
		if !a.discoveryBudget.allow(origin, time.Now(), discoveryBurst, discoveryInterval) {
			return 0, nil, issue("rate-limited", "打印机查询较频繁，请稍后再试", 429)
		}
		cache := a.printers
		if r.URL.Query().Get("status") == "1" {
			cache = a.printerStates
		}
		printers, err := cache.get(r.Context())
		if err != nil {
			return 0, nil, issue("printers-unavailable", "无法读取系统队列", 503)
		}
		return 200, map[string]any{"printers": printers}, nil
	}
	id, ok := strings.CutPrefix(r.URL.Path, "/v1/jobs/")
	if !ok || !jobID.MatchString(id) {
		return 0, nil, issue("not-found", "无效的任务地址", 404)
	}
	if r.Method == "GET" {
		job, err := a.Store.status(origin, id)
		return 200, browserReceipt(job), err
	}
	if r.Method != "PUT" {
		return 0, nil, issue("method", "请用 PUT 提交任务", 405)
	}
	if a.Worker == nil || a.Worker.Err() != nil {
		return 0, nil, issue("queue-unavailable", "本地派单暂时暂停，请稍后查询或使用原任务号重试", http.StatusServiceUnavailable)
	}
	if !a.submitBudget.allow(origin, time.Now(), submitBurst, submitInterval) {
		return 0, nil, issue("rate-limited", "提交较频繁，请稍后使用原任务号重试", 429)
	}
	select {
	case a.uploads <- struct{}{}:
		defer func() { <-a.uploads }()
	default:
		return 0, nil, issue("busy", "正在接收其他任务", 429)
	}
	opt, err := options(r)
	if err != nil {
		return 0, nil, err
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, printing.MaxBytes+1))
	if err != nil || len(body) == 0 || len(body) > printing.MaxBytes {
		return 0, nil, issue("invalid-document", "文档为空、传输中断或超过大小上限", 400)
	}
	a.access.mu.RLock()
	defer a.access.mu.RUnlock()
	if !a.access.permits(origin) {
		return 0, nil, siteDenied()
	}
	job, err := a.Store.enqueue(origin, id, opt, body)
	if err != nil {
		var known *problem
		if !errors.As(err, &known) {
			// 空闲时首个入库事务也可能先遇到磁盘故障；保留客户端任务号供稍后重试。
			return 0, nil, issue("queue-unavailable", "无法保存任务，请稍后使用原任务号重试", http.StatusServiceUnavailable)
		}
		return 0, nil, err
	}
	a.Worker.Wake()
	return http.StatusAccepted, browserReceipt(job), nil
}

// 准备失败或提交结果未知时，路径及驱动诊断只保留在桌面任务详情内。
func browserReceipt(job Job) Job {
	job.AcceptedAt = time.Time{} // 重试接单时间仅在本机控制台展示。
	switch job.State {
	case failed:
		job.Detail = "打印准备失败，详情请查看助手中的任务记录"
	case uncertain:
		job.Detail = "打印结果待核对，请查看实际出纸和助手中的任务记录"
	}
	return job
}

func options(r *http.Request) (printing.Options, error) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	p, err := url.PathUnescape(r.Header.Get("X-Printer"))
	w, _ := strconv.ParseFloat(r.Header.Get("X-Width-mm"), 64)
	h, _ := strconv.ParseFloat(r.Header.Get("X-Height-mm"), 64)
	copies, _ := strconv.Atoi(r.Header.Get("X-Copies"))
	opt := printing.Options{Size: printing.Size{Width: w, Height: h}, Printer: p, Copies: copies, Type: mediaType}
	if err != nil || p == "" || len(p) > 512 || strings.ContainsAny(p, "\r\n\x00") || !opt.Size.Valid() || copies < 1 || copies > printing.MaxSheets {
		return opt, issue("invalid-options", "请检查打印队列、毫米尺寸和份数", 400)
	}
	switch mediaType {
	case "application/pdf", "image/svg+xml", "image/png":
		return opt, nil
	}
	return opt, issue("invalid-format", "支持 PDF、SVG 或 PNG", 415)
}

// 控制台按接单次序倒序显示，与本地历史保留顺序一致。
func (s *Store) Recent() ([]Job, error) {
	list, err := s.list()
	if err != nil {
		return nil, err
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Seq > list[j].Seq })
	out := []Job{}
	for _, r := range list[:min(len(list), maxRecentJobs)] {
		out = append(out, r.Job)
	}
	return out, nil
}
func Serve(listener net.Listener, handler http.Handler) *http.Server {
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 40 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 32 << 10}
	go server.Serve(listener)
	return server
}
