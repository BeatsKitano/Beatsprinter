//go:build darwin || linux

package printing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/OpenPrinting/goipp"
)

func TestCUPSCancelOnlyOwnedActiveJobs(t *testing.T) {
	const owner = "operator"
	const instance = "0123456789abcdef0123456789abcdef"
	stamp := time.Unix(1700000000, 950000000)
	scope := CancelScope{Instance: instance, Through: 2, Legacy: []LegacyJob{
		{Seq: 1, Printer: "Label", Receipt: "Label-7", Created: stamp, Updated: stamp.Add(time.Second)},
		{Seq: 1, Printer: "Label", Receipt: "Label-8", Created: stamp.Add(-time.Hour), Updated: stamp.Add(-time.Minute)},
	}}
	owned := SpoolTitle(instance, 1)
	group := func(id int, printer, title, who string, state int) goipp.Group {
		return goipp.Group{Tag: goipp.TagJobGroup, Attrs: goipp.Attributes{
			goipp.MakeAttr("job-id", goipp.TagInteger, goipp.Integer(id)),
			goipp.MakeAttr("job-state", goipp.TagEnum, goipp.Integer(state)),
			goipp.MakeAttr("job-name", goipp.TagName, goipp.String(title)),
			goipp.MakeAttr("job-originating-user-name", goipp.TagName, goipp.String(who)),
			goipp.MakeAttr("job-printer-uri", goipp.TagURI, goipp.String("ipp://cups.example/printers/"+printer)),
			goipp.MakeAttr("time-at-creation", goipp.TagInteger, goipp.Integer(stamp.Unix())),
		}}
	}
	var removed []string
	reads := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req goipp.Message
		if err := req.Decode(r.Body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		reply := goipp.NewResponse(req.Version, goipp.StatusOk, req.RequestID)
		attrs := make(map[string]string)
		for _, a := range req.Operation {
			attrs[a.Name] = a.Values.String()
		}
		if attrs["requesting-user-name"] != owner || !strings.HasSuffix(attrs["printer-uri"], r.URL.EscapedPath()) {
			t.Errorf("IPP 目标或用户名错误 %v", attrs)
		}
		switch goipp.Op(req.Code) {
		case goipp.OpGetJobs:
			if r.URL.Path != "/" || attrs["which-jobs"] != "not-completed" || attrs["my-jobs"] != "true" {
				t.Errorf("枚举范围 %v", attrs)
			}
			reads++
			if reads == 1 {
				reply.Groups = goipp.Groups{
					group(1, "Label", owned, owner, 3), group(2, "Office", SpoolTitle(instance, 2), owner, 6),
					group(3, "Office", SpoolTitle(instance, 3), owner, 3), group(4, "Office", owned, "coworker", 3),
					group(5, "Label", "ordinary.pdf", owner, 3), group(6, "Label", owned, owner, 9),
					group(7, "Label", "document.pdf", owner, 4), group(8, "Label", "document.pdf", owner, 5),
					group(9, "Label", "document.pdf", owner, 3), group(10, "Unlisted", owned, owner, 3),
					group(11, "Label", SpoolTitle(strings.Repeat("f", 32), 1), owner, 3),
				}
			}
		case goipp.OpCancelJob:
			removed = append(removed, r.URL.Path+"#"+attrs["job-id"])
			switch attrs["job-id"] {
			case "2":
				reply.Code = goipp.Code(goipp.StatusErrorNotPossible)
			case "7":
				reply.Code = goipp.Code(goipp.StatusErrorForbidden)
			}
		default:
			t.Errorf("非法操作 %s", goipp.Op(req.Code))
		}
		reply.Groups = append(goipp.Groups{{Tag: goipp.TagOperationGroup, Attrs: goipp.Attributes{
			goipp.MakeAttr("attributes-charset", goipp.TagCharset, goipp.String("utf-8")),
			goipp.MakeAttr("attributes-natural-language", goipp.TagLanguage, goipp.String("en")),
		}}}, reply.Groups...)
		w.Header().Set("Content-Type", goipp.ContentType)
		if err := reply.Encode(w); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	scheduler, err := newCUPSScheduler(server.Listener.Addr().String(), owner)
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.client.CloseIdleConnections()
	result, err := scheduler.cancelOwned(context.Background(), scope, []Printer{{ID: "Label"}, {ID: "Office"}})
	if err != nil || reads != 2 || result.Canceled != 1 || len(result.Problems) != 2 || !strings.Contains(result.Problems[0], "Label-7") || !reflect.DeepEqual(removed, []string{"/printers/Label#1", "/printers/Office#2", "/printers/Label#7"}) {
		t.Fatalf("撤销=%v 结果=%+v 枚举=%d err=%v", removed, result, reads, err)
	}
}

func TestCUPSLegacyReceiptRequiresExactJob(t *testing.T) {
	now := time.Now()
	job := cupsActiveJob{id: 13, printer: "Lab-1", title: "document.pdf", created: now}
	for _, tc := range []struct {
		receipt string
		want    bool
	}{
		{"request id is Lab-1-13 (1 file(s))", true},
		{"模板纸型 · 100% 请求id是Lab-1-13（1个文件）", true},
		{"要求ID為Lab-1-13（1個檔案）", true},
		{"request id is OtherLab-1-13 (1 file(s))", false},
		{"request id is Lab-1-130 (1 file(s))", false},
		{"request id is Lab-1-13 (1 file(s)) possibly", false},
		{"Lab-1-13", false},
	} {
		scope := CancelScope{Through: 1, Legacy: []LegacyJob{{Seq: 1, Printer: job.printer, Receipt: LegacySpoolReceipt(job.printer, tc.receipt), Created: now, Updated: now}}}
		if got, err := job.owned(scope); err != nil || got != tc.want {
			t.Errorf("%q got %t", tc.receipt, got)
		}
	}
}

func TestCUPSMissingOwnershipStopsCancellation(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var req goipp.Message
		if err := req.Decode(r.Body); err != nil || goipp.Op(req.Code) != goipp.OpGetJobs {
			t.Errorf("unexpected IPP request %s, %v", goipp.Op(req.Code), err)
		}
		reply := goipp.NewMessageWithGroups(req.Version, goipp.Code(goipp.StatusOk), req.RequestID, goipp.Groups{
			{Tag: goipp.TagOperationGroup, Attrs: goipp.Attributes{goipp.MakeAttr("attributes-charset", goipp.TagCharset, goipp.String("utf-8"))}},
			{Tag: goipp.TagJobGroup, Attrs: goipp.Attributes{goipp.MakeAttr("job-id", goipp.TagInteger, goipp.Integer(1))}},
		})
		if err := reply.Encode(w); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	scheduler, err := newCUPSScheduler(server.Listener.Addr().String(), "operator")
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.client.CloseIdleConnections()
	result, err := scheduler.cancelOwned(context.Background(), CancelScope{}, []Printer{{ID: "Office"}})
	if err == nil || result.Canceled != 0 || requests != 1 {
		t.Fatalf("requests=%d result=%+v err=%v", requests, result, err)
	}
}
