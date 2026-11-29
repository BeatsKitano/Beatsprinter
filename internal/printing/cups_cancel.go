//go:build darwin || linux

package printing

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/OpenPrinting/goipp"
)

// 两次操作均固定到 lp 所使用的调度器。Unix socket 支持系统的 PeerCred 身份验证。
type cupsScheduler struct {
	client                   *http.Client
	httpBase, ippBase, owner string
	unixSocket               bool
}

func newCUPSScheduler(server, owner string) (*cupsScheduler, error) {
	transport := &http.Transport{}
	socket := filepath.IsAbs(server)
	secure := false
	address := server
	if socket {
		address = "localhost:631"
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", server)
		}
	} else {
		host, port, err := net.SplitHostPort(server)
		if err != nil || host == "" || port == "" || strings.ContainsAny(host, "/@?#") {
			return nil, fmt.Errorf("无法识别 CUPS 调度器地址 %q", server)
		}
		secure = !strings.EqualFold(host, "localhost") && !net.ParseIP(host).IsLoopback()
	}
	suffix := ""
	if secure {
		suffix = "s"
	}
	client := &http.Client{Transport: transport, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	return &cupsScheduler{client: client, httpBase: "http" + suffix + "://" + address, ippBase: "ipp" + suffix + "://" + address, owner: owner, unixSocket: socket}, nil
}

func (s *cupsScheduler) call(ctx context.Context, op goipp.Op, resource string, attrs ...goipp.Attribute) (*goipp.Message, error) {
	msg := goipp.NewRequest(goipp.MakeVersion(1, 1), op, 1)
	msg.Operation = goipp.Attributes{
		goipp.MakeAttr("attributes-charset", goipp.TagCharset, goipp.String("utf-8")),
		goipp.MakeAttr("attributes-natural-language", goipp.TagLanguage, goipp.String("en")),
		goipp.MakeAttr("printer-uri", goipp.TagURI, goipp.String(s.ippBase+resource)),
		goipp.MakeAttr("requesting-user-name", goipp.TagName, goipp.String(s.owner)),
	}
	msg.Operation = append(msg.Operation, attrs...)
	body, err := msg.EncodeBytes()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.httpBase+resource, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", goipp.ContentType)
	if s.unixSocket {
		req.Header.Set("Authorization", "PeerCred "+s.owner)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("CUPS %s: %s", op, resp.Status)
	}
	var reply goipp.Message
	if err := reply.Decode(io.LimitReader(resp.Body, 8<<20)); err != nil {
		return nil, fmt.Errorf("CUPS %s: %w", op, err)
	}
	if len(reply.Operation) == 0 {
		return nil, fmt.Errorf("CUPS %s 回执缺少操作属性", op)
	}
	if reply.RequestID != msg.RequestID {
		return nil, fmt.Errorf("CUPS %s 回执序号不匹配", op)
	}
	return &reply, nil
}

type cupsActiveJob struct {
	id, state                       int
	printer, resource, owner, title string
	created                         time.Time
}

func (s *cupsScheduler) activeJobs(ctx context.Context) ([]cupsActiveJob, error) {
	names := []goipp.Value{}
	for _, name := range []string{"job-state", "job-name", "job-originating-user-name", "job-printer-uri", "date-time-at-creation", "time-at-creation"} {
		names = append(names, goipp.String(name))
	}
	reply, err := s.call(ctx, goipp.OpGetJobs, "/",
		goipp.MakeAttr("which-jobs", goipp.TagKeyword, goipp.String("not-completed")),
		goipp.MakeAttr("my-jobs", goipp.TagBoolean, goipp.Boolean(true)),
		goipp.MakeAttr("requested-attributes", goipp.TagKeyword, goipp.String("job-id"), names...))
	if err != nil {
		return nil, err
	}
	if reply.Code >= 0x100 {
		return nil, fmt.Errorf("CUPS Get-Jobs: %s", goipp.Status(reply.Code))
	}
	var jobs []cupsActiveJob
	for _, group := range reply.Groups {
		if group.Tag != goipp.TagJobGroup {
			continue
		}
		var j cupsActiveJob
		for _, a := range group.Attrs {
			if len(a.Values) != 1 {
				continue
			}
			v := a.Values[0].V
			switch a.Name {
			case "job-id", "job-state":
				n, ok := v.(goipp.Integer)
				if !ok {
					continue
				}
				if a.Name == "job-id" {
					j.id = int(n)
				} else {
					j.state = int(n)
				}
			case "job-name", "job-originating-user-name":
				var text string
				switch name := v.(type) {
				case goipp.String:
					text = string(name)
				case goipp.TextWithLang:
					text = name.Text
				}
				if a.Name == "job-name" {
					j.title = text
				} else {
					j.owner = text
				}
			case "date-time-at-creation":
				if dt, ok := v.(goipp.Time); ok {
					j.created = dt.Time
				}
			case "time-at-creation":
				if n, ok := v.(goipp.Integer); ok && j.created.IsZero() && n > 0 {
					j.created = time.Unix(int64(n), 0)
				}
			case "job-printer-uri":
				u, err := url.Parse(v.String())
				if err != nil {
					continue
				}
				parts := strings.Split(u.Path, "/")
				if len(parts) == 3 && parts[0] == "" && (parts[1] == "printers" || parts[1] == "classes") && parts[2] != "" {
					j.printer = parts[2]
					j.resource = "/" + parts[1] + "/" + url.PathEscape(j.printer)
				}
			}
		}
		if j.id <= 0 || j.state < 3 || j.state > 9 || j.owner == "" || j.title == "" || j.resource == "" {
			return nil, fmt.Errorf("CUPS 未返回完整作业属性，无法核对作业 %d 的归属", j.id)
		}
		jobs = append(jobs, j)
	}
	return jobs, nil
}

// LegacySpoolReceipt 只从成功的单文件 lp 回执提取系统作业号。macOS 设置 LC_ALL=C 后仍可能返回中文。
func LegacySpoolReceipt(printer, detail string) string {
	if printer == "" {
		return ""
	}
	for _, form := range []struct{ prefix, suffix string }{
		{"request id is ", " (1 file(s))"},
		{"请求id是", "（1个文件）"},
		{"要求ID為", "（1個檔案）"},
	} {
		text, ok := strings.CutSuffix(strings.TrimSpace(detail), form.suffix)
		if !ok {
			continue
		}
		before, number, ok := strings.Cut(text, form.prefix+printer+"-")
		if !ok || (before != "" && !strings.HasSuffix(before, " ")) {
			continue
		}
		id, err := strconv.ParseInt(number, 10, 32)
		if err == nil && id > 0 && strconv.FormatInt(id, 10) == number {
			return printer + "-" + number
		}
	}
	return ""
}

// 旧版 lp 的 job-name 是文件名。通用文件名必须与本地回执中的完整队列/作业号及提交时间同时吻合。
// CUPS 时间精确到秒，旧回执包含纳秒。
func (j cupsActiveJob) owned(scope CancelScope) (bool, error) {
	if scope.OwnsTitle(j.title) {
		return true, nil
	}
	if j.title != "document.pdf" {
		return false, nil
	}
	id := j.printer + "-" + strconv.Itoa(j.id)
	for _, old := range scope.Legacy {
		if old.Seq == 0 || old.Seq > scope.Through || old.Printer != j.printer || old.Receipt != id {
			continue
		}
		if j.created.IsZero() || old.Created.IsZero() || old.Updated.IsZero() {
			return false, fmt.Errorf("%s：缺少核对旧版作业所需的时间", id)
		}
		if j.created.Unix() >= old.Created.Unix() && j.created.Unix() <= old.Updated.Unix() {
			return true, nil
		}
	}
	return false, nil
}

func cancelSystemJobs(ctx context.Context, scope CancelScope) (CancelResult, error) {
	server, err := cups(ctx, "lpstat", "-H")
	if err != nil {
		return CancelResult{}, err
	}
	owner, err := user.Current()
	if err != nil {
		return CancelResult{}, err
	}
	s, err := newCUPSScheduler(server, owner.Username)
	if err != nil {
		return CancelResult{}, err
	}
	defer s.client.CloseIdleConnections()
	printers, err := printerList(ctx, false)
	if err != nil {
		return CancelResult{}, err
	}
	return s.cancelOwned(ctx, scope, printers)
}

func (s *cupsScheduler) cancelOwned(ctx context.Context, scope CancelScope, printers []Printer) (CancelResult, error) {
	var result CancelResult
	queues := make(map[string]bool, len(printers))
	for _, p := range printers {
		queues[strings.ToLower(p.ID)] = true
	}
	jobs, err := s.activeJobs(ctx)
	if err != nil {
		return result, err
	}
	recheck := make(map[int]string)
	for _, j := range jobs {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if j.owner != s.owner || j.state > 6 {
			continue
		}
		owned, err := j.owned(scope)
		if err != nil {
			result.Problems = append(result.Problems, err.Error())
		}
		if !owned {
			continue
		}
		if !queues[strings.ToLower(j.printer)] {
			result.Problems = append(result.Problems, fmt.Sprintf("%s-%d：队列在本机不可用", j.printer, j.id))
			continue
		}
		reply, err := s.call(ctx, goipp.OpCancelJob, j.resource, goipp.MakeAttr("job-id", goipp.TagInteger, goipp.Integer(j.id)))
		switch {
		case err != nil:
			result.Problems = append(result.Problems, fmt.Sprintf("%s-%d：%v", j.printer, j.id, err))
		case reply.Code < 0x100:
			result.Canceled++
		case goipp.Status(reply.Code) == goipp.StatusErrorNotFound || goipp.Status(reply.Code) == goipp.StatusErrorGone:
			// 作业可能在读取队列后已结束。
		case goipp.Status(reply.Code) == goipp.StatusErrorNotPossible:
			recheck[j.id] = j.printer
		default:
			result.Problems = append(result.Problems, fmt.Sprintf("%s-%d：%s", j.printer, j.id, goipp.Status(reply.Code)))
		}
	}
	if len(recheck) > 0 {
		active, err := s.activeJobs(ctx)
		if err != nil {
			return result, err
		}
		for _, j := range active {
			if printer, ok := recheck[j.id]; ok && j.printer == printer && j.owner == s.owner && j.state <= 6 {
				result.Problems = append(result.Problems, fmt.Sprintf("%s-%d：系统仍在处理，暂时无法撤销", j.printer, j.id))
			}
		}
	}
	return result, ctx.Err()
}
