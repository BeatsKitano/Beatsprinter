import { Beatsprinter } from "./client.js";
const el = (id) => document.getElementById(id);
// 安装版从本机服务读取 API 地址；独立开发示例使用 SDK 的默认地址。
const connection = fetch("./connection.json").then(async (response) => {
  if (!response.ok) throw new Error("无法读取本地打印服务地址");
  return new Beatsprinter(await response.json());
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
async function refresh() {
  el("print").disabled = true;
  el("printer").replaceChildren();
  const client = await connection;
  const printers = await client.printers();
  const options = new Map(printers.map(p => [p.id, new Option(p.name + " · 未知", p.id)]));
  el("printer").replaceChildren(...options.values());
  el("print").disabled = !printers.length;
  // 仅替换选项文字，不设置 value、selected 或 disabled。旧请求也只持有旧节点。
  if (printers.length) {
    client.printerStatuses().then((statuses) => {
      for (const p of statuses) {
        const option = options.get(p.id);
        if (option) option.text = p.name + " · " + (p.statusLabel || "未知");
      }
    }).catch(() => { /* 不影响选机、打印和查询回执。 */ });
  }
  el("status").textContent = printers.length ? "已连接，找到 " + printers.length + " 台打印机。" : "未找到打印机，请在系统中添加打印机后刷新。";
}
function action(id, fn) {
  el(id).onclick = async () => {
    el(id).disabled = true;
    try {
      await fn();
    } catch (error) {
      el("status").textContent = error.message;
    } finally {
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
  const jobId = crypto.randomUUID();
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
