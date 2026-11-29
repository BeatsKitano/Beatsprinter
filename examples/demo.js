import { Beatsprinter } from "./client.js";
import { PrintTask } from "./print-task.js";
import { bindPrinterSelect } from "./printer-status.js";
const el = (id) => document.getElementById(id);
// 用 URL 保留所选通信方式，页面切换后可用同一编号核对上次任务。
const address = new URL(location.href);
const transport = el("transport");
const chosen = address.searchParams.get("transport");
transport.value = ["ws", "http"].includes(chosen) ? chosen : "auto";
transport.onchange = () => {
  address.searchParams.set("transport", transport.value);
  location.assign(address);
};
// 安装版从本机服务读取 API 地址；独立开发示例使用 SDK 的默认地址。
const connection = fetch("./connection.json").then(async (response) => {
  if (!response.ok) throw new Error("无法读取本地打印服务地址");
  return new Beatsprinter({ ...await response.json(), transport: transport.value });
});
// 固定毫米画布内绘制 20 mm 标尺。用普通系统字体，示例无需网络下载字体。
const label = new Blob(
  [
    '<svg xmlns="http://www.w3.org/2000/svg" width="60mm" height="40mm" viewBox="0 0 60 40"><text x="3" y="9" font-size="5">Beatsprinter</text><text x="3" y="16" font-size="3">浏览器打印测试</text><path d="M3 26v3m0-1.5h20m0-1.5v3" fill="none" stroke="black" stroke-width=".3"/><text x="3" y="34" font-size="2.5">20 mm</text></svg>',
  ],
  { type: "image/svg+xml" },
);
const states = {
  queued: "已接单",
  preparing: "准备页面",
  submitting: "正在交给驱动",
  submitted: "已提交到系统打印服务",
  uncertain: "请核对实际出纸",
  failed: "提交前失败",
};
function report(job) {
  el("status").textContent =
    job.id + " · " + states[job.state] + (job.detail ? " · " + job.detail : "");
}
// 与外部集成网页使用相同的选择器，组件只负责列举设备及显示状态。
const picker = connection.then(client => bindPrinterSelect(client, el("printer")));
const task = new PrintTask("job");
let busy = false;
function buttons() {
  el("print").disabled = busy || !el("printer").value;
  el("print-label").textContent = task.id ? "新建任务并打印" : "打印标签";
  el("retry").disabled = busy || !task.canRetry;
  el("lookup").disabled = busy || !task.id;
  transport.disabled = el("refresh").disabled = busy;
}
async function refresh() {
  const count = await (await picker).refresh();
  if (!task.id) {
    el("status").textContent = count ? "已连接，找到 " + count + " 台打印机。" : "未找到打印机，请在系统中添加打印机后刷新。";
  }
}
// 在任何 await 前锁定三个任务按钮，避免连点、刷新列表或重复回车覆盖上次编号。
async function run(fn) {
  if (busy) return;
  busy = true;
  buttons();
  try {
    await fn();
  } catch (error) {
    el("status").textContent = (task.id ? task.id + " · " : "") + error.message +
      (task.canRetry ? "。可查询回执或按原任务号重试。" : "");
  } finally {
    busy = false;
    buttons();
  }
}
el("refresh").onclick = () => run(refresh);
el("print").onclick = () => run(async () => {
  const quantity = el("copies");
  if (!quantity.reportValidity() || !task.confirmNew()) return;
  const copies = quantity.valueAsNumber;
  const printer = el("printer").value;
  const format = el("format").value;
  const client = await connection;
  let document = label;
  if (format === "pdf") {
    const response = await fetch("./testpage.pdf");
    if (!response.ok) throw new Error("读取本地测试页失败");
    document = new Blob([await response.arrayBuffer()], { type: "application/pdf" });
  }
  report(await task.start(client, { printer, copies, width: 60, height: 40, document }));
});
el("retry").onclick = () => run(async () => report(await task.retry(await connection)));
el("lookup").onclick = () => run(async () => report(await task.lookup(await connection)));
// 恢复时只发查询。即使设备列表刷新失败，仍可核对已保存的回执。
run(async () => {
  try { await refresh(); } catch (error) { if (!task.id) throw error; }
  if (task.id) report(await task.lookup(await connection));
});
