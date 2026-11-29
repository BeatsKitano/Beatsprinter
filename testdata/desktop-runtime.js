// 用确定的桌面回执替代原生调用。浏览器测试只访问本测试服务器，任何点击均不会产生实体打印。
const devices = [
  { id: "office", name: "办公室激光打印机", status: "online", statusLabel: "在线" },
  { id: "warehouse", name: "仓库标签打印机", status: "offline", statusLabel: "离线" },
  { id: "shared", name: "前台共享打印机", status: "unknown", statusLabel: "未知" },
];
const now = new Date();
now.setHours(13, 15, 0, 0);
function makeJob(printer, id, minutesAgo) {
  const created = new Date(now.getTime() - minutesAgo * 60_000).toISOString();
  return { printer, id, origin: "本机测试页", state: "submitted", created, updated: created, detail: "系统已接收本机测试页" };
}
const jobs = [
  makeJob("warehouse", "other-printer", 0),
  ...Array.from({ length: 12 }, (_, i) => makeJob("office", "office-job-" + String(i + 1).padStart(2, "0"), i + 1)),
];
const listeners = new Map();
export const Events = { On(name, fn) { listeners.set(name, fn); } };
window.desktopFixture = {
  submissions: [],
  receive(printers) { listeners.get("job:received")?.({ data: { printers } }); },
};
let demoURL = "";
let websiteRules = {enabled:false, domains:[]};
export const Call = {
  async ByName(name, arg, paper, copies) {
    switch (name) {
      case "main.Desktop.Printers":
      case "main.Desktop.PrinterStatuses": return devices;
      case "main.Desktop.PreviewClearJobs": return {through:"preview-1",pending:0,history:jobs.length,submitting:0};
      case "main.Desktop.ClearJobs":
        if (arg !== "preview-1") throw Error("清空操作缺少预览令牌");
        return {local:{pending:0,history:jobs.splice(0).length,submitting:0},system:{canceled:2,problems:[]}};
      case "main.Desktop.State": return { jobs, address: "127.0.0.1:17861" };
      case "main.Desktop.PrintTestPage":
        window.desktopFixture.submissions.push([arg, paper, copies]);
        await window.desktopFixture.acceptanceGate;
        return makeJob(arg, "test-page-" + arg, 0);
      case "main.Desktop.SaveWebsiteRules": websiteRules = {enabled:arg.enabled, domains:arg.domains.filter(Boolean)}; return websiteRules;
      case "main.Desktop.MemoryUsage": return {current: 72 * 1024 * 1024, peak: 98 * 1024 * 1024};
      case "main.Desktop.OpenIntegrationKit": return;
      case "main.Desktop.OpenWebDemo": demoURL = "http://127.0.0.1:17862/"; return;
      case "main.Desktop.StopWebDemo": demoURL = ""; return;
      case "main.Desktop.Settings":
        return {
          websiteRules, version: "0.1.28", platform: "darwin / arm64", protocol: 1,
          apiOnline: true, apiBase: "http://127.0.0.1:17861/v1", webSocketURL: "ws://127.0.0.1:17861/v1/ws",
          demoURL, queuePath: "~/Library/Application Support/Beatsprinter/queue.db",
          backend: "CUPS", webView: "系统 WebKit", components: ["Go 1.27.4", "Wails 3.1.0"],
        };
      case "main.Desktop.CheckForUpdate": return { current: "0.1.28", latest: "0.1.28" };
      default: throw Error("测试未定义此桌面调用：" + name);
    }
  },
};
