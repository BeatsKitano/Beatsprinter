// 桌面和网页共用同一刷新节奏。间隔从上次查询结束算起，慢驱动也只会有一个请求在途。
const refreshIntervalMs = 5000;

export function watchPrinterStatus(read, display, isVisible) {
  let timer;
  let running = false;
  let requested = false;
  async function refresh() {
    clearTimeout(timer);
    if (document.hidden || !isVisible()) return;
    if (running) {
      requested = true;
      return;
    }
    running = true;
    try {
      let printers;
      try {
        printers = await read();
      } catch {
        // 查询失败时清除上次的在线提示，仍允许用户提交任务。
        printers = [];
      }
      if (!document.hidden && isVisible() && !requested) {
        display(new Map(printers.map(printer => [printer.id, printer])));
      }
    } finally {
      running = false;
      if (!document.hidden && isVisible()) {
        timer = setTimeout(refresh, requested ? 0 : refreshIntervalMs);
      }
      requested = false;
    }
  }
  document.addEventListener("visibilitychange", refresh);
  return refresh;
}
