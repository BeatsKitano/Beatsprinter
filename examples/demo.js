import { Beatsprinter } from "./client.js";
const el = (id) => document.getElementById(id);
const client = new Beatsprinter();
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
  submitted: "已提交系统队列",
  uncertain: "请核对实际出纸",
  failed: "提交前失败",
};
function report(job) {
  el("status").textContent =
    job.id + " · " + states[job.state] + (job.detail ? " · " + job.detail : "");
}
async function refresh() {
  const printers = await client.printers();
  el("printer").replaceChildren(
    ...printers.map((p) => new Option(p.name, p.id)),
  );
  el("print").disabled = !printers.length;
  el("status").textContent = "已连接，找到 " + printers.length + " 个队列。";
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
  const jobId = crypto.randomUUID();
  sessionStorage.setItem("job", jobId);
  report(
    await client.print({
      jobId,
      printer: el("printer").value,
      width: 60,
      height: 40,
      document: label,
    }),
  );
});
action("lookup", async () => {
  const id = sessionStorage.getItem("job");
  if (!id) throw new Error("本标签页还没有提交任务");
  report(await client.status(id));
});
refresh().catch((error) => (el("status").textContent = error.message));
