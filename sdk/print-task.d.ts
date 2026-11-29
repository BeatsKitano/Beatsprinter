import type { Beatsprinter, PrintJob, PrintRequest } from "./client.js";

/** 示例在当前页面保留原始请求，刷新后可凭保存的编号查询。 */
export class PrintTask {
  constructor(storageKey: string);
  readonly id: string | null;
  readonly canRetry: boolean;
  confirmNew(): boolean;
  start(client: Beatsprinter, options: Omit<PrintRequest, "jobId">): Promise<PrintJob>;
  lookup(client: Beatsprinter): Promise<PrintJob>;
  retry(client: Beatsprinter, signal?: AbortSignal): Promise<PrintJob>;
}
