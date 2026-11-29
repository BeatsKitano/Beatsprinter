import { Call, Events } from "/wails/runtime.js";
import { setupClearTasks } from "./clear-tasks.js";
import { setupPrinterTable } from "./printer-table.js";
const el = (id) => document.getElementById(id);
// 版本来自本机安装包，联网检查更新失败时也能显示。
const showVersion = info => { el("brand-version").textContent = "v" + info.version; };
Call.ByName("main.Desktop.Settings").then(showVersion).catch(() => {});
// 接单提示由持久化事件触发。轮询回执、幂等重试和启动时读取历史均不会启动动画。
const indicator = el("indicator");
const address = el("address");
const activityDurationMs = 2600;
let activityTimer;
let receiving = false;
let serviceLabel = "正在连接";
function reportError(error) {
  el("error").hidden = false;
  el("error").textContent = String(error?.message || error);
}
const callDesktop = (method, ...args) => Call.ByName("main.Desktop." + method, ...args);
const printers = setupPrinterTable(callDesktop, refresh);
setupClearTasks(callDesktop, refresh);

// 串行读取状态。一次读取期间如有新接单，再取一次，避免旧回执覆盖新记录。
let reading = false;
let readAgain = false;
// 队列名称、来源和错误信息均作为纯文本显示。刷新时只更新变化的记录，避免打断键盘操作。
let previous = "";
async function refresh() {
  if (reading) { readAgain = true; return; }
  reading = true;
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
    if (state.jobs || !state.queueError) printers.setJobs(state.jobs || []);
  } catch (error) {
    previous = "";
    clearTimeout(activityTimer);
    receiving = false;
    indicator.className = "";
    serviceLabel = "服务未连接";
    address.textContent = serviceLabel;
    reportError(error);
  } finally {
    reading = false;
    if (readAgain) { readAgain = false; refreshIfVisible(); }
  }
}

const home = el("home-page");
const settings = el("settings-page");
const navButtons = document.querySelectorAll("button[data-view]");
const panes = document.querySelectorAll("[data-settings-pane]");
function navigate(view) {
  const isHome = view === "printers";
  home.hidden = !isHome;
  settings.hidden = isHome;
  for (const button of navButtons) {
    if (button.dataset.view === view) button.setAttribute("aria-current", "page");
    else button.removeAttribute("aria-current");
  }
  for (const pane of panes) pane.hidden = pane.dataset.settingsPane !== view;
  refreshMemory();
  if (isHome) printers.refreshConnections();
  else if (view === "websites") loadWebsites();
  else loadSettings();
}
for (const button of navButtons) button.onclick = () => navigate(button.dataset.view);
// 表单首次打开时读取已保存的策略。切换侧栏保留草稿，只有保存成功才更新生效状态。
const websiteFields = el("website-fields");
const websiteEnabled = el("website-enabled");
const websiteDomains = el("website-domains");
const websiteResult = el("website-result");
const websiteCurrent = el("website-current");
let websiteLoaded = false;
let websiteLoading = false;
function showRules(rules, readError = "") {
  const domains = rules.domains || [];
  websiteEnabled.checked = rules.enabled;
  websiteDomains.value = domains.join("\n");
  websiteCurrent.dataset.open = String(!rules.enabled && !readError);
  if (readError) websiteCurrent.textContent = "当前：所有网站均已被拒绝（规则读取失败）";
  else if (rules.enabled) websiteCurrent.textContent = "当前：仅允许 " + domains.length + " 个域名";
  else websiteCurrent.textContent = "当前：所有网站可打印";
}
async function loadWebsites() {
  if (websiteLoaded || websiteLoading) return;
  websiteLoading = true;
  websiteCurrent.textContent = "正在读取当前规则…";
  try {
    const info = await Call.ByName("main.Desktop.Settings");
    if (!info.apiOnline) throw new Error(info.apiError || "打印服务尚未就绪");
    showRules(info.websiteRules, info.websiteRuleError);
    websiteResult.textContent = info.websiteRuleError || "";
    websiteLoaded = true;
    websiteFields.disabled = false;
  } catch (error) {
    websiteCurrent.textContent = "当前：无法读取访问规则";
    websiteResult.textContent = String(error?.message || error);
  } finally { websiteLoading = false; }
}
el("website-form").onsubmit = async event => {
  event.preventDefault();
  if (websiteFields.disabled) return;
  websiteFields.disabled = true;
  try {
    const rules = await Call.ByName("main.Desktop.SaveWebsiteRules", {
      enabled: websiteEnabled.checked, domains: websiteDomains.value.split("\n")
    });
    showRules(rules);
    websiteResult.textContent = "访问规则已保存。";
  } catch (error) { websiteResult.textContent = String(error?.message || error); }
  finally { websiteFields.disabled = false; }
};
// 内存是当前主进程的驻留字节数。仅在用户查看本地服务时采样，托盘休眠和切换分区即停止。
const servicesPane = el("pane-services");
const memorySampleMs = 5000;
let memoryTimer;
let samplingMemory = false;
async function refreshMemory() {
  clearTimeout(memoryTimer);
  if (servicesPane.hidden || document.hidden || samplingMemory) return;
  samplingMemory = true;
  const output = el("settings-memory");
  try {
    const { current, peak } = await callDesktop("MemoryUsage");
    const mebibyte = 1024 * 1024;
    output.textContent = "当前 " + (current / mebibyte).toFixed(1) + " MiB";
    if (peak > 0) output.textContent += "　峰值 " + (peak / mebibyte).toFixed(1) + " MiB";
  } catch {
    output.textContent = "暂时无法读取";
  } finally {
    samplingMemory = false;
    if (!servicesPane.hidden && !document.hidden) memoryTimer = setTimeout(refreshMemory, memorySampleMs);
  }
}
document.addEventListener("visibilitychange", refreshMemory);

const openDemo = el("open-demo");
const stopDemo = el("stop-demo");
let demoBusy = false;
let settingsRevision = 0;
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
async function loadSettings() {
  const revision = ++settingsRevision;
  openDemo.disabled = true;
  el("integration-download").disabled = true;
  el("settings-error").textContent = "";
  try {
    const info = await Call.ByName("main.Desktop.Settings");
    if (revision !== settingsRevision) return;
    showVersion(info);
    el("integration-download").disabled = false;
    el("settings-api").textContent = [info.apiOnline ? "运行中" : "未启动", info.apiBase, info.apiError].filter(Boolean).join(" · ");
    el("settings-ws").textContent = info.webSocketURL;
    el("settings-queue").textContent = info.queueError || info.apiError || "运行中";
    el("settings-db").textContent = info.queuePath || "未打开";
    el("queue-recovery").hidden = !info.canRecoverQueue;
    el("queue-recovery").open = false;
    showQueueBackup(info.queueBackup);
    el("settings-demo").textContent = info.demoURL ? "运行中 · " + info.demoURL : (info.demoError || "未运行");
    el("open-demo-label").textContent = info.demoURL ? "打开测试网页" : "运行网页测试";
    openDemo.disabled = demoBusy || !info.apiOnline;
    stopDemo.hidden = !info.demoURL;
    stopDemo.disabled = demoBusy;
    el("settings-backend").textContent = info.backend;
    el("settings-webview").textContent = info.webView;
    el("settings-components").textContent = info.components.join(" · ");
    el("settings-version").textContent = "Beatsprinter " + info.version + " · " + info.platform + " · API v" + info.protocol;
  } catch (error) {
    el("settings-error").textContent = String(error?.message || error);
  }
}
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
// 无论浏览器打开是否成功，都重新读取实际监听状态，以便用户重开网页或停止服务。
async function changeDemo(method) {
  if (demoBusy) return;
  demoBusy = true;
  openDemo.disabled = stopDemo.disabled = true;
  let problem = "";
  try {
    await callDesktop(method);
  } catch (error) {
    problem = String(error?.message || error);
  } finally {
    demoBusy = false;
    await loadSettings();
    if (problem) el("settings-error").textContent = problem;
  }
}
openDemo.onclick = () => changeDemo("OpenWebDemo");
stopDemo.onclick = () => changeDemo("StopWebDemo");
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
Events.On("job:received", event => {
  printers.pulse(event.data?.printers || []);
  refreshIfVisible();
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
checkUpdate();
printers.loadPrinters();
await refresh();
// 窗口收起后由 Go 调度器继续打印，界面恢复可见时立即读取最新回执。
function refreshIfVisible() {
  if (!document.hidden) refresh();
}
document.addEventListener("visibilitychange", refreshIfVisible);
setInterval(refreshIfVisible, 1500);
