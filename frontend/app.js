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
    const rows = printers.map(({ id, name }) => {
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
      row.append(node("span", name), button);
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
refreshButton.onclick = loadPrinters;
loadPrinters();
await refresh();
setInterval(refresh, 1500);
