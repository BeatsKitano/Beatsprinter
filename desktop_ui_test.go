package main

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// 打开实际内嵌的桌面前端；只替换原生运行时，不连接打印服务。覆盖批量操作、
// 按设备隔离的接单反馈与回执，以及浏览器键盘操作和不同宽度下的设置导航。
func TestDesktopPrinterWorkspace(t *testing.T) {
	if os.Getenv("BEATSPRINTER_DEMO_TEST") != "1" {
		t.Skip("设置 BEATSPRINTER_DEMO_TEST=1 运行桌面浏览器验收")
	}
	assets, err := fs.Sub(files, "frontend")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(assets))
	mux.HandleFunc("/wails/runtime.js", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "testdata/desktop-runtime.js")
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	tab, closeTab := chromedp.NewContext(context.Background())
	defer closeTab()
	ctx, cancel := context.WithTimeout(tab, 45*time.Second)
	defer cancel()
	click := func(selector string) {
		t.Helper()
		if _, err := chromedp.Run(ctx, chromedp.Click(selector)); err != nil {
			t.Fatalf("点击 %s：%v", selector, err)
		}
	}
	expect := func(expression string) {
		t.Helper()
		if _, err := chromedp.Run(ctx, chromedp.Poll[bool](expression, chromedp.WithPollingTimeout(4*time.Second))); err != nil {
			t.Fatalf("界面断言失败：%s：%v", expression, err)
		}
	}
	for _, size := range []struct {
		width int64
		theme string
	}{{900, "light"}, {400, "dark"}} {
		if _, err := chromedp.Run(ctx, chromedp.EmulateViewport(size.width, 600)); err != nil {
			t.Fatal(err)
		}
		if _, err := chromedp.Run(ctx, chromedp.Navigate(server.URL)); err != nil {
			t.Fatal(err)
		}
		expect("document.querySelectorAll('#printers tr').length === 3 && document.querySelector('#print-selected').disabled")
		click("#theme-switch input[value=" + size.theme + "] + span")
		expect("document.documentElement.dataset.appearance === '" + size.theme + "'")
		click("#printers tr:first-child input")
		click("#printers tr:nth-child(2) input")
		expect("document.querySelector('#test-options').hidden")
		click("#print-selected")
		expect("document.querySelector('#test-size').checkVisibility() && document.querySelector('#test-copies').checkVisibility() && document.activeElement.id === 'test-size' && window.desktopFixture.submissions.length === 0")
		expect("document.querySelector('#test-size').value === '60x40' && document.querySelector('#test-copies').value === '1'")
		if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => {
			const copies = document.querySelector('#test-copies');
			for (const invalid of ['', '0', '1.5', '101']) {
				copies.value = invalid;
				document.querySelector('#test-confirm').click();
				if (window.desktopFixture.submissions.length) return false;
			}
			return true;
		})()`)); err != nil {
			t.Fatal(err)
		}
		expect("window.desktopFixture.submissions.length === 0")
		if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`document.querySelector('#test-size').value = '80x100'; document.querySelector('#test-copies').value = '3'; document.querySelector('#test-copies').dispatchEvent(new Event('input')); true`)); err != nil {
			t.Fatal(err)
		}
		expect("document.querySelector('#test-confirm').textContent.includes('共 6 张')")
		click("#test-confirm")
		expect("JSON.stringify(window.desktopFixture.submissions) === JSON.stringify([['office','80x100',3],['warehouse','80x100',3]]) && document.querySelector('#test-receipt').textContent.includes('共 6 张')")
		// 第一笔仍在等待 Wails 回执时连点三次；数字变化按当时的选择快照。
		if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => {
			const fixture = window.desktopFixture;
			fixture.acceptanceGate = new Promise(resolve => fixture.release = resolve);
			const button = document.querySelector('#test-confirm');
			for (const n of [1, 2, 3]) {
				document.querySelector('#test-copies').value = String(n);
				button.dispatchEvent(new MouseEvent('click', {detail:n}));
			}
			return true;
		})()`)); err != nil {
			t.Fatal(err)
		}
		expect("window.desktopFixture.submissions.length === 4 && !document.querySelector('#test-confirm').disabled")
		if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool]("window.desktopFixture.release(); true")); err != nil {
			t.Fatal(err)
		}
		expect("JSON.stringify(window.desktopFixture.submissions.slice(2).map(args=>args[2])) === '[1,1,2,2,3,3]'")
		// 无论任务来自桌面还是网页，都通过同一个 Wails 事件点亮对应打印机。
		if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool]("window.desktopFixture.receive(['warehouse']); true")); err != nil {
			t.Fatal(err)
		}
		expect("document.querySelectorAll('#printers tr.row-arrival').length === 1 && document.querySelector('#printers tr.row-arrival').textContent.includes('仓库标签打印机')")
		click("#printers tr:first-child .history-link")
		expect("document.querySelector('#history-dialog').open && document.querySelectorAll('#jobs details').length === 10")
		expect("document.querySelector('#history-dialog').getBoundingClientRect().top === 0 && document.querySelector('#history-close').textContent === '完成'")
		expect("['office-job-01','office-job-10'].every(id => document.querySelector('#jobs').textContent.includes(id)) && !['other-printer','office-job-11'].some(id => document.querySelector('#jobs').textContent.includes(id))")
		expect("document.activeElement.id === 'history-close' && document.querySelector('#history-count').textContent.includes('10')")
		click("#jobs details:first-child summary")
		expect("document.querySelector('#jobs details').open && document.querySelector('#jobs .job-id').getClientRects().length > 0")
		// 压缩可用高度后滚动记录，底部“完成”始终留在可视区域。
		if _, err := chromedp.Run(ctx, chromedp.EmulateViewport(size.width, 340)); err != nil {
			t.Fatal(err)
		}
		click("#jobs details:last-child summary")
		expect("document.querySelector('#jobs').scrollTop > 0 && document.querySelector('#jobs details:last-child').open && document.querySelector('#history-close').getBoundingClientRect().bottom <= window.innerHeight")
		if _, err := chromedp.Run(ctx, chromedp.KeyEvent(kb.Escape)); err != nil {
			t.Fatal(err)
		}
		expect("!document.querySelector('#history-dialog').open && document.activeElement === document.querySelector('#printers .history-link')")
		if _, err := chromedp.Run(ctx, chromedp.EmulateViewport(size.width, 600)); err != nil {
			t.Fatal(err)
		}
		click("#printers tr:nth-child(3) .history-link")
		expect("document.querySelector('#history-dialog').open && document.querySelector('#history-dialog').getBoundingClientRect().top === 0 && !document.querySelector('#history-empty').hidden && !document.querySelector('#jobs details')")
		click("#history-close")
		expect("!document.querySelector('#history-dialog').open && document.activeElement === document.querySelector('#printers tr:nth-child(3) .history-link')")
		click("#printers tr:nth-child(3) .history-link")
		expect("document.querySelector('#history-dialog').getBoundingClientRect().top === 0")
		if _, err := chromedp.Run(ctx, chromedp.MouseClickXY(2, 2)); err != nil {
			t.Fatal(err)
		}
		expect("!document.querySelector('#history-dialog').open && document.activeElement === document.querySelector('#printers tr:nth-child(3) .history-link')")
		expect("!document.querySelector('#printer-actions').open && !document.querySelector('#clear-tasks').checkVisibility()")
		click("#printer-more")
		expect("document.querySelector('#printer-actions').open && document.querySelector('#clear-tasks').innerText.includes('清空任务')")
		if _, err := chromedp.Run(ctx, chromedp.KeyEvent(kb.Escape)); err != nil {
			t.Fatal(err)
		}
		expect("!document.querySelector('#printer-actions').open && document.activeElement.id === 'printer-more'")
		for _, key := range []string{kb.Enter, kb.Tab} {
			if _, err := chromedp.Run(ctx, chromedp.KeyEvent(key)); err != nil {
				t.Fatal(err)
			}
		}
		expect("document.querySelector('#printer-actions').open && document.activeElement.id === 'clear-tasks'")
		click("#printer-title")
		expect("!document.querySelector('#printer-actions').open")
		click("#printer-more")
		click("#clear-tasks")
		expect("document.querySelector('#clear-dialog').open && document.activeElement.id === 'clear-dismiss'")
		click("#clear-dismiss")
		expect("!document.querySelector('#clear-dialog').open && document.activeElement.id === 'printer-more' && !document.querySelector('#printers .history-link').textContent.includes('暂无记录')")
		click("#printer-more")
		click("#clear-tasks")
		expect("document.querySelector('#clear-dialog').open && !document.querySelector('#clear-confirm').disabled")
		click("#clear-confirm")
		expect("!document.querySelector('#clear-dialog').open && document.activeElement.id === 'printer-more' && document.querySelector('#clear-result').textContent.includes('移除 13 条记录') && [...document.querySelectorAll('.history-link')].every(b => b.textContent === '暂无记录')")

		for _, name := range []string{"services", "websites", "integration", "dependencies", "updates"} {
			click("[data-view=" + name + "]")
			expect("Array.from(document.querySelectorAll('[data-settings-pane]')).filter(p => p.getClientRects().length).map(p => p.dataset.settingsPane).join(',') === '" + name + "'")
		}
		// 日常打印和下载接入包均应在测试服务停止时可用。
		click("[data-view=integration]")
		expect("document.querySelectorAll('.integration-steps li').length === 3 && document.querySelector('#pane-integration .settings-content').lastElementChild.contains(document.querySelector('#integration-download'))")
		click("#integration-download")
		click("[data-view=services]")
		expect("document.querySelector('#settings-memory').textContent === '当前 72.0 MiB　峰值 98.0 MiB' && document.querySelector('#settings-demo').textContent === '未运行' && !document.querySelector('#open-demo').disabled")
		click("#open-demo")
		expect("document.querySelector('#settings-demo').textContent.includes(':17862') && !document.querySelector('#stop-demo').hidden")
		click("#stop-demo")
		expect("document.querySelector('#settings-demo').textContent === '未运行' && document.querySelector('#settings-api').textContent.includes('运行中')")
		click("[data-view=websites]")
		expect("!document.querySelector('#website-fields').disabled && document.querySelector('#website-current').textContent === '当前：所有网站可打印'")
		click("#website-enabled")
		if _, err := chromedp.Run(ctx, chromedp.SendKeys("#website-domains", "erp.example.com")); err != nil {
			t.Fatal(err)
		}
		// 切换页面保留草稿，当前权限仅跟随后端已生效的规则。
		click("[data-view=integration]")
		click("[data-view=websites]")
		expect("document.querySelector('#website-enabled').checked && document.querySelector('#website-domains').value === 'erp.example.com' && document.querySelector('#website-current').textContent === '当前：所有网站可打印'")
		click("#website-form button")
		expect("document.querySelector('#website-current').textContent === '当前：仅允许 1 个域名' && document.querySelector('#website-result').textContent.includes('已保存')")
		click("#website-enabled")
		expect("document.querySelector('#website-current').textContent === '当前：仅允许 1 个域名'")
		click("#website-form button")
		expect("document.querySelector('#website-current').textContent === '当前：所有网站可打印'")
		click("[data-view=printers]")
		expect("document.documentElement.scrollWidth <= window.innerWidth && document.querySelector('#printers').getClientRects().length > 0")
	}
}
