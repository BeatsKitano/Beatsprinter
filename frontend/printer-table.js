// 打印机 ID 同时用于选中、提交与历史筛选。不同驱动即使显示名称相同也各自计数。
import { watchPrinterStatus } from "./printer-status.js";

const historyLimit = 10;
const activityMs = 1600;
const clock = new Intl.DateTimeFormat("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false });
const calendar = new Intl.DateTimeFormat("zh-CN", { month: "numeric", day: "numeric" });
const labels = {
  queued: "已接单", preparing: "准备页面", submitting: "正在提交",
  submitted: "已提交系统", failed: "提交前失败", uncertain: "请核对出纸",
};
const el = id => document.getElementById(id);
function node(tag, text, cls) {
  const element = document.createElement(tag);
  if (text) element.textContent = text;
  if (cls) element.className = cls;
  return element;
}
function acceptedDate(job) {
  return new Date(job.acceptedAt || job.created);
}
function timeLabel(date) {
  if (!Number.isFinite(date.getTime())) return "时间未知";
  const today = new Date();
  const day = date.toDateString() === today.toDateString() ? "今天" :
    date.getFullYear() === today.getFullYear() ? calendar.format(date) : date.toLocaleDateString();
  return day + " " + clock.format(date);
}

export function setupPrinterTable(call, refreshState) {
  const body = el("printers");
  const dialog = el("history-dialog");
  const printButton = el("print-selected");
  const refreshButton = el("refresh-printers");
  const paper = el("test-size");
  const quantity = el("test-copies");
  const selected = new Set();
  const rows = new Map();
  let devices = [];
  let history = new Map();
  let listReady = false;
  // 只把本地接单请求排成点击顺序，系统打印和历史刷新各自异步。
  let acceptance = Promise.resolve();
  let pendingClicks = 0;
  let openId = null;
  let historySignature = null;

  const options = el("test-options");
  const confirm = el("test-confirm");
  function setOptionsOpen(open) {
    options.hidden = !open;
    printButton.setAttribute("aria-expanded", String(open));
    if (open) paper.focus();
  }
  function showTotal() {
    const total = selected.size * quantity.valueAsNumber;
    el("test-confirm-label").textContent = quantity.validity.valid && total > 0 ? "开始打印（共 " + total + " 张）" : "开始打印";
  }
  quantity.oninput = showTotal;
  function showSelection() {
    el("print-selected-label").textContent = selected.size > 1 ? "打印测试页（" + selected.size + "）" : "打印测试页";
    printButton.disabled = !listReady || selected.size === 0;
    if (printButton.disabled) setOptionsOpen(false);
    showTotal();
  }

  // 弹窗保留正在阅读的详情和焦点。其他打印机的记录更新无需重建当前弹窗。
  function renderHistory() {
    if (openId === null) return;
    const jobs = history.get(openId) || [];
    const signature = JSON.stringify(jobs);
    if (signature === historySignature) return;
    historySignature = signature;
    const container = el("jobs");
    const expanded = new Set([...container.querySelectorAll("details[open]")].map(row => row.dataset.key));
    const focusedKey = document.activeElement.closest("#jobs summary")?.parentElement.dataset.key;
    let focusTarget;
    const records = jobs.map(job => {
      const row = node("details", "", "item");
      row.dataset.key = JSON.stringify([job.origin, job.id]);
      row.open = expanded.has(row.dataset.key);
      const summary = node("summary");
      const date = acceptedDate(job);
      const time = node("time", timeLabel(date));
      if (Number.isFinite(date.getTime())) {
        time.dateTime = date.toISOString();
        time.title = date.toLocaleString();
      }
      const status = node("span", labels[job.state] || job.state, "status");
      status.dataset.state = job.state;
      const source = node("span", job.origin, "job-source");
      source.title = job.origin;
      summary.append(time, source, status);
      const detail = node("dl", "", "job-detail");
      detail.append(node("dt", "任务号"), node("dd", job.id, "job-id"));
      if (job.testCopies) detail.append(node("dt", "张数"), node("dd", job.testCopies + " 张"));
      if (job.origin) detail.append(node("dt", "来源"), node("dd", job.origin));
      if (job.detail) detail.append(node("dt", "回执"), node("dd", job.detail));
      row.append(summary, detail);
      if (row.dataset.key === focusedKey) focusTarget = summary;
      return row;
    });
    container.replaceChildren(...records);
    el("history-count").textContent = jobs.length ? "最近 " + jobs.length + " 条" : "";
    el("history-empty").hidden = jobs.length > 0;
    focusTarget?.focus({preventScroll:true});
  }

  function openHistory(id) {
    openId = id;
    historySignature = null;
    el("jobs").replaceChildren();
    const printer = el("history-printer");
    printer.textContent = rows.get(id).name.textContent;
    printer.title = printer.textContent;
    renderHistory();
    dialog.showModal();
    // 先布置标题栏上方的初始位置；入场途中关闭时，面板可从当前位置收回。
    dialog.getBoundingClientRect();
    dialog.classList.add("history-visible");
    el("jobs").scrollTop = 0;
  }
  async function dismissHistory() {
    if (!dialog.classList.contains("history-visible")) return;
    dialog.classList.remove("history-visible");
    // 原生模态在退场结束后关闭，期间焦点和点击仍由弹窗接管。
    await Promise.allSettled(dialog.getAnimations().map(animation => animation.finished));
    dialog.close();
    (rows.get(openId)?.link || el("refresh-printers")).focus({preventScroll:true});
    openId = null;
  }
  el("history-close").onclick = dismissHistory;
  dialog.addEventListener("cancel", event => {
    event.preventDefault();
    dismissHistory();
  });
  // 从正文拖到遮罩时保留弹窗，方便复制长回执。
  let pressedBackdrop = false;
  function isBackdrop(event) {
    if (event.target !== dialog) return false;
    const {left, right, top, bottom} = dialog.getBoundingClientRect();
    return event.clientX < left || event.clientX > right || event.clientY < top || event.clientY > bottom;
  }
  dialog.addEventListener("pointerdown", event => { pressedBackdrop = isBackdrop(event); });
  dialog.addEventListener("click", event => {
    if (pressedBackdrop && isBackdrop(event)) dismissHistory();
    pressedBackdrop = false;
  });

  function makeRow(id) {
    const row = node("tr", "", "printer-row");
    const selection = node("td", "", "selection");
    const check = node("input");
    check.type = "checkbox";
    check.onchange = () => {
      if (check.checked) selected.add(id);
      else selected.delete(id);
      row.classList.toggle("row-selected", check.checked);
      showSelection();
    };
    // 点击名称或行内留白也能勾选；记录按钮和原生复选框保留各自的键盘行为。
    row.onclick = event => {
      if (!check.disabled && !event.target.closest("input,button")) check.click();
    };
    selection.append(check);
    const device = node("td", "", "device");
    const number = node("span", "", "printer-number");
    const name = node("span", "", "device-name");
    device.append(number, name);
    const state = node("span", "未知", "printer-state");
    const connection = node("td");
    connection.append(state);
    const latest = node("td");
    const link = node("button", "", "history-link");
    const linkLabel = node("span");
    link.append(linkLabel);
    link.type = "button";
    link.setAttribute("aria-haspopup", "dialog");
    link.setAttribute("aria-controls", "history-dialog");
    link.onclick = () => openHistory(id);
    latest.append(link);
    row.append(selection, device, connection, latest);
    return {row, check, number, name, state, link, linkLabel, timer: 0};
  }

  // 复用同一台设备的 DOM。后台轮询不会打断键盘勾选、任务弹窗或行上的动画。
  function reconcileRows() {
    const installed = new Set(devices.map(device => device.id));
    const roster = [...devices];
    // 移除驱动后，原打印记录仍可从本表查看。历史行无法提交新任务。
    for (const id of history.keys()) {
      if (!installed.has(id) && listReady) roster.push({id, name:id});
    }
    const visible = new Set(roster.map(device => device.id));
    for (const [id, parts] of rows) {
      if (!visible.has(id)) {
        clearTimeout(parts.timer);
        parts.row.remove();
        rows.delete(id);
      }
    }
    roster.forEach(({id, name}, index) => {
      const parts = rows.get(id) || makeRow(id);
      rows.set(id, parts);
      const archived = !installed.has(id);
      if (archived) selected.delete(id);
      parts.row.classList.toggle("archived", archived);
      parts.row.classList.toggle("row-selected", selected.has(id));
      parts.check.disabled = archived || !listReady;
      parts.check.checked = selected.has(id);
      parts.check.setAttribute("aria-label", "选择 " + name);
      parts.number.textContent = String(index + 1);
      parts.name.textContent = name;
      parts.name.title = name;
      if (archived || parts.state.dataset.state === "archived") {
        parts.state.textContent = archived ? "已移除" : "未知";
        parts.state.dataset.state = archived ? "archived" : "unknown";
      }
      const latest = history.get(id)?.[0];
      const lastPrint = latest ? timeLabel(acceptedDate(latest)) : "暂无记录";
      parts.linkLabel.textContent = lastPrint;
      parts.link.title = lastPrint;
      parts.link.setAttribute("aria-label", name + " 的最近打印记录，" + lastPrint);
      if (body.children[index] !== parts.row) body.insertBefore(parts.row, body.children[index] || null);
    });
    showSelection();
    renderHistory();
  }

  // 相同 ID 的重试由后端在实际重新入队后通知。初次读取和状态变化只更新历史。
  function pulse(ids) {
    for (const id of ids) {
      const parts = rows.get(id);
      if (!parts) continue;
      clearTimeout(parts.timer);
      parts.row.classList.remove("row-arrival");
      void parts.row.offsetWidth;
      parts.row.classList.add("row-arrival");
      parts.timer = setTimeout(() => parts.row.classList.remove("row-arrival"), activityMs);
    }
  }
  function setJobs(jobs) {
    history = new Map();
    // 服务端已经按最新接单顺序排列；沿用全局 100 条保留策略，每台最多呈现 10 条。
    for (const job of jobs) {
      if (!history.has(job.printer)) history.set(job.printer, []);
      const records = history.get(job.printer);
      if (records.length < historyLimit) records.push(job);
    }
    reconcileRows();
  }

  const refreshConnections = watchPrinterStatus(() => call("PrinterStatuses"), statuses => {
    for (const {id} of devices) {
      const parts = rows.get(id);
      if (!parts) continue;
      const current = statuses.get(id);
      parts.state.textContent = current?.statusLabel || "未知";
      parts.state.dataset.state = current?.status || "unknown";
    }
  }, () => devices.length > 0 && !el("home-page").hidden);

  async function loadPrinters() {
    if (refreshButton.disabled) return;
    refreshButton.disabled = true;
    const notice = el("printer-notice");
    notice.textContent = "正在查找打印机…";
    try {
      devices = await call("Printers") || [];
      listReady = true;
      const ids = new Set(devices.map(device => device.id));
      for (const id of selected) if (!ids.has(id)) selected.delete(id);
      el("printer-count").textContent = devices.length + " 台打印机";
      notice.textContent = devices.length ? "" : "未发现打印机。请在系统中添加打印机后刷新。";
      reconcileRows();
      refreshConnections();
    } catch (error) {
      listReady = false;
      reconcileRows();
      notice.textContent = "读取打印机失败：" + String(error?.message || error);
    } finally {
      refreshButton.disabled = false;
    }
  }
  refreshButton.onclick = loadPrinters;
  // 打开设置只展示参数。只有用户点击“开始打印”才创建任务。
  printButton.onclick = () => setOptionsOpen(options.hidden);
  confirm.onclick = () => {
    if (options.hidden || printButton.disabled || !quantity.reportValidity()) return;
    const template = paper.value;
    const copies = quantity.valueAsNumber;
    const targets = [...selected];
    const receipt = el("test-receipt");
    pendingClicks++;
    receipt.textContent = "正在接收测试页…";
    // 先快照勾选和张数，再按点击顺序落盘。双击、三击与键盘点击都各算一次。
    acceptance = acceptance.then(async () => {
      const results = await Promise.allSettled(targets.map(id => call("PrintTestPage", id, template, copies)));
      const messages = [];
      let count = 0;
      for (const [i, result] of results.entries()) {
        if (result.status === "rejected") {
          messages.push(targets[i] + "：" + String(result.reason?.message || result.reason));
          continue;
        }
        count++;
        if (result.value.testCopies > copies) messages.push(targets[i] + " 已合并为 " + result.value.testCopies + " 张。");
      }
      pendingClicks--;
      if (count) messages.unshift("已接收 " + count + " 台打印机的任务，每台 " + copies + " 张，共 " + count * copies + " 张。");
      if (pendingClicks) messages.push("待接收 " + pendingClicks + " 次点击。");
      receipt.textContent = messages.join(" ");
      void refreshState();
    });
  };
  showSelection();
  return {loadPrinters, setJobs, pulse, refreshConnections};
}
