// 使用临时回环端口和浏览器的加密随机源；这些检查不依赖助手或实体打印机。
import assert from "node:assert/strict";
import { once } from "node:events";
import test from "node:test";
import { webcrypto } from "node:crypto";
import { createDemoServer } from "../examples/server.mjs";
import { createJobId } from "../sdk/client.js";

test("普通 HTTP 网站可以生成稳定格式、互不相同的 UUID v4", t => {
  // 非安全上下文会保留 getRandomValues，但没有 randomUUID。
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, "crypto");
  Object.defineProperty(globalThis, "crypto", {
    value: { getRandomValues: webcrypto.getRandomValues.bind(webcrypto) }, configurable: true,
  });
  t.after(() => {
    if (descriptor) Object.defineProperty(globalThis, "crypto", descriptor);
    else delete globalThis.crypto;
  });
  const ids = new Set(Array.from({ length: 32 }, createJobId));
  assert.equal(ids.size, 32);
  for (const id of ids) assert.match(id, /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
});

test("示例的入口、模块和配置可携带查询串，未公开文件仍返回 404", async t => {
  const server = createDemoServer().listen(0, "127.0.0.1");
  t.after(() => new Promise(resolve => server.close(resolve)));
  await once(server, "listening");
  const url = "http://127.0.0.1:" + server.address().port;
  for (const [path, type] of [
    ["/?transport=ws", "text/html"], ["/index.html?transport=http", "text/html"],
    ["/demo.js?x=1", "text/javascript"], ["/connection.json?x=1", "application/json"],
  ]) {
    const response = await fetch(url + path);
    assert.equal(response.status, 200, path);
    assert.ok(response.headers.get("content-type").startsWith(type), path);
    await response.arrayBuffer();
  }
  assert.equal((await fetch(url + "/go.mod?x=1")).status, 404);
});

// 使用内存回执和浏览器同样的 Blob 验证同号重试。真实网页的丢包和连续点击另有 Chrome 集成验证。
test("原号重试保留提交时的设备、文档和份数，刷新仅恢复查询", async t => {
  const { PrintTask } = await import("../sdk/print-task.js");
  const saved = new Map();
  t.mock.method(globalThis, "fetch", () => { throw new Error("测试禁止加载网络资源"); });
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, "sessionStorage");
  Object.defineProperty(globalThis, "sessionStorage", { configurable: true, value: {
    getItem: key => saved.get(key) ?? null, setItem: (key, value) => saved.set(key, value),
  } });
  t.after(() => {
    if (descriptor) Object.defineProperty(globalThis, "sessionStorage", descriptor);
    else delete globalThis.sessionStorage;
  });
  let state;
  let lookupError;
  const sent = [];
  const queried = [];
  const client = {
    async print(request) {
      assert.equal(saved.get("job"), request.jobId);
      sent.push(request);
      if (sent.length === 1) throw new Error("回执丢失");
      return { id: request.jobId, state: "queued" };
    },
    async status(id) {
      queried.push(id);
      if (lookupError) throw lookupError;
      return { id, state };
    },
  };
  const task = new PrintTask("job");
  const options = { document: new Blob(["原文档"]), printer: "队列1", copies: 3, width: 60, height: 40 };
  await assert.rejects(task.start(client, options), /回执丢失/);
  const id = task.id;
  Object.assign(options, { document: new Blob(["替换的文档"]), printer: "队列2", copies: 1, width: 30, height: 20 });
  // 查询本身中断时不打印，即使用户明确按了重试。
  lookupError = new Error("连接中断");
  await assert.rejects(task.retry(client), /连接中断/);
  assert.equal(sent.length, 1);
  lookupError = Object.assign(new Error("无回执"), { status: 404, code: "not-found" });
  await task.retry(client);
  assert.equal(sent.length, 2);
  assert.equal(sent[0], sent[1]);
  assert.deepEqual([id, "队列1", 3, 60, 40, "原文档"],
    [sent[1].jobId, sent[1].printer, sent[1].copies, sent[1].width, sent[1].height, await sent[1].document.text()]);
  lookupError = null;
  state = "failed";
  await task.lookup(client);
  await task.retry(client);
  assert.equal(sent[2], sent[0]);
  state = "uncertain";
  await task.lookup(client);
  assert.equal(task.canRetry, false);
  await task.retry(client);
  assert.equal(sent.length, 3);
  const restored = new PrintTask("job");
  state = "failed";
  await restored.lookup(client);
  await restored.retry(client);
  assert.equal(restored.canRetry, false);
  assert.equal(sent.length, 3);
  assert.deepEqual([...new Set(queried)], [id]);
  await restored.start(client, options);
  assert.notEqual(restored.id, id);
  assert.equal(sent.at(-1).printer, "队列2");
});
