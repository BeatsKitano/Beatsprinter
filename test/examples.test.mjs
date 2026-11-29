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
