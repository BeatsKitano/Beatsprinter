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
// 三种标签都按毫米绘制。四角标记随纸边移动，标尺始终为真实的 20 mm。
function svgLabel(width, height) {
  const right = width - 2, bottom = height - 2;
  const ruler = height - 8;
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${width}mm" height="${height}mm" viewBox="0 0 ${width} ${height}">
    <path d="M2 5V2h3 M${right - 3} 2h3v3 M2 ${bottom - 3}v3h3 M${right - 3} ${bottom}h3v-3" fill="none" stroke="black" stroke-width=".3"/>
    <text x="4" y="9" font-family="sans-serif" font-size="4">Beatsprinter</text>
    <text x="4" y="${height / 2}" font-family="sans-serif" font-size="3">${width} × ${height} mm</text>
    <path d="M4 ${ruler}v2m0-1h20m0-1v2" fill="none" stroke="black" stroke-width=".3"/>
    <text x="4" y="${ruler + 4.5}" font-family="sans-serif" font-size="2.5">20 mm</text>
  </svg>`;
  return new Blob([svg], { type: "image/svg+xml" });
}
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
  // 在异步加载前固定本单规格。原号重试由 PrintTask 复用该尺寸及原始文件。
  const paper = el("paper").selectedOptions[0];
  const [width, height] = paper.value.split("x").map(Number);
  const client = await connection;
  let document;
  if (format === "pdf") {
    const response = await fetch(paper.dataset.pdf);
    if (!response.ok) throw new Error("读取本地测试页失败");
    document = new Blob([await response.arrayBuffer()], { type: "application/pdf" });
  } else {
    document = svgLabel(width, height);
  }
  report(await task.start(client, { printer, copies, width, height, document }));
});
el("retry").onclick = () => run(async () => report(await task.retry(await connection)));
el("lookup").onclick = () => run(async () => report(await task.lookup(await connection)));
// 恢复时只发查询。即使设备列表刷新失败，仍可核对已保存的回执。
run(async () => {
  try { await refresh(); } catch (error) { if (!task.id) throw error; }
  if (task.id) report(await task.lookup(await connection));
});
