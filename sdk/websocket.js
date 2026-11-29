// 一个客户端复用一个请求连接。每个请求按 id 匹配回执，不在连接恢复后重发已提交的数据。
const connectTimeoutMs = 6000;
const replyTimeoutMs = 40000;

export function socketURL(endpoint, events = false) {
  const url = new URL(endpoint + "/v1/ws");
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  if (events) url.searchParams.set("events", "printers");
  return url;
}

export class SocketRequests {
  constructor(endpoint) {
    this.url = socketURL(endpoint);
    this.pending = new Map();
    this.sequence = 0;
  }

  connect() {
    if (this.ready) return this.ready;
    const socket = new WebSocket(this.url);
    this.socket = socket;
    this.ready = new Promise((resolve, reject) => {
      const timer = setTimeout(() => socket.close(), connectTimeoutMs);
      socket.onopen = () => { clearTimeout(timer); resolve(socket); };
      socket.onclose = () => {
        clearTimeout(timer);
        const error = new Error("WebSocket 连接已断开。已发送的任务请按原任务号查询回执。");
        reject(error);
        for (const request of this.pending.values()) request.reject(error);
        this.pending.clear();
        this.ready = null;
      };
      socket.onmessage = ({ data }) => {
        let reply;
        try { reply = JSON.parse(data); } catch { socket.close(); return; }
        const request = this.pending.get(reply.id);
        if (!request) return;
        if (reply.status >= 400) {
          request.reject(Object.assign(new Error(reply.data.message), {code:reply.data.errorCode, status:reply.status}));
        } else {
          request.resolve(reply.data);
        }
      };
    });
    return this.ready;
  }

  async request(path, init) {
    const method = init.method ?? "GET";
    if (!["GET", "PUT"].includes(method)) throw new TypeError("WS 支持 GET 查询及 PUT 提交");
    init.signal?.throwIfAborted();
    const socket = await this.connect();
    init.signal?.throwIfAborted();
    if (socket.readyState !== WebSocket.OPEN) throw new Error("WebSocket 尚未连接");
    const id = String(++this.sequence);
    const header = JSON.stringify({ id, path, headers: init.headers ? Object.fromEntries(new Headers(init.headers)) : undefined });
    // 文档沿用原始二进制字节；请求元数据与文件封装为同一个 WS 消息。
    const message = init.method === "PUT" ? new Blob([header, "\n", init.body]) : header;
    return new Promise((resolve, reject) => {
      const finish = (done, value) => {
        clearTimeout(timer);
        init.signal?.removeEventListener("abort", abort);
        this.pending.delete(id);
        done(value);
      };
      const abort = () => finish(reject, init.signal.reason);
      init.signal?.addEventListener("abort", abort, {once:true});
      const timer = setTimeout(() => finish(reject, new Error("等待回执超时，请按原任务号查询。")), replyTimeoutMs);
      this.pending.set(id, { resolve: value => finish(resolve, value), reject: error => finish(reject, error) });
      try { socket.send(message); } catch (error) { finish(reject, error); }
    });
  }
  close() { this.socket?.close(); }
}
