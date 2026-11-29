import http from "node:http";
import { pathToFileURL } from "node:url";
import { readFile } from "node:fs/promises";
// 仅发布示例页面和 SDK；避免静态服务器意外暴露源码、Git 元数据或用户文件。
const files = new Map([
  ["/", ["./index.html", "text/html"]],
  ["/index.html", ["./index.html", "text/html"]],
  ["/samples/100x80.pdf", ["../internal/bridge/samples/100x80.pdf", "application/pdf"]],
  ["/samples/40x30.pdf", ["../internal/bridge/samples/40x30.pdf", "application/pdf"]],
  ["/testpage.pdf", ["../internal/bridge/testpage.pdf", "application/pdf"]],
  ["/printer-status.js", ["../frontend/printer-status.js", "text/javascript"]],
  ["/theme.js", ["../frontend/theme.js", "text/javascript"]],
  ["/style.css", ["../frontend/style.css", "text/css"]],
  ["/icon.png", ["../frontend/icon.png", "image/png"]],
  ["/icons.svg", ["../frontend/icons.svg", "image/svg+xml"]],
  ["/demo.js", ["./demo.js", "text/javascript"]],
  ["/websocket.js", ["../sdk/websocket.js", "text/javascript"]],
  ["/print-task.js", ["../sdk/print-task.js", "text/javascript"]],
  ["/client.js", ["../sdk/client.js", "text/javascript"]],
]);
export function createDemoServer() {
  return http.createServer(async (req, res) => {
    // 路由只使用路径部分，让通信方式选择和静态资源的版本查询参数均可保留。
    const pathname = req.url.split("?", 1)[0];
    if (req.method === "GET" && pathname === "/connection.json") {
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end("{}");
      return;
    }
    const resource = files.get(pathname);
    if (req.method !== "GET" || !resource) {
      res.writeHead(404);
      res.end();
      return;
    }
    try {
      const data = await readFile(new URL(resource[0], import.meta.url));
      res.writeHead(200, {
        "Content-Type": resource[1] + "; charset=utf-8",
        "Cache-Control": "no-store",
      });
      res.end(data);
    } catch {
      res.writeHead(500);
      res.end();
    }
  });
}

// 模块也用于无纸路由测试，直接运行时才占用示例端口。
if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  createDemoServer().listen(17862, "127.0.0.1", () => console.log("浏览器示例：http://127.0.0.1:17862"));
}
