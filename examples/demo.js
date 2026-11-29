import { Beatsprinter, createJobId } from "./client.js";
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
async function refresh() {
  const count = await (await picker).refresh();
  el("print").disabled = !count;
  el("status").textContent = count ? "已连接，找到 " + count + " 台打印机。" : "未找到打印机，请在系统中添加打印机后刷新。";
}
function action(id, fn) {
  el(id).onclick = async () => {
    el(id).disabled = true;
    try {
      if (id === "print") transport.disabled = true;
      await fn();
    } catch (error) {
      el("status").textContent = error.message;
    } finally {
      if (id === "print") transport.disabled = false;
      el(id).disabled = id === "print" && !el("printer").value;
    }
  };
}
action("refresh", refresh);
action("print", async () => {
  // 使用数值输入框的整数和范围约束；非法数量在读取样张和发起任务前提示。
  const quantity = el("copies");
  if (!quantity.reportValidity()) return;
  const copies = quantity.valueAsNumber;
  // PDF 使用与桌面测试按钮相同的四语样张，但仍通过网页 SDK 提交。
  const client = await connection;
  const printer = el("printer").value;
  let document = label;
  if (el("format").value === "pdf") {
    const response = await fetch("./testpage.pdf");
    if (!response.ok) throw new Error("读取本地测试页失败");
    document = new Blob([await response.arrayBuffer()], { type: "application/pdf" });
  }
  const jobId = createJobId();
  sessionStorage.setItem("job", jobId);
  report(
    await client.print({
      jobId,
      printer,
      copies,
      width: 60,
      height: 40,
      document,
    }),
  );
});
action("lookup", async () => {
  const id = sessionStorage.getItem("job");
  if (!id) throw new Error("本标签页还没有提交任务");
  const client = await connection;
  report(await client.status(id));
});
refresh().catch((error) => (el("status").textContent = error.message));
