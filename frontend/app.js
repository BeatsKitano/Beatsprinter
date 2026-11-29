import { Call, Events } from "/wails/runtime.js";
import { watchPrinterStatus } from "./printer-status.js";
const el = (id) => document.getElementById(id);
// 版本来自本机安装包，联网检查更新失败时也能显示。
const showVersion = info => { el("brand-version").textContent = "v" + info.version; };
Call.ByName("main.Desktop.Settings").then(showVersion).catch(() => {});
const labels = {
  queued: "已接单",
  preparing: "准备页面",
  submitting: "正在提交",
  submitted: "已提交系统",
  failed: "提交前失败",
  uncertain: "请核对出纸",
};
// 接单提示由持久化事件触发。轮询回执、幂等重试和启动时读取历史均不会启动动画。
const indicator = el("indicator");
const address = el("address");
const activityDurationMs = 2600;
let activityTimer;
let receiving = false;
let serviceLabel = "正在连接";
Events.On("job:received", () => {
  clearTimeout(activityTimer);
  receiving = true;
  indicator.classList.add("receiving");
  address.textContent = "收到打印任务";
  activityTimer = setTimeout(() => {
    receiving = false;
    indicator.classList.remove("receiving");
    address.textContent = serviceLabel;
  }, activityDurationMs);
});
function reportError(error) {
  el("error").hidden = false;
  el("error").textContent = String(error?.message || error);
}
function node(tag, text, cls) {
  const n = document.createElement(tag);
  n.textContent = text;
  if (cls) n.className = cls;
  return n;
}

// 动态按钮与静态标题使用同一组本地图标；可访问名称由按钮文字提供。
function icon(name) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  const use = document.createElementNS(ns, "use");
  svg.setAttribute("class", "icon");
  svg.setAttribute("aria-hidden", "true");
  use.setAttribute("href", "./icons.svg#" + name);
  svg.append(use);
  return svg;
}

const clock = new Intl.DateTimeFormat("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false });
const previewJobCount = 5;
let recentJobs = [];
let expanded = false;
const moreJobs = el("more-jobs");

// 展开状态独立于后台刷新；收到新任务时仍按用户当前选择展示。
function renderJobs() {
  if (recentJobs.length <= previewJobCount) expanded = false;
  moreJobs.hidden = recentJobs.length <= previewJobCount;
  el("more-label").textContent = expanded ? "收起" : "更多";
  moreJobs.setAttribute("aria-expanded", String(expanded));
  const visible = expanded ? recentJobs : recentJobs.slice(0, previewJobCount);
  const list = el("jobs");
  // 后台轮询会更新状态；按「来源 + 任务号」恢复展开项和键盘焦点。
  const openKeys = new Set(Array.from(list.querySelectorAll("details[open]"), row => row.dataset.key));
  const focusKey = document.activeElement.closest("#jobs summary")?.parentElement.dataset.key;
  let restoreFocus;
  const jobs = visible.map((job) => {
    const row = node("details", "", "item");
    row.dataset.key = JSON.stringify([job.origin, job.id]);
    row.open = openKeys.has(row.dataset.key);
    const summary = node("summary", "");
    const name = node("strong", job.printer);
    name.title = job.printer;
    const time = node("time", "");
    const created = new Date(job.created);
    if (Number.isFinite(created.getTime())) {
      time.textContent = clock.format(created);
      time.dateTime = job.created;
      time.title = created.toLocaleString();
    }
    const status = node("span", labels[job.state] || job.state, "status");
    status.dataset.state = job.state;
    summary.append(icon("down"), name, time, status);
    if (row.dataset.key === focusKey) restoreFocus = summary;
    const info = node("div", "", "job-detail");
    info.append(node("div", job.origin + " · " + job.id));
    if (job.detail) info.append(node("div", job.detail));
    row.append(summary, info);
    return row;
  });
  el("empty").hidden = jobs.length > 0;
  list.replaceChildren(...jobs);
  restoreFocus?.focus({ preventScroll: true });
}
moreJobs.onclick = () => {
  expanded = !expanded;
  renderJobs();
};

// 队列名称、来源和错误信息均作为纯文本显示。刷新时只更新变化的记录，避免打断键盘操作。
let previous = "";
async function refresh() {
  try {
    const state = await Call.ByName("main.Desktop.State");
    const snapshot = JSON.stringify(state);
    indicator.classList.toggle("online", !state.queueError);
    indicator.classList.toggle("degraded", Boolean(state.queueError));
    serviceLabel = state.queueError ? "队列异常" : "系统正常";
    if (!receiving || state.queueError) address.textContent = serviceLabel;
    const queueLabel = state.queueError || "运行中";
    if (!el("settings-page").hidden) el("settings-queue").textContent = queueLabel;
    el("address").title = state.address;
    if (previous === snapshot) return;
    previous = snapshot;
    if (state.queueError) reportError(state.queueError);
    else el("error").hidden = true;
    if (state.jobs) recentJobs = state.jobs;
    else if (!state.queueError) recentJobs = [];
    renderJobs();
  } catch (error) {
    previous = "";
    clearTimeout(activityTimer);
    receiving = false;
    indicator.className = "";
    serviceLabel = "服务未连接";
    address.textContent = serviceLabel;
    reportError(error);
  }
}
// 每一行固定绑定自己的队列 ID。刷新和提交期间锁定相应操作，防止选错队列或重复接单。
const refreshButton = el("refresh-printers");
const receipt = el("test-receipt");
let indicators = new Map();
const refreshConnections = watchPrinterStatus(
  () => Call.ByName("main.Desktop.PrinterStatuses"),
  statuses => {
    for (const [id, indicator] of indicators) {
      const printer = statuses.get(id);
      indicator.textContent = printer?.statusLabel || "未知";
      indicator.dataset.state = printer?.status || "unknown";
    }
  },
  () => indicators.size > 0 && !home.hidden,
);
async function loadPrinters() {
  refreshButton.disabled = true;
  const list = el("printers");
  const notice = el("printer-notice");
  el("printer-count").textContent = "";
  notice.textContent = "正在查找打印机…";
  try {
    const printers = await Call.ByName("main.Desktop.Printers");
    indicators = new Map();
    const rows = printers.map(({ id, name }, index) => {
      const row = node("li", "", "printer-row");
      const button = node("button", "打印测试页");
      button.prepend(icon("printer"));
      button.type = "button";
      button.title = "一页四语测试：5、7.5、10.5 pt，含 20 mm 标尺";
      button.setAttribute("aria-label", "向 " + name + " 打印测试页");
      button.onclick = async (event) => {
        if (button.disabled || event.detail > 1) return;
        button.disabled = true;
        try {
          const job = await Call.ByName("main.Desktop.PrintTestPage", id);
          receipt.textContent = "已接收测试页，目标打印机为 " + job.printer + "。";
          await refresh();
        } catch (error) {
          receipt.textContent = String(error?.message || error);
        } finally {
          button.disabled = false;
        }
      };
      const connection = node("span", "未知", "printer-state");
      indicators.set(id, connection);
      row.append(node("span", String(index + 1), "printer-number"), node("span", name), connection, button);
      return row;
    });
    list.replaceChildren(...rows);
    el("printer-count").textContent = rows.length ? rows.length + " 台" : "";
    refreshConnections();
    notice.textContent = rows.length
      ? ""
      : "未发现打印机。请先在系统中添加打印机，然后刷新列表。";
  } catch (error) {
    indicators.clear();
    list.replaceChildren();
    notice.textContent = "读取打印机失败：" + String(error?.message || error);
  } finally {
    refreshButton.disabled = false;
  }
}
// 设置使用独立查询。端口占用或数据库启动失败时也可以看到地址、版本和错误原因。
const settings = el("settings-page");
const home = el("home-page");
const settingsButton = el("settings-button");
const backButton = el("back-home");
let homeScroll = 0;

// 两个页面保留各自的 DOM；返回时恢复列表的滚动位置、展开项和键盘焦点。
function goHome() {
  settings.hidden = true;
  home.hidden = false;
  refreshConnections();
  settingsButton.hidden = false;
  window.scrollTo(0, homeScroll);
  settingsButton.focus({ preventScroll: true });
}
backButton.onclick = goHome;
document.addEventListener("keydown", (event) => {
  if (event.key === "Escape" && !settings.hidden) goHome();
});
const openDemo = el("open-demo");
function showQueueBackup(path) {
  el("queue-backup").hidden = !path;
  el("queue-backup").textContent = path ? "原队列已备份至 " + path + "。请从托盘退出并重新打开助手。" : "";
}
el("backup-queue").onclick = async () => {
  const button = el("backup-queue");
  button.disabled = true;
  try {
    showQueueBackup(await Call.ByName("main.Desktop.BackupDamagedQueue"));
    el("queue-recovery").hidden = true;
  } catch (error) {
    el("settings-error").textContent = String(error?.message || error);
  } finally {
    button.disabled = false;
  }
};
settingsButton.onclick = async () => {
  homeScroll = window.scrollY;
  home.hidden = true;
  settingsButton.hidden = true;
  settings.hidden = false;
  window.scrollTo(0, 0);
  backButton.focus({ preventScroll: true });
  openDemo.disabled = true;
  el("integration-download").disabled = true;
  el("settings-error").textContent = "";
  try {
    const info = await Call.ByName("main.Desktop.Settings");
    showVersion(info);
    el("integration-download").disabled = !info.demoURL;
    el("settings-api").textContent = [info.apiOnline ? "运行中" : "未启动", info.apiBase, info.apiError].filter(Boolean).join(" · ");
    el("settings-ws").textContent = info.webSocketURL;
    el("settings-queue").textContent = info.queueError || info.apiError || "运行中";
    el("settings-db").textContent = info.queuePath || "未打开";
    el("queue-recovery").hidden = !info.canRecoverQueue;
    el("queue-recovery").open = false;
    showQueueBackup(info.queueBackup);
    el("settings-demo").textContent = info.demoURL ? "运行中 · " + info.demoURL : "未启动 · " + (info.demoError || info.apiError || "打印服务尚未就绪");
    openDemo.disabled = !info.demoURL || !info.apiOnline;
    el("settings-backend").textContent = info.backend;
    el("settings-webview").textContent = info.webView;
    el("settings-components").textContent = info.components.join(" · ");
    el("settings-version").textContent = "Beatsprinter " + info.version + " · " + info.platform + " · API v" + info.protocol;
  } catch (error) {
    el("settings-error").textContent = String(error?.message || error);
  }
};
// 按框架展示下载包里的同一份源码，切换时忽略旧请求，避免标题与代码错位。
const integrationKind = el("integration-kind");
const integrationSteps = {
  ts: "把下载包放入 TypeScript 项目的源码目录，保留相对路径。表单中放入名为 printer、print、lookup、receipt 的选择框、提交按钮、普通按钮、输出框，调用 connectPrintForm(form)。页面卸载时调用返回的清理函数。",
  react: "将下载包放入 React 项目的源码目录，在页面导入 integration/ReactPrint.tsx 并渲染 <ReactPrint />。组件在 useEffect 中绑定打印机，并在卸载时停止刷新。打印和回执逻辑见 TypeScript 示例。",
  vue: "将下载包放入 Vue 3 项目的源码目录，在页面导入 integration/VuePrint.vue 并渲染 <VuePrint />。组件在 onMounted 中连接，在 onUnmounted 中释放。打印和回执逻辑见 TypeScript 示例。",
  js: "将下载包部署到网站目录，通过 HTTP(S) 打开 index.html。demo.js 展示选择打印机、设置张数、提交和查询回执的完整流程，无需编译。",
};
async function displayIntegration() {
  const kind = integrationKind.value;
  const sampleHint = kind === "js" ? "" : " 将 testpage.pdf 放在网站 public 目录，默认地址 /testpage.pdf，也可指定 sampleURL。";
  el("integration-instructions").textContent = integrationSteps[kind] + sampleHint;
  const source = el("integration-source");
  source.textContent = "";
  if (!el("integration-details").open) return;
  try {
    const code = await Call.ByName("main.Desktop.IntegrationExample", kind);
    if (kind === integrationKind.value) source.textContent = code;
  } catch (error) {
    if (kind === integrationKind.value) source.textContent = String(error?.message || error);
  }
}
integrationKind.onchange = displayIntegration;
el("integration-details").ontoggle = displayIntegration;
displayIntegration();
el("integration-download").onclick = async () => {
  el("integration-error").textContent = "";
  try {
    await Call.ByName("main.Desktop.OpenIntegrationKit");
  } catch (error) {
    el("integration-error").textContent = String(error?.message || error);
  }
};
openDemo.onclick = async () => {
  try {
    await Call.ByName("main.Desktop.OpenWebDemo");
  } catch (error) {
    el("settings-error").textContent = String(error?.message || error);
  }
};
// 启动与手动检查共用入口。检查期间禁用按钮，网络等待与打印状态刷新独立。
const checkButton = el("check-update");
const updateResult = el("update-result");
async function checkUpdate() {
  if (checkButton.disabled) return;
  checkButton.disabled = true;
  updateResult.textContent = "正在检查更新…";
  try {
    const result = await Call.ByName("main.Desktop.CheckForUpdate");
    el("update-badge").hidden = !result.available;
    el("open-release").hidden = !result.available;
    if (result.available) {
      updateResult.textContent = "发现新版本 " + result.latest + "，当前为 " + result.current + "。";
    } else if (result.current === result.latest) {
      updateResult.textContent = "已是最新正式版 " + result.current + "。";
    } else {
      updateResult.textContent = "当前版本 " + result.current + " 高于当前发布版本 " + result.latest + "。";
    }
  } catch (error) {
    updateResult.textContent = String(error?.message || error);
  } finally {
    checkButton.disabled = false;
  }
}
checkButton.onclick = checkUpdate;
el("open-release").onclick = async () => {
  try {
    await Call.ByName("main.Desktop.OpenLatestRelease");
  } catch (error) {
    updateResult.textContent = String(error?.message || error);
  }
};
checkUpdate();
refreshButton.onclick = loadPrinters;
loadPrinters();
await refresh();
// 窗口收起后由 Go 调度器继续打印，界面恢复可见时立即读取最新回执。
function refreshIfVisible() {
  if (!document.hidden) refresh();
}
document.addEventListener("visibilitychange", refreshIfVisible);
setInterval(refreshIfVisible, 1500);
