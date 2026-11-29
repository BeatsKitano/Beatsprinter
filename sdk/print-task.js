import { createJobId } from "./client.js";

// 示例只把编号留在标签页中，原始文档和参数保留到页面关闭。刷新后仅查询回执。
export class PrintTask {
  constructor(key) {
    this.key = key;
    this.id = sessionStorage.getItem(key);
    this.original = null;
    this.state = null;
  }

  get canRetry() {
    return !!this.original && (this.state === null || this.state === "failed");
  }

  // 上次接单或实际出纸尚未核实时，再次创建独立任务须由用户明确选择。
  confirmNew() {
    if (!this.id || (this.state !== null && this.state !== "uncertain")) return true;
    return window.confirm(`原任务 ${this.id} 的打印结果尚待核对。确认新建另一笔任务并打印吗？`);
  }

  async start(client, options) {
    const jobId = createJobId();
    sessionStorage.setItem(this.key, jobId);
    this.id = jobId;
    // Blob 的内容不可变。保留首次点击时的设备、纸型和份数，重试时不再读取表单或下载文件。
    this.original = Object.freeze({ ...options, jobId });
    return this.#submit(client);
  }

  async #submit(client) {
    this.state = null;
    const job = await client.print(this.original);
    this.state = job.state;
    return job;
  }

  async lookup(client) {
    if (!this.id) throw new Error("本标签页还没有提交任务");
    try {
      const job = await client.status(this.id);
      this.state = job.state;
      if (job.state === "submitted" || job.state === "uncertain") this.original = null;
      return job;
    } catch (error) {
      // 服务端已淘汰回执时也释放原文档，避免去重期过后重发旧任务。
      if (error.status === 410) this.original = null;
      throw error;
    }
  }

  async retry(client, signal) {
    if (!this.canRetry) return this.lookup(client);
    // 回执丢失时，先确认助手是否已经接单。仅在未找到任务或提交前失败时重发原请求。
    try {
      const job = await this.lookup(client);
      if (job.state !== "failed") return job;
    } catch (error) {
      if (error.status !== 404 || error.code !== "not-found") throw error;
    }
    signal?.throwIfAborted();
    return this.#submit(client);
  }
}
