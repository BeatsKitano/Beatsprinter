/** 在首次提交前生成并保存。普通 HTTP 页面也可通过系统随机源生成 UUID v4。 */
export function createJobId() {
  if (typeof crypto.randomUUID === "function") return crypto.randomUUID();
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  // UUID v4 的版本位是 0100，变体位是 10；其余 122 位保留为随机数。
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = Array.from(bytes, byte => byte.toString(16).padStart(2, "0")).join("");
  return [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20)].join("-");
}

/** 无框架依赖的浏览器客户端。浏览器直接连接本地助手，服务端按 Origin 区分任务。 */
export class Beatsprinter {
  constructor({ endpoint = "http://127.0.0.1:17861", transport = "auto" } = {}) {
    if (!["auto", "http", "ws"].includes(transport)) throw new TypeError("未知通信方式");
    this.endpoint = endpoint;
    this.transport = transport;
    this.socketRequests = null;
  }

  async request(path, init = {}) {
    if (this.transport === "ws") {
      const { SocketRequests } = await import("./websocket.js");
      this.socketRequests ??= new SocketRequests(this.endpoint);
      return this.socketRequests.request(path, init);
    }
    const response = await fetch(this.endpoint + "/v1" + path, {
      ...init,
      credentials: "omit",
      redirect: "error",
    });
    const data = await response.json();
    if (!response.ok)
      throw Object.assign(new Error(data.message), {
        code: data.errorCode,
        status: response.status,
      });
    return data;
  }

  capabilities() {
    return this.request("/capabilities");
  }
  async printers() {
    return (await this.request("/printers")).printers;
  }

  /** 可选的只读状态查询。设备或驱动信息不足时返回 unknown。 */
  async printerStatuses() {
    return (await this.request("/printers?status=1")).printers;
  }

  /** 订阅独立的只读状态通道。取消订阅只关闭当前订阅，不干扰任务通信。 */
  subscribePrinterStatuses(display, disconnected) {
    let stopped = false;
    let socket;
    let timer;
    const failed = () => {
      if (stopped) return;
      stopped = true;
      clearTimeout(timer);
      socket?.close();
      disconnected();
    };
    import("./websocket.js").then(({ socketURL }) => {
      if (stopped) return;
      socket = new WebSocket(socketURL(this.endpoint, true));
      timer = setTimeout(failed, 10000);
      socket.onclose = failed;
      socket.onmessage = ({ data }) => {
        let snapshot;
        try { snapshot = JSON.parse(data); } catch { failed(); return; }
        if (snapshot.event !== "printers" || !Array.isArray(snapshot.printers)) { failed(); return; }
        clearTimeout(timer);
        if (!stopped) display(snapshot.printers);
      };
    }).catch(failed);
    return () => { stopped = true; clearTimeout(timer); socket?.close(); };
  }

  /** 释放纯 WS 模式的任务连接，业务页面可在退出时调用。 */
  close() { this.socketRequests?.close(); }

  /** jobId 由业务方在首次提交前生成并保存；传输失败后，应以同一个编号查询或重试。 */
  print({ jobId, printer, width, height, copies = 1, document }) {
    if (!(document instanceof Blob) || !jobId)
      throw new TypeError("请提供 Blob 文档和稳定的 jobId");
    return this.request("/jobs/" + encodeURIComponent(jobId), {
      method: "PUT",
      body: document,
      headers: {
        "Content-Type": document.type,
        "X-Printer": encodeURIComponent(printer),
        "X-Width-mm": String(width),
        "X-Height-mm": String(height),
        "X-Copies": String(copies),
      },
    });
  }
  status(jobId) {
    return this.request("/jobs/" + encodeURIComponent(jobId));
  }
}
