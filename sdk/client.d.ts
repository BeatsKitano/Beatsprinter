// 浏览器 SDK 的公开类型与同名 JavaScript 文件一同分发，直接导入 .js 也能获得类型提示。
/** 每次新业务操作调用一次，持久化返回值后再提交。 */
export function createJobId(): string;
export interface Printer { id: string; name: string }
export interface PrinterStatus extends Printer {
  status: "online" | "offline" | "unknown";
  statusLabel: string;
}
export interface PrintJob {
  id: string;
  origin: string;
  printer: string;
  state: "queued" | "preparing" | "submitting" | "submitted" | "failed" | "uncertain";
  detail?: string;
  errorCode?: string;
  created: string;
  updated: string;
}
export interface PrintRequest {
  /** 首次提交前保存，同一业务任务的核对与重试沿用此编号。 */
  jobId: string;
  printer: string;
  /** 内容的毫米尺寸，份数取 1–100 的整数。 */
  width: number;
  height: number;
  copies?: number;
  document: Blob;
}
export class Beatsprinter {
  constructor(options?: { endpoint?: string; transport?: "auto" | "http" | "ws" });
  endpoint: string;
  readonly transport: "auto" | "http" | "ws";
  subscribePrinterStatuses(display: (printers: PrinterStatus[]) => void, disconnected: () => void): () => void;
  close(): void;
  capabilities(): Promise<{ protocol: number; transports?: string[]; formats: string[]; maxBytes: number; maxSheets: number }>;
  printers(): Promise<Printer[]>;
  printerStatuses(): Promise<PrinterStatus[]>;
  print(request: PrintRequest): Promise<PrintJob>;
  status(jobId: string): Promise<PrintJob>;
  request(path: string, init?: RequestInit): Promise<unknown>;
}
