// 保留下载包的模块布局。样张由业务网站作为静态资源提供，和打包后的 JS 文件路径无关。
import { Beatsprinter, type PrintJob } from "../client.js";
import { PrintTask } from "../print-task.js";
import { bindPrinterSelect } from "../printer-status.js";

// 可选的 retry 按钮只在原始请求仍在当前页时启用。返回的清理函数供路由切换或组件卸载使用。
export function connectPrintForm(form: HTMLFormElement, sampleURL: string | URL = "/testpage.pdf"): () => void {
  const printer = form.elements.namedItem("printer");
  const print = form.elements.namedItem("print");
  const lookup = form.elements.namedItem("lookup");
  const retryControl = form.elements.namedItem("retry");
  const retry = retryControl instanceof HTMLButtonElement ? retryControl : null;
  const receipt = form.elements.namedItem("receipt");
  if (!(printer instanceof HTMLSelectElement) || !(print instanceof HTMLButtonElement) ||
      !(lookup instanceof HTMLButtonElement) || !(receipt instanceof HTMLOutputElement)) {
    throw new Error("表单需要 printer、print、lookup、receipt 四个控件");
  }
  const client = new Beatsprinter({ transport: "auto" });
  const picker = bindPrinterSelect(client, printer);
  const lifetime = new AbortController();
  const { signal } = lifetime;
  const task = new PrintTask("beatsprinter.example.lastJob");
  const initialLabel = print.textContent;
  const show = (message: string) => { if (!signal.aborted) receipt.value = message; };
  const report = (job: PrintJob) => {
    const status = job.state === "uncertain" ? "请核对系统队列和实际出纸" : job.state;
    show(job.id + " · " + status + (job.detail ? " · " + job.detail : ""));
  };
  let busy = false;
  const buttons = () => {
    if (signal.aborted) return;
    print.disabled = busy || !printer.value;
    print.textContent = task.id ? "新建任务并打印" : initialLabel;
    lookup.disabled = busy || !task.id;
    if (retry) retry.disabled = busy || !task.canRetry;
  };
  const run = async (action: () => Promise<void>) => {
    if (busy || signal.aborted) return;
    busy = true;
    buttons();
    try { await action(); }
    catch (error) {
      const hint = retry ? "。可查询回执或按原任务号重试。" : "。请查询原任务回执。";
      show((task.id ? task.id + " · " : "") + String(error) + (task.canRetry ? hint : ""));
    }
    finally { busy = false; buttons(); }
  };

  form.addEventListener("submit", event => {
    event.preventDefault();
    if (print.disabled || !printer.value || !task.confirmNew()) return;
    const printerId = printer.value;
    void run(async () => {
      const pdf = await fetch(sampleURL, { signal });
      if (!pdf.ok) throw new Error("读取样张失败");
      const document = await pdf.blob();
      if (signal.aborted) return;
      report(await task.start(client, { printer: printerId, document, width: 60, height: 40, copies: 1 }));
    });
  }, { signal });
  lookup.addEventListener("click", () => void run(async () => report(await task.lookup(client))), { signal });
  retry?.addEventListener("click", () => void run(async () => report(await task.retry(client, signal))), { signal });

  void run(async () => {
    try {
      const count = await picker.refresh();
      if (!count && !task.id) show("未找到打印机");
    } catch (error) { if (!task.id) throw error; }
    if (task.id && !signal.aborted) report(await task.lookup(client));
  });
  return () => { lifetime.abort(); picker.dispose(); client.close(); };
}
