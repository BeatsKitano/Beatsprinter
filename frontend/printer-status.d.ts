// 选择器只要求 SDK 提供设备列表与状态接口，允许业务端独立包装请求。
type Device = { id: string; name: string };
type Status = Device & { status: "online" | "offline" | "unknown"; statusLabel: string };
export function bindPrinterSelect(
  client: { printers(): Promise<Device[]>; printerStatuses(): Promise<Status[]> },
  select: HTMLSelectElement,
): { refresh(): Promise<number>; dispose(): void };
export function watchPrinterStatus(
  read: () => Promise<Status[]>, display: (states: Map<string, Status>) => void,
  isVisible: () => boolean, signal?: AbortSignal,
): () => Promise<void>;
