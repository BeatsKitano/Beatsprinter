# Beatsprinter

<img src="frontend/icon.png" width="96" height="96" alt="Beatsprinter">

[中文](#中文) · [English](#english)

## 中文

Beatsprinter 是一款独立的开源浏览器打印助手。网站把 PDF、SVG 或 PNG 交给本地 Go 服务，用户在 Wails 桌面窗口查看本机任务。支持标签和普通文档，打印使用用户已配置的系统队列。

从 v0.1.8 起，每版均在 [GitHub Releases](https://github.com/BeatsKitano/Beatsprinter/releases) 提供 macOS Apple Silicon 压缩包、Windows x64 和 Windows ARM64 可执行文件和 SHA-256 清单。Windows 用户可在「设置 → 系统 → 系统信息」查看系统类型，ARM 处理器选择 ARM64，Intel / AMD 64 位处理器选择 x64。维护者在仓库根目录执行 `node scripts/release.mjs archive` 可下载并核对全部版本，原件按版本保存在 `dist/releases/`。

### 运行与构建

使用 **Go 1.27.4 和 Wails v3.1.0**。macOS 构建需要 Xcode 命令行工具，Windows 10/11 桌面界面需要 WebView2 Runtime。PDF 输入直接由 Go 处理；SVG 和 PNG 转 PDF 需要本机可用的 Chrome 或 Edge。桌面前端已嵌入程序。内置网页测试也随应用提供。

在已克隆的项目目录运行：

```sh
go version
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
go run .
```

将 Go 的二进制安装目录加入 PATH。用 Wails 构建当前平台应用：

```sh
# macOS
WAILS_EXP_USE_WAKE=1 wails3 build
```

```powershell
# Windows PowerShell
$env:WAILS_EXP_USE_WAKE = '1'
wails3 build
```

Wails 3.1 的 YAML 构建需要此开关，成功后可在构建日志的 Output 区找到产物。自行构建的应用供本地验证，面向用户分发时需要单独完成签名和平台验收。

关闭主窗口后，助手常驻托盘并继续处理打印任务。macOS 点菜单栏蓝鲸图标，选「打开 Beatsprinter」或「退出 Beatsprinter」。Windows 单击通知区域蓝鲸图标打开窗口，右键选择退出。退出助手会停止本地打印服务。

### 在助手中识别打印机和试打

打开桌面窗口即可看到系统发现的队列。更换或添加打印机后点击「刷新列表」。点击目标队列右侧的「打印测试页」会提交一份内置 PDF，包含中文、英文、日文、法文四行样本，每行依次印 5、7.5、10.5 pt（五号），另有 20 mm 标尺，无需打开浏览器。打印机列表按顺序编号。列表可见时在每次查询结束 5 秒后自动刷新连接提示，返回列表时立即查询。USB 可按设备身份核对，网络发现或共享服务只代表服务可见，驱动缺乏证据时显示「状态未知」。状态只做提示，任何状态均可选择和打印。新任务接单后，窗口和托盘会短暂显示蓝点，网页测试会跟随系统明暗外观。点开单条任务可查看来源、任务号和完整回执。下方「打印任务」默认显示最近 5 条，可点击「更多」查看至多 100 条。本地最多保留 100 条任务，包括进行中的任务；优先清理最早的终态回执。回执清理后，原去重期内（终态起 30 天）同号重试返回 HTTP 410，防止重复出纸。驱动纸型优先，60 × 40 mm 是测试内容尺寸。

启动时会向 GitHub 查询本项目的最新正式版本。在「设置 → 软件更新 → 检查更新」可随时重新检测，有新版时可打开 GitHub 下载页。更新检查使用公开 API，无需登录。

### 从浏览器打印第一张标签

1. 打开助手右上角「设置 → 网页测试」，设置在主窗口内打开，点击「返回」可回到列表。选择「网页测试」后默认浏览器会打开本机示例，无需 Node.js。
2. 设置中可查看服务状态、地址、端口、依赖和版本说明。打印 API 监听回环端口 17861，Demo 默认 17862，被占用时显示实际分配的端口。
3. 选择系统打印队列和四语 PDF 或 SVG，输入 1–100 的整数（默认 1），点击「打印标签」。点击「查询上次任务」可读取同一任务的回执。
4. 在助手中查看任务状态。若显示“请核对出纸”，先查看实物和系统队列，再决定是否补打。

打开「设置 → 网页集成说明 → 下载示例」，将 ZIP 解压并部署到网站的同一目录，通过 HTTP(S) 打开 index.html。复用其中的 `bindPrinterSelect(client, select)`，调用 `refresh()` 后即可按名称选择打印机并持续看到在线、离线或未知。组件卸载时调用 `dispose()`。

业务网站可直接导入 [浏览器 SDK](sdk/client.js)，集成方式见[完整示例](examples/demo.js)。助手运行期间，任何能连接到该回环服务的网站都可以枚举队列并提交任务。浏览器自身可能要求用户允许本地网络访问。

### 尺寸、清晰度与出纸

- 模板宽高使用毫米。助手优先采用目标驱动报告的纸型尺寸，无法取得尺寸时采用本单模板尺寸。内容左上对齐并按原尺寸合成，超出当前页的部分裁切，较大的页面留白。换卷后由用户在驱动中选择实际纸型，由设备处理间隙。
- macOS 将合成的 PDF 交给 CUPS。Windows 使用系统 PDF 渲染器按设备分辨率绘制后交给 GDI 驱动，当前上限为 600 DPI 和每页 2400 万像素。Windows 的最终提交包含栅格化。优先使用定稿 PDF 或自包含 SVG，中文小字建议使用系统已有字体或嵌入字体的 PDF。
- 同一来源用相同任务号和相同内容重试时复用回执。每个打印机队列按接单顺序提交，提交结果不确定时保留记录供人工核对。“已提交系统”表示系统队列已接单；实际张数、条码可读性和停在标签间隙的位置需用对应设备确认。

### 验证与贡献

本机有可枚举的打印队列和 Chrome 时，`BEATSPRINTER_DEMO_TEST=1 go test -run TestBrowserDemoRoundTrip .` 会在隔离数据库验证浏览器提交与查询，将最终驱动提交替换为测试回执。

`go test ./...` 检查重复提交、站点隔离、崩溃恢复和页面旋转。设置 `BEATSPRINTER_RENDER_TEST=1` 可运行真实浏览器离线渲染测试；安装 Poppler 的 `pdftoppm` 后还会测量 20 mm 标尺并检查裁切。测试均可在无实体打印机的环境运行。硬件兼容性应按操作系统、驱动、打印机和纸张组合记录。

## English

Beatsprinter is an independent, open-source browser print assistant. Websites send PDF, SVG or PNG documents to a local Go service. Users inspect jobs in a Wails desktop window. Labels and office documents print through the configured operating-system queues.

Starting with v0.1.8, each release on [GitHub Releases](https://github.com/BeatsKitano/Beatsprinter/releases) includes a macOS Apple Silicon ZIP, native Windows x64 and ARM64 executables, and SHA-256 checksums. Check **Settings → System → About → System type** on Windows to choose the matching download. Maintainers can run `node scripts/release.mjs archive` from a clone to download, verify and retain each version in `dist/releases/`.

### Run and build

Use **Go 1.27.4 and Wails v3.1.0**. Building on macOS requires Xcode Command Line Tools. On Windows 10/11, the desktop UI requires the WebView2 Runtime. PDF input is handled directly in Go. SVG and PNG conversion requires a locally installed Chrome or Edge. The desktop UI is embedded. The local browser demo is also bundled.

From a clone of this repository:

```sh
go version
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
go run .
```

Add the Go binary installation directory to PATH. To build for the current platform, run `WAILS_EXP_USE_WAKE=1 wails3 build` on macOS. On Windows PowerShell, set `$env:WAILS_EXP_USE_WAKE = '1'` and run `wails3 build`. Wails 3.1 requires the flag for YAML projects. The Output section lists the resulting application. Local builds are intended for evaluation. Distribution requires signing and platform acceptance testing.

Closing the window keeps the assistant running and processing print jobs. On macOS, click the whale in the menu bar and choose **打开 Beatsprinter** (Open) or **退出 Beatsprinter** (Quit). On Windows, click the notification area icon to reopen the window or right-click to quit. Quitting stops the local print service.

### Find printers and print a test page

Open the desktop app to see the queues discovered by the operating system. Refresh the list after adding or changing printers. Click **打印测试页** (Print test page) beside the intended queue to submit one built-in PDF with Chinese, English, Japanese and French samples at 5, 7.5 and 10.5 pt, plus a 20 mm ruler. Printers are numbered. While the list is visible, connection hints refresh five seconds after each check completes and immediately when the list becomes visible again. USB identity can confirm attachment. Network and shared service discovery alone cannot confirm a physical device is ready. Inconclusive status is shown as unknown. These hints do not affect selection or printing. A blue dot briefly pulses in the window and system tray when a new job is accepted. The web demo follows the system appearance. Select a job to expand its source, ID and receipt. The job list shows the latest five receipts; choose **更多** (More) to see up to 100. Storage is capped at 100 jobs, preserving active work and evicting the oldest terminal receipts. Within the 30-day deduplication window, retrying an evicted job returns HTTP 410 and does not print again. The test artwork is 60 × 40 mm and uses the driver-selected stock. This action works without opening a browser.

At startup, Beatsprinter checks the latest stable GitHub Release. Use **Settings → Software update → Check for updates** to check again and open the release page when an update is available. No account is required.

### Print from a browser

1. Open **设置 → 网页测试** (Settings → Web test) to launch the bundled demo in your default browser. Settings opens in the main window. Choose **返回** (Back) to return to your list. No Node.js installation is required.
2. Settings shows the running services, ports, dependencies and release notes. The API listens on loopback port 17861. The demo prefers port 17862 and displays its assigned port if that port is busy.
3. Choose an installed queue and the multilingual PDF or SVG sample. Enter 1–100 labels (default 1) and click **打印标签** (Print labels). The selected copies are submitted as a single job. Use the lookup button to check its receipt.
4. Check the job in the desktop app. If its outcome is uncertain, check the physical output and OS queue before deciding whether to reprint.

In Settings, open **网页集成说明** (Web integration) and choose **下载示例** (Download example). Extract the ZIP to a directory on your website and serve index.html over HTTP(S). Use `bindPrinterSelect(client, select)` and call `refresh()` to show printer names with automatically updated online, offline or unknown hints. Call `dispose()` when unmounting.

Integrate the [browser SDK](sdk/client.js) using the [working example](examples/demo.js). Any website that can reach the running local assistant can list queues and submit jobs. Browsers may ask permission for a secure website to access a local network service.

### Print behavior and verification

- Supply content dimensions in millimetres. The assistant composes content at its original size, aligned to the top left of the driver-selected page. Smaller pages clip content and larger pages leave whitespace. If the driver cannot report physical dimensions, the job uses its template dimensions. After a roll change, select the installed stock in the driver. Gap sensing belongs to the device.
- On macOS the composed PDF goes to CUPS. On Windows the system PDF renderer rasterizes pages for GDI at device resolution, capped at 600 DPI and 24 megapixels per page. Prefer final-form PDF or self-contained SVG. For small multilingual text, use installed fonts or a PDF with embedded fonts.
- The same origin, job ID and payload return the same job receipt. Each printer has its own FIFO submission queue. An interrupted submission is recorded as uncertain and requires operator review. OS queue acceptance and physical output are separate events.
- Run `go test ./...` for deduplication, origin isolation, recovery and rotated page geometry. Set `BEATSPRINTER_RENDER_TEST=1` to exercise the browser renderer offline. Installing Poppler's `pdftoppm` also enables a 20 mm ruler and clipping check. These tests use no physical printer. Verify sheet count, gap alignment and barcode readability on each supported hardware/driver combination.

### Project layout / 项目结构

| Path | 职责 | Purpose |
| --- | --- | --- |
| `main.go`, `frontend/` | 桌面窗口与任务查看 | Desktop UI and application lifecycle |
| `internal/bridge/` | 浏览器协议、持久化与队列 | Browser protocol, storage and dispatch |
| `internal/printing/` | PDF 合成与系统驱动适配 | Page composition and OS print adapters |
| `sdk/`, `examples/` | 浏览器客户端及可运行示例 | Browser SDK and runnable example |
| `build/`, `wails.yaml` | 应用图标及构建元数据 | Application icons and build metadata |

[贡献指南 / Contributing](CONTRIBUTING.md) · [Apache License 2.0](LICENSE)
