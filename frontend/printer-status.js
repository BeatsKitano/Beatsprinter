// 桌面和网页共用同一刷新节奏。间隔从上次查询结束算起，慢驱动也只会有一个请求在途。
const refreshIntervalMs = 5000;

export function watchPrinterStatus(read, display, isVisible, signal) {
  let timer;
  let running = false;
  let requested = false;
  async function refresh() {
    clearTimeout(timer);
    if (signal?.aborted || document.hidden || !isVisible()) return;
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
      if (!signal?.aborted && !document.hidden && isVisible() && !requested) {
        display(new Map(printers.map(printer => [printer.id, printer])));
      }
    } finally {
      running = false;
      if (!signal?.aborted && !document.hidden && isVisible()) {
        timer = setTimeout(refresh, requested ? 0 : refreshIntervalMs);
      }
      requested = false;
    }
  }
  document.addEventListener("visibilitychange", refresh, { signal });
  signal?.addEventListener("abort", () => clearTimeout(timer), { once: true });
  return refresh;
}

// 给业务网页的原生 select 绑定打印机和连接提示。刷新列表与查询状态分别执行，
// 状态查询只修改文字；SPA 在组件卸载时调用 dispose 释放计时器与事件监听。
export function bindPrinterSelect(client, select) {
  const lifetime = new AbortController();
  let revision = 0;
  const usePush = client.transport !== "http" && typeof client.subscribePrinterStatuses === "function";
  let fallback = !usePush;
  let stopStream;
  let retry;
  let latest;
  const visible = () => select.isConnected && select.options.length > 0;
  function display(statuses) {
    for (const option of select.options) {
      option.text = option.dataset.name + " · " + (statuses.get(option.value)?.statusLabel || "未知");
    }
  }
  const poll = watchPrinterStatus(() => client.printerStatuses(), display,
    () => fallback && visible(), lifetime.signal);

  function stopWatching() {
    clearTimeout(retry);
    stopStream?.();
    stopStream = undefined;
    latest = undefined;
  }
  function refreshStatus() {
    if (!usePush) { poll(); return; }
    if (document.hidden || !visible() || lifetime.signal.aborted) { stopWatching(); return; }
    if (latest) display(latest);
    if (stopStream) return;
    clearTimeout(retry);
    stopStream = client.subscribePrinterStatuses(printers => {
      fallback = false;
      latest = new Map(printers.map(p => [p.id, p]));
      display(latest);
    }, () => {
      stopWatching();
      display(new Map());
      fallback = client.transport !== "ws";
      if (fallback) poll();
      if (!document.hidden && !lifetime.signal.aborted) retry = setTimeout(refreshStatus, refreshIntervalMs);
    });
  }
  if (usePush) document.addEventListener("visibilitychange", refreshStatus, {signal:lifetime.signal});
  lifetime.signal.addEventListener("abort", stopWatching, {once:true});
  return {
    async refresh() {
      const current = ++revision;
      const printers = await client.printers();
      if (lifetime.signal.aborted || current !== revision) return select.options.length;
      const previous = select.value;
      select.replaceChildren(...printers.map(({ id, name }) => {
        const option = new Option(name + " · 未知", id);
        option.dataset.name = name;
        return option;
      }));
      if (printers.some(p => p.id === previous)) select.value = previous;
      refreshStatus();
      return printers.length;
    },
    dispose() { lifetime.abort(); },
  };
}
