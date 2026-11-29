import { Call } from "/wails/runtime.js";
const el = (id) => document.getElementById(id);
const labels = {
  queued: "已接单",
  preparing: "准备页面",
  submitting: "正在提交",
  submitted: "已提交系统",
  failed: "提交前失败",
  uncertain: "请核对出纸",
};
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

const previewJobCount = 5;
let recentJobs = [];
let expanded = false;
const moreJobs = el("more-jobs");

// 展开状态独立于后台刷新；收到新任务时仍按用户当前选择展示。
function renderJobs() {
  if (recentJobs.length <= previewJobCount) expanded = false;
  moreJobs.hidden = recentJobs.length <= previewJobCount;
  moreJobs.textContent = expanded ? "收起" : "更多";
  moreJobs.setAttribute("aria-expanded", String(expanded));
  const visible = expanded ? recentJobs : recentJobs.slice(0, previewJobCount);
  const jobs = visible.map((job) => {
    const row = node("div", "", "item"),
      info = node("div", "");
    info.append(
      node("strong", job.printer),
      node("div", job.origin + " · " + job.id, "meta"),
    );
    if (job.detail) info.append(node("div", job.detail, "meta"));
    row.append(info, node("span", labels[job.state] || job.state, "status"));
    return row;
  });
  el("empty").hidden = jobs.length > 0;
  el("jobs").replaceChildren(...jobs);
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
    el("indicator").className = "online";
    el("address").textContent = "系统正常";
    el("address").title = state.address;
    if (previous === snapshot) return;
    previous = snapshot;
    el("error").hidden = true;
    recentJobs = state.jobs;
    renderJobs();
  } catch (error) {
    previous = "";
    el("indicator").className = "";
    el("address").textContent = "服务未连接";
    reportError(error);
  }
}
// 每一行固定绑定自己的队列 ID。刷新和提交期间锁定相应操作，防止选错队列或重复接单。
const refreshButton = el("refresh-printers");
const receipt = el("test-receipt");
async function loadPrinters() {
  refreshButton.disabled = true;
  const list = el("printers");
  const notice = el("printer-notice");
  notice.textContent = "正在识别系统打印队列…";
  try {
    const printers = await Call.ByName("main.Desktop.Printers");
    const rows = printers.map(({ id, name }, index) => {
      const row = node("li", "", "printer-row");
      const button = node("button", "打印测试页");
      button.type = "button";
      button.title = "一页四语测试：5、7.5、10.5 pt，含 20 mm 标尺";
      button.setAttribute("aria-label", "向 " + name + " 打印测试页");
      button.onclick = async (event) => {
        if (button.disabled || event.detail > 1) return;
        button.disabled = true;
        try {
          const job = await Call.ByName("main.Desktop.PrintTestPage", id);
          receipt.textContent = "测试页已加入 " + job.printer + " 队列。";
          await refresh();
        } catch (error) {
          receipt.textContent = String(error?.message || error);
        } finally {
          button.disabled = false;
        }
      };
      row.append(node("span", String(index + 1), "printer-number"), node("span", name), button);
      return row;
    });
    list.replaceChildren(...rows);
    notice.textContent = rows.length
      ? "识别到 " + rows.length + " 个系统队列"
      : "未发现打印机。请先在系统中添加打印机，然后刷新列表。";
  } catch (error) {
    list.replaceChildren();
    notice.textContent = "读取打印机失败：" + String(error?.message || error);
  } finally {
    refreshButton.disabled = false;
  }
}
// 设置使用独立查询。端口占用或数据库启动失败时也可以看到地址、版本和错误原因。
const settings = el("settings-dialog");
const openDemo = el("open-demo");
el("settings-button").onclick = async () => {
  settings.showModal();
  openDemo.disabled = true;
  el("settings-error").textContent = "";
  try {
    const info = await Call.ByName("main.Desktop.Settings");
    el("settings-api").textContent = [info.apiOnline ? "运行中" : "未启动", info.apiBase, info.apiError].filter(Boolean).join(" · ");
    el("settings-demo").textContent = info.demoURL ? "运行中 · " + info.demoURL : "未启动 · " + (info.demoError || info.apiError || "打印服务尚未就绪");
    openDemo.disabled = !info.demoURL || !info.apiOnline;
    el("settings-backend").textContent = info.backend;
    el("settings-webview").textContent = info.webView;
    el("settings-components").textContent = info.components.join(" · ");
    el("settings-version").textContent = "Beatsprinter " + info.version + " · " + info.platform + " · API v" + info.protocol;
    el("settings-notes").textContent = info.notes;
  } catch (error) {
    el("settings-error").textContent = String(error?.message || error);
  }
};
openDemo.onclick = async () => {
  try {
    await Call.ByName("main.Desktop.OpenWebDemo");
  } catch (error) {
    el("settings-error").textContent = String(error?.message || error);
  }
};
refreshButton.onclick = loadPrinters;
loadPrinters();
await refresh();
// 窗口收起后由 Go 调度器继续打印，界面恢复可见时立即读取最新回执。
function refreshIfVisible() {
  if (!document.hidden) refresh();
}
document.addEventListener("visibilitychange", refreshIfVisible);
setInterval(refreshIfVisible, 1500);
