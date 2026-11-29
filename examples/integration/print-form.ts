// 下载包的 integration/ 与根目录的 SDK、选择器和测试 PDF 保持相对位置。
import { Beatsprinter } from "../client.js";
import { bindPrinterSelect } from "../printer-status.js";

// 传入包含下述四个具名控件的表单。返回的清理函数供路由切换或组件卸载使用。
export function connectPrintForm(form: HTMLFormElement): () => void {
  const printer = form.elements.namedItem("printer");
  const print = form.elements.namedItem("print");
  const lookup = form.elements.namedItem("lookup");
  const receipt = form.elements.namedItem("receipt");
  if (!(printer instanceof HTMLSelectElement) || !(print instanceof HTMLButtonElement) ||
      !(lookup instanceof HTMLButtonElement) || !(receipt instanceof HTMLOutputElement)) {
    throw new Error("表单需要 printer、print、lookup、receipt 四个控件");
  }
  // auto 通过 HTTP 提交并优先订阅 WS 状态。按需改为 "http" 或 "ws"。
  const client = new Beatsprinter({ transport: "auto" });
  const picker = bindPrinterSelect(client, printer);
  const lifetime = new AbortController();
  const { signal } = lifetime;
  const jobKey = "beatsprinter.example.lastJob";
  const show = (message: string) => { if (!signal.aborted) receipt.value = message; };

  // 打印机一旦列出即可选择。在线提示异步刷新，查询失败时仍可提交。
  print.disabled = true;
  picker.refresh().then(count => {
    if (!signal.aborted) print.disabled = count === 0;
    if (!count) show("未找到打印机");
  }).catch(error => show(String(error)));

  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (print.disabled || !printer.value) return;
    const printerId = printer.value;
    print.disabled = true;
    try {
      const pdf = await fetch(new URL("../testpage.pdf", import.meta.url), { signal });
      if (!pdf.ok) throw new Error("读取样张失败");
      const file = await pdf.blob();
      if (signal.aborted) return;
      const jobId = crypto.randomUUID();
      // 先记下编号，响应中断时可查询同一笔任务。
      sessionStorage.setItem(jobKey, jobId);
      const job = await client.print({ jobId, printer: printerId, document: file,
        width: 60, height: 40, copies: 1 });
      show(job.id + " · " + job.state);
    } catch (error) { show(String(error)); }
    finally { if (!signal.aborted) print.disabled = false; }
  }, { signal });

  lookup.addEventListener("click", async () => {
    try {
      const id = sessionStorage.getItem(jobKey);
      if (!id) return show("本标签页还没有提交任务");
      const job = await client.status(id);
      show(job.id + " · " + job.state + (job.detail ? " · " + job.detail : ""));
    } catch (error) { show(String(error)); }
  }, { signal });

  return () => { lifetime.abort(); picker.dispose(); client.close(); };
}
