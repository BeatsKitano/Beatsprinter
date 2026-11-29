/** 无框架依赖的浏览器客户端。浏览器直接连接本地助手，服务端按 Origin 区分任务。 */
export class Beatsprinter {
  constructor({ endpoint = "http://127.0.0.1:17861" } = {}) {
    this.endpoint = endpoint;
  }

  async request(path, init = {}) {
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
