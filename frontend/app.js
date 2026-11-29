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

// 队列名称、来源和错误信息均作为纯文本显示。刷新时只更新变化的记录，避免打断键盘操作。
let previous = "";
async function refresh() {
  try {
    const state = await Call.ByName("main.Desktop.State");
    const snapshot = JSON.stringify(state);
    el("indicator").className = "online";
    el("address").textContent = "本地服务在线";
    el("address").title = state.address;
    if (previous === snapshot) return;
    previous = snapshot;
    el("error").hidden = true;
    const jobs = state.jobs.map((job) => {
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
  } catch (error) {
    previous = "";
    el("indicator").className = "";
    el("address").textContent = "服务未连接";
    reportError(error);
  }
}
await refresh();
setInterval(refresh, 1500);
