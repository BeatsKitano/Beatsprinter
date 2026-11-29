// 在样式表加载前恢复外观，避免夜间模式启动时先闪出白色背景。
// 保存的是用户选择的模式，跟随系统时每次都读取操作系统的当前外观。
(() => {
  const key = "beatsprinter.theme";
  const system = window.matchMedia("(prefers-color-scheme: dark)");
  let mode = "system";
  try {
    // 网页示例固定跟随浏览器的系统偏好；桌面才恢复手动选择。
    const saved = document.documentElement.hasAttribute("data-system-theme") ? null : localStorage.getItem(key);
    if (saved === "dark" || saved === "light") mode = saved;
  } catch {
    // WebView 存储不可用时，当前窗口仍然可以切换外观。
  }
  function apply() {
    const dark = mode === "dark" || (mode === "system" && system.matches);
    document.documentElement.dataset.appearance = dark ? "dark" : "light";
  }
  apply();
  system.addEventListener("change", apply);
  document.addEventListener("DOMContentLoaded", () => {
    const group = document.getElementById("theme-switch");
    if (!group) return;
    group.querySelector('input[value="' + mode + '"]').checked = true;
    group.addEventListener("change", (event) => {
      mode = event.target.value;
      apply();
      try {
        localStorage.setItem(key, mode);
      } catch {
        // 存储受限时保留本次运行的选择。
      }
    });
  });
})();
