// 队列清理只调用桌面桥。打开确认窗口时冻结序号上界，后台刷新列表不会扩大范围。
export function setupClearTasks(call, refresh) {
  const el = id => document.getElementById(id);
  const actions = el("printer-actions");
  const more = el("printer-more");
  const open = el("clear-tasks");
  const dialog = el("clear-dialog");
  const confirm = el("clear-confirm");
  const dismiss = el("clear-dismiss");
  const system = el("system-printers");
  const notice = el("clear-result");
  let through = null;
  let clearing = false;

  document.addEventListener("click", event => {
    if (actions.open && !actions.contains(event.target)) actions.open = false;
  });
  document.addEventListener("keydown", event => {
    if (actions.open && event.key === "Escape") {
      actions.open = false;
      more.focus();
      event.preventDefault();
    }
  });
  open.onclick = async () => {
    open.disabled = true;
    notice.textContent = "";
    try {
      const plan = await call("PreviewClearJobs");
      // 读取范围时用户可能已收起菜单或切换页面。
      if (!actions.open) return;
      actions.open = false;
      more.focus();
      through = plan.through;
      el("clear-count").textContent = "当前助手中有 " + plan.pending + " 个待打印任务、" +
        plan.history + " 条历史记录，另有 " + plan.submitting + " 个任务正在提交。";
      el("clear-error").textContent = "";
      dialog.showModal();
      dismiss.focus();
    } catch (error) {
      notice.textContent = "无法读取任务：" + String(error?.message || error);
    } finally {
      // 确认窗口打开后，原生模态会阻止后台点击。关闭时入口即可再次使用。
      open.disabled = false;
    }
  };
  dismiss.onclick = () => dialog.close();
  dialog.oncancel = event => { if (clearing) event.preventDefault(); };
  dialog.onclose = () => {
    if (!dialog.open) more.focus();
  };
  system.onclick = async () => {
    try { await call("OpenSystemPrinters"); }
    catch (error) { el("clear-error").textContent = String(error?.message || error); }
  };
  confirm.onclick = async () => {
    if (!through || clearing) return;
    clearing = true;
    confirm.disabled = dismiss.disabled = true;
    confirm.textContent = "正在清理…";
    try {
      const {local, system: result} = await call("ClearJobs", through);
      const lines = ["已取消 " + local.pending + " 个待打印任务，移除 " + local.history +
        " 条记录。系统已接受 " + result.canceled + " 个作业的取消请求。"];
      if (local.submitting) lines.push("仍有 " + local.submitting + " 个任务正在交给系统。请稍后再点清空或查看系统队列。");
      if (result.problems?.length) lines.push("系统队列需核对：" + result.problems.join("；"));
      notice.textContent = lines.join("\n");
      el("test-receipt").textContent = "";
      dialog.close();
      await refresh();
    } catch (error) { el("clear-error").textContent = String(error?.message || error); }
    finally {
      clearing = false;
      confirm.disabled = dismiss.disabled = false;
      confirm.textContent = "确认清空";
    }
  };
}
