// 用可控时钟模拟拔电、读取失败和重新开机；测试不调用驱动或发送打印任务。
import assert from "node:assert/strict";
import test from "node:test";
import { watchPrinterStatus } from "../frontend/printer-status.js";

test("可见时自动刷新，隐藏时暂停，慢查询不重叠或覆盖新的刷新请求", async t => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const page = new EventTarget();
  page.hidden = false;
  globalThis.document = page;
  t.after(() => { delete globalThis.document; });
  const readings = [];
  let calls = 0;
  let read = async () => [{ id: "usb", status: "online" }];
  const refresh = watchPrinterStatus(() => { calls++; return read(); },
    states => readings.push(states.get("usb")?.status || "unknown"), () => true);
  async function advance(ms) {
    t.mock.timers.tick(ms);
    await Promise.resolve();
  }

  await refresh();
  read = async () => [{ id: "usb", status: "offline" }];
  await advance(5000);
  read = async () => { throw new Error("驱动超时"); };
  await advance(5000);
  assert.deepEqual(readings, ["online", "offline", "unknown"]);

  page.hidden = true;
  page.dispatchEvent(new Event("visibilitychange"));
  await advance(30000);
  assert.equal(calls, 3);

  // 返回列表后立即查询。同一读数尚未返回时，多个刷新请求只合并为一次补查。
  let finish;
  read = () => new Promise(resolve => { finish = resolve; });
  page.hidden = false;
  page.dispatchEvent(new Event("visibilitychange"));
  await refresh();
  await refresh();
  await advance(15000);
  assert.equal(calls, 4);
  finish([{ id: "usb", status: "offline" }]);
  await Promise.resolve();
  read = async () => [{ id: "usb", status: "online" }];
  await advance(0);
  assert.deepEqual(readings, ["online", "offline", "unknown", "online"]);
  assert.equal(calls, 5);
});
