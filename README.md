# Beatsprinter

<img src="frontend/icon.png" width="96" height="96" alt="Beatsprinter">

[中文](#中文) · [English](#english)

## 中文

Beatsprinter 是一款独立的开源浏览器打印助手。网站把 PDF、SVG 或 PNG 交给本地 Go 服务，用户在 Wails 桌面窗口查看本机任务。支持标签和普通文档，打印使用用户已配置的系统队列。

从 v0.1.8 起，每版均在 [GitHub Releases](https://github.com/BeatsKitano/Beatsprinter/releases) 提供 macOS Apple Silicon 压缩包、Windows x64 和 Windows ARM64 可执行文件和 SHA-256 清单。Windows 用户可在「设置 → 系统 → 系统信息」查看系统类型，ARM 处理器选择 ARM64，Intel / AMD 64 位处理器选择 x64。维护者在仓库根目录执行 `node scripts/release.mjs archive` 可下载并核对全部版本，原件按版本保存在 `dist/releases/`。

### 图解：从安装到第一张打印任务

**1. 勾选打印机，点右上角「打印测试页」。** 在展开的设置中选择内容尺寸、填写每台张数，核对总张数后点击「开始打印」。点击「最近任务」列的时间可查看这台打印机的记录。图中设备和任务均为示例。

![桌面打印机表格显示勾选框、在线状态和最近任务时间，右上角可打印测试页](docs/images/desktop-printers.png)

![深色模式下展开一条打印记录，查看任务号、来源和回执](docs/images/printer-history.png)

**2. 在侧栏打开「网页集成」。** 默认示例是 TypeScript；也可选择 React、Vue 或原生 JavaScript。「下载示例」会把 SDK、类型声明、组件和样张保存为 ZIP。

![网页集成说明提供下载示例按钮、接入步骤与默认选中的 TypeScript](docs/images/integration-settings.png)

**3. 在侧栏打开「本地服务」，点「运行网页测试」。** 选择通信方式、打印机、标签尺寸、测试内容和张数，点「打印标签」。随后点「查询上次任务」查看回执。即使显示未知，也可以按所选打印机提交。

![本地服务显示测试网页的运行状态、停止按钮和主进程内存；图中为示例读数](docs/images/local-services.png)

![网页测试显示打印机选择、份数、打印和查询上次任务按钮](docs/images/browser-print.png)

<a id="print-protocol"></a>

### 网页如何与打印机通信 / How printing works

网页的 JavaScript 在用户浏览器内访问**同一台电脑**的打印助手。点击运行后，网页测试才监听回环端口（首选 `17862`）并提供示例页面；业务网站和示例页面都通过 `127.0.0.1:17861/v1` 提交任务。下图按一次打印操作从上到下阅读。

```mermaid
sequenceDiagram
    participant W as 网页 / Browser SDK
    participant A as 本机助手 / Local assistant
    participant D as 系统驱动 / OS spooler
    participant P as 打印机 / Printer
    W->>A: HTTP GET or WS query · /printers
    A-->>W: 打印机名称及 ID / Names and IDs
    alt 自动或 WS / Push
        W->>A: WS /v1/ws?events=printers
        A-->>W: 首次快照及后续变化 / Snapshots on change
    else HTTP 轮询 / Polling
        W->>A: GET /v1/printers?status=1
        A-->>W: online / offline / unknown
    end
    W->>A: HTTP PUT or WS binary · PDF / SVG / PNG
    Note over A: 持久化任务 / Save job locally
    A-->>W: 202 · 任务回执 / Receipt
    A->>D: 合成页面并提交 / Submit prepared document
    D->>P: 发送打印数据 / Deliver print data
    W->>A: HTTP GET or WS query · jobId
    A-->>W: 任务状态 / Job state
```

| 步骤 | 网页与助手交换什么 |
| --- | --- |
| 选择设备 | `GET /v1/printers` 返回设备 ID 和名称。额外的状态查询独立运行，用户可以直接点打印。 |
| 提交任务 | 网页先保存业务任务号，再通过 `PUT` 发送二进制文档。SDK 在请求头携带 MIME 类型、经过 URL 编码的打印机 ID（`X-Printer`）、毫米宽高（`X-Width-mm`、`X-Height-mm`）和份数（`X-Copies`）。 |
| 核对结果 | HTTP 202 表示助手已接单。`submitted` 表示系统打印服务已接收；实际出纸由驱动和设备完成。`uncertain` 时先核对实物和系统队列，再决定是否补打。 |

#### 选择通信方式

| SDK 配置 | 打印机列表、打印和回执 | 选择框中的连接状态 |
| --- | --- | --- |
| `auto`（默认） | HTTP | 优先 WS 推送。中断时用 HTTP 轮询，恢复连接后继续接收推送。 |
| `http` | HTTP | 仅使用 HTTP 轮询。 |
| `ws` | WS 长连接 | 通过独立的只读 WS 订阅状态，多个页面共享一次驱动检测。 |

```ts
import { Beatsprinter } from "./client.js";
import { bindPrinterSelect } from "./printer-status.js";

const client = new Beatsprinter({ transport: "ws" }); // 也可选 "http" 或 "auto"
const select = document.querySelector<HTMLSelectElement>("#printer");
if (select) {
  const picker = bindPrinterSelect(client, select);
  await picker.refresh();
  // 页面卸载时调用 picker.dispose() 和 client.close()。
}
```

网页测试的「通信方式」可直接切换。使用下载包自建 SDK 时，请将 `websocket.js` 放在 `client.js` 旁。有 CSP 的网站可在 `connect-src` 中允许 `http://127.0.0.1:17861` 和 `ws://127.0.0.1:17861`。浏览器或企业策略限制 WS 时可使用 HTTP。状态订阅建立后先收到完整快照，助手在有订阅者时每次采样完成约 5 秒后再读一次驱动，检测到变化即推送。中途断线可能丢失任务回执，请用原网站和原任务号查询；SDK 不会自动重发文档。

**直接使用 WS 协议。** 任务接口是 `ws://127.0.0.1:17861/v1/ws`。查询发送文本 JSON，例如 `{"id":"1","path":"/printers"}` 或 `{"id":"2","path":"/jobs/order-123"}`。打印时，一个二进制消息由 UTF-8 单行 JSON、一个 LF 字节和原始文档组成。JSON 中提供 `id`、`path: "/jobs/order-123"` 以及 `headers`，头字段与 HTTP 打印相同。回复为 `{id,status,data}`；`id` 只关联请求与回复，任务号在路径中。只读订阅地址是 `/v1/ws?events=printers`，推送格式为 `{event:"printers",printers:[...]}`。重连后重新取得完整快照。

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

关闭主窗口后，助手常驻托盘并继续处理打印任务。macOS 单击菜单栏的单色打印机图标，菜单首行显示当前安装版本。如需操作，可选「打开 Beatsprinter」或「退出 Beatsprinter」。Windows 单击通知区域蓝鲸图标打开窗口，右键选择退出。退出助手会停止本地打印服务。

![macOS 菜单栏图标示意：浅色和深色各展示空闲、接单两种状态](docs/images/macos-menu-bar.png)

### 在助手中识别打印机和试打

**手动清空任务。** 在桌面「打印机」页打开「更多（⋯）→ 清空任务」，核对范围后点「确认清空」。该操作涵盖所有打印机，会取消助手中尚未提交的任务、移除历史记录，并请求系统取消仍在队列中、归属可验证的助手作业。打开确认窗口后新收到的任务会保留。已经送进打印机的纸张可能继续出纸。旧版作业缺少可核实标识时，可点「查看系统队列」手动处理。只在桌面提供此操作。

![在打印机页预览清理范围并确认清空](docs/images/clear-tasks.png)

在侧栏选择「打印机」，勾选一台或多台设备，点右上角「打印测试页」，选择内容尺寸、填写每台张数（1–100），核对总张数后点击「开始打印」。每台选中设备按设定张数打印同一份四语 PDF，含中文、英文、日文、法文的 5、7.5、10.5 pt 字样及 20 mm 标尺。可选 80 × 100、60 × 40 和 40 × 30 mm，默认 60 × 40 mm、每台 1 张。连续点击单张测试时，助手逐次保存点击，同一台设备的同尺寸样张在相邻 2 秒内合并份数，从首击算起最多等待 4 秒。直接指定多张可立即派单。

列表可见时，连接提示在每次查询结束 5 秒后刷新。USB 设备可按身份核对，驱动信息不足时显示「未知」。在线、离线和未知均可勾选。接收新任务时，对应打印机行短暂亮起，窗口显示蓝点，macOS 菜单栏打印机旁的单色圆点短暂闪动，Windows 托盘显示蓝点。

点击某台打印机的「最近任务」时间，从窗口顶部展开该设备最多 10 条记录，点「完成」返回列表。记录按接单顺序倒序查看。展开记录可看到来源、任务号和回执。助手整体保留最近 100 条任务，优先清理最早的终态回执。终态起 30 天的去重期内，已清理的任务同号重试会返回 HTTP 410。

启动时会向 GitHub 查询本项目的最新正式版本。在「设置 → 软件更新 → 检查更新」可随时重新检测，有新版时可打开 GitHub 下载页。更新检查使用公开 API，无需登录。

### 从浏览器打印第一张标签

1. 在助手侧栏选择「本地服务 → 运行网页测试」，默认浏览器会打开本机示例，无需 Node.js。点击侧栏「打印机」可回到列表。
2. 设置中可查看服务状态、地址、端口、依赖和版本说明。打印 API 监听回环端口 17861，网页测试服务按需启动，首选 17862，被占用时显示实际分配的端口。测试结束后点「停止测试」释放端口，业务网站仍可打印。同页显示主进程当前及本次启动以来的峰值驻留内存（MiB），浏览器和渲染子进程单独计量。
3. 选择打印机及标签尺寸（80 × 100、60 × 40 或 40 × 30 mm），然后选择四语 PDF 或 SVG。默认尺寸为 60 × 40 mm。输入 1–100 的整数（默认 1），点击「打印标签」。点击「查询上次任务」可读取同一任务的回执。
4. 点击打印机行的「最近任务」查看回执。若显示“请核对出纸”，先查看实物和系统队列，再决定是否补打。

打开侧栏「网页集成 → 下载示例」，将 ZIP 解压并部署到网站的同一目录，通过 HTTP(S) 打开 index.html。复用其中的 `bindPrinterSelect(client, select)`，调用 `refresh()` 后即可按名称选择打印机并持续看到在线、离线或未知。组件卸载时调用 `dispose()`。

业务网站可直接导入 [浏览器 SDK](sdk/client.js)，集成方式见[完整示例](examples/demo.js)。**网站访问。** 默认关闭白名单，所有能连接本机服务的 HTTP/HTTPS 网站均可使用。要限制访问，打开「设置 → 网站访问」，勾选「启用网站白名单」，每行填写一个完整域名或 IP（例如 `erp.example.com`），点击「保存规则」。域名精确匹配，适用于 HTTP、HTTPS 和所有端口。子域名需单独填写，国际化域名请使用 ASCII/Punycode。开启且列表为空时拒绝所有网页；使用内置网页测试需列入 `127.0.0.1`。保存立即影响 HTTP、WS 任务和状态订阅，已接单的任务继续处理。桌面打印测试页始终可用。白名单基于浏览器发送的 Origin，不用于验证本机应用身份。浏览器和企业策略可能提示授权或阻止本地网络请求。业务网站应在目标浏览器验证连接，正式部署优先使用 HTTPS。

![在网站访问中启用白名单并保存业务域名](docs/images/website-access.png)

**提交与重试。** 首次提交前用 `createJobId()` 生成并保存任务号，连接中断时先查询同号回执。如果回执为 `failed`（提交前失败），可以用原任务号、原文档和相同参数重新提交。收到 `uncertain` 时应先核对系统队列及实际出纸，助手不会自动补打。单个网站同时最多有 8 个在途任务、32 MiB 正文和 6 条 WebSocket 连接。超过任务或请求限额时返回 429，队列持久化暂不可用时返回 503。稍后沿用原任务号查询或重试。

### 网页集成（TypeScript 优先）

从设置下载示例，保留包内相对目录。TypeScript、React 和 Vue 用户将文件放入现有项目的源码目录，例如 `src/beatsprinter/`；原生 JS 用户直接部署静态文件。框架示例沿用项目本身的构建工具。将样张 `testpage.pdf` 放入网站的公开目录（如 `public/testpage.pdf`），默认从 `/testpage.pdf` 加载。若部署到子目录，可使用 `connectPrintForm(form, "/erp/testpage.pdf")`，React 和 Vue 组件也接受 `sampleURL` 属性。

| 接入方式 | 在项目中使用 | 示例源码 |
| --- | --- | --- |
| **TypeScript** | 在表单挂载后调用 `connectPrintForm(form)`，卸载时调用返回的清理函数。SDK 和状态选择器附带 `.d.ts`。 | [表单逻辑](examples/integration/print-form.ts) |
| **React · TSX** | 导入下方组件并渲染 `<ReactPrint />`。组件使用 `useEffect` 管理连接和清理，支持 Strict Mode。 | [ReactPrint.tsx](examples/integration/ReactPrint.tsx) |
| **Vue 3 · TypeScript** | 在 `<script setup lang="ts">` 中导入组件，在模板中使用 `<VuePrint />`。挂载后连接，卸载时停止刷新。 | [VuePrint.vue](examples/integration/VuePrint.vue) |
| **原生 JavaScript** | 通过 HTTP(S) 打开包里的 `index.html` 即可使用。也可用 `<script type="module">` 引入 SDK 和选择器。 | [页面](examples/index.html) · [交互代码](examples/demo.js) |

**TypeScript 表单示例**（假设入口脚本位于 `src/`）

```html
<form id="print-form">
  <label>打印机 <select name="printer"></select></label>
  <button name="print" type="submit" disabled>打印测试页</button>
  <button name="retry" type="button" disabled>按原任务号重试</button>
  <button name="lookup" type="button">查询回执</button>
  <output name="receipt" aria-live="polite"></output>
</form>
```

```ts
import { connectPrintForm } from "./beatsprinter/integration/print-form";
const form = document.querySelector<HTMLFormElement>("#print-form");
if (form) {
  const disconnect = connectPrintForm(form);
  // 在业务页面的卸载回调中调用 disconnect()。
}
```

React 页面导入 `import ReactPrint from "./beatsprinter/integration/ReactPrint";`。Vue 页面导入 `import VuePrint from "./beatsprinter/integration/VuePrint.vue";`。两者都调用上面的 TypeScript 表单逻辑，打印按钮在用户点击时才提交。替换样张时，给 `client.print()` 传入业务文档的 Blob、毫米宽高和份数；首次提交前保存 `jobId`，用 `client.status(jobId)` 查询回执。三种连接状态都允许选择打印机。

### 尺寸、清晰度与出纸

- 准备文件支持单任务 128 MiB、运行中合计 384 MiB。超过额度时会返回提交前失败。助手重启后会回收专属目录中遗留的临时文件；正在被 Windows 驱动读取的页面会保留到释放后。
- 内容按输入毫米尺寸 1:1 打印；请求的宽高同时决定 PDF 页框与本单驱动页面。队列默认纸型不参与尺寸选择；份数独立提交，标签间隙由驱动及设备控制。
- macOS 将合成的 PDF 交给 CUPS。Windows 使用随助手分发的 PDFium 离线渲染器按设备分辨率准备页面，再交给 GDI 驱动，当前上限为 600 DPI 和每页 2400 万像素。可查看[渲染组件许可](frontend/print-licenses.txt)。Windows 的最终提交包含栅格化。优先使用定稿 PDF 或自包含 SVG，中文小字建议使用系统已有字体或嵌入字体的 PDF。
- 同一来源用相同任务号和相同内容重试时复用回执。每个打印机队列按接单顺序提交，提交结果不确定时保留记录供人工核对。“已提交系统”表示系统队列已接单；实际张数、条码可读性和停在标签间隙的位置需用对应设备确认。

### 验证与贡献

本机有可枚举的打印队列和 Chrome 时，`BEATSPRINTER_DEMO_TEST=1 go test -run TestBrowserDemoRoundTrip .` 会在隔离数据库验证浏览器提交与查询，将最终驱动提交替换为测试回执。

`go test ./...` 检查重复提交、站点隔离、崩溃恢复和页面旋转。设置 `BEATSPRINTER_RENDER_TEST=1` 可运行真实浏览器离线渲染测试；安装 Poppler 的 `pdftoppm` 后还会测量 20 mm 标尺并检查裁切。测试均可在无实体打印机的环境运行。硬件兼容性应按操作系统、驱动、打印机和纸张组合记录。

## English

Beatsprinter is an independent, open-source browser print assistant. Websites send PDF, SVG or PNG documents to a local Go service. Users inspect jobs in a Wails desktop window. Labels and office documents print through the configured operating-system queues.

Starting with v0.1.8, each release on [GitHub Releases](https://github.com/BeatsKitano/Beatsprinter/releases) includes a macOS Apple Silicon ZIP, native Windows x64 and ARM64 executables, and SHA-256 checksums. Check **Settings → System → About → System type** on Windows to choose the matching download. Maintainers can run `node scripts/release.mjs archive` from a clone to download, verify and retain each version in `dist/releases/`.

### Illustrated quick start

1. Select one or more printers, then click **打印测试页** (Print test page) in the upper-right corner to choose the content size and copies per device. Review the total and click **开始打印** (Start printing). Click a time in **最近任务** (Latest job) for that printer’s history. The screenshots use sample devices and jobs.

   ![Desktop printer list with checkboxes, connection hints, and latest job times](docs/images/desktop-printers.png)

2. In the sidebar, choose **网页集成** (Web integration). Choose TypeScript, React, Vue or JavaScript, then **下载示例** (Download example) to get the SDK, typed examples and sample PDF.

   ![Integration settings showing the download button and the TypeScript-first selector](docs/images/integration-settings.png)

3. Open **本地服务 → 运行网页测试** (Local service → Run web test), select a printer, choose the label size (80 × 100, 60 × 40 or 40 × 30 mm), document format and copy count, then click **打印标签** (Print). Use **查询上次任务** to check the receipt.

   ![Local service showing the running demo, Stop button and sample main process memory figures](docs/images/local-services.png)

   ![Browser demo with printer, document, copies, print button and receipt lookup](docs/images/browser-print.png)

**Communication.** Follow the [bilingual sequence diagram](#print-protocol) above. JavaScript in the user's browser calls the local API at `http://127.0.0.1:17861/v1`. Starting the demo opens a separate loopback port (normally 17862). Printer discovery and optional status checks are separate requests. The SDK sends a binary PDF, SVG or PNG with the selected printer ID, dimensions in millimetres and copies to `PUT /jobs/{jobId}`. HTTP 202 acknowledges local acceptance. To follow the job, use `GET /jobs/{jobId}` from the same origin. A submitted receipt means that the OS accepted the job. If the result is uncertain, check the OS queue and physical output before reprinting.

### Choosing HTTP or WebSocket

Choose a transport when creating the SDK client, for example `new Beatsprinter({ transport: "ws" })`. **Auto** (default) submits and looks up jobs over HTTP and prefers WebSocket status updates, temporarily polling HTTP when the stream is unavailable. **HTTP** uses HTTP for every operation. **WS** sends documents as individual binary messages and uses a persistent request socket for list and receipt queries. A separate read-only socket receives printer snapshots. Try each mode using the transport selector in the web demo.

The request endpoint is `ws://127.0.0.1:17861/v1/ws`. Send a text query such as `{"id":"1","path":"/capabilities"}` or a binary message consisting of one UTF-8 JSON header line (`id`, `path`, HTTP-style `headers`), LF, and the raw document. Responses contain `id`, `status` and `data`. Subscribe at `/v1/ws?events=printers` for an initial snapshot and changes. The helper samples the driver once for all active subscribers, waiting five seconds between samples. On reconnect the picker receives a fresh snapshot. Printing and receipt lookup use the same origin and job ID on both transports. After a lost reply, query that ID; the SDK does not replay the document. Dispose the picker and call `client.close()` when leaving the integration. Keep `websocket.js` next to `client.js` when copying the SDK.

### Run and build

Use **Go 1.27.4 and Wails v3.1.0**. Building on macOS requires Xcode Command Line Tools. On Windows 10/11, the desktop UI requires the WebView2 Runtime. PDF input is handled directly in Go. SVG and PNG conversion requires a locally installed Chrome or Edge. The desktop UI is embedded. The local browser demo is also bundled.

From a clone of this repository:

```sh
go version
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
go run .
```

Add the Go binary installation directory to PATH. To build for the current platform, run `WAILS_EXP_USE_WAKE=1 wails3 build` on macOS. On Windows PowerShell, set `$env:WAILS_EXP_USE_WAKE = '1'` and run `wails3 build`. Wails 3.1 requires the flag for YAML projects. The Output section lists the resulting application. Local builds are intended for evaluation. Distribution requires signing and platform acceptance testing.

Closing the window keeps the assistant running and processing print jobs. On macOS, click the monochrome printer in the menu bar to see the installed version on the first line. To open or quit the app, choose **打开 Beatsprinter** (Open) or **退出 Beatsprinter** (Quit). On Windows, click the notification area icon to reopen the window or right-click to quit. Quitting stops the local print service.

![macOS menu bar icon preview, showing idle and activity in light and dark appearances](docs/images/macos-menu-bar.png)

### Find printers and print a test page

Choose **打印机** (Printers) in the sidebar, select one or more devices, click **打印测试页** (Print test page), choose the content size and copies per printer (1–100), then click **开始打印** (Start printing). Each selected device receives one PDF with Chinese, English, Japanese and French samples at 5, 7.5 and 10.5 pt and a 20 mm ruler. Choose 80 × 100, 60 × 40 or 40 × 30 mm. The default is 60 × 40 mm and one copy per printer. Single-copy clicks for the same device and sample are saved immediately and combined when less than two seconds apart, for up to four seconds from the first click. An explicit multi-copy request is dispatched immediately.

Connection hints refresh five seconds after each check while the list is visible. A USB identity can confirm attachment. Where the driver provides insufficient evidence, the state is unknown. Printers in any state can be selected. When the assistant accepts a job, the corresponding printer row briefly lights up and the window shows a blue activity dot. The macOS menu bar printer pulses a monochrome dot that follows the system appearance. The Windows tray pulses a blue dot.

**Clear print tasks manually.** In the desktop Printers view, choose **更多（⋯）→ 清空任务** (More → Clear tasks), review the scope, then confirm. This covers all printers. It cancels pending assistant work, clears local history and asks the OS to cancel outstanding jobs that the assistant can identify as its own. Jobs accepted after the confirmation window opened are preserved. Pages already in the printer may still print. Use **查看系统队列** (View system queues) for older jobs whose ownership cannot be verified. This operation is available only in the desktop app.

![Desktop confirmation showing which print tasks will be cleared](docs/images/clear-tasks.png)

![A printer’s recent jobs in dark mode, with one receipt expanded](docs/images/printer-history.png)

Click the **最近任务** (Latest job) time to see up to ten of that printer’s most recently accepted jobs. The history sheet slides down from the top of the window. Expand a record for its origin, ID and receipt, then choose **完成** (Done) or press Esc. The assistant retains up to 100 jobs across all printers, preserving active work and evicting the oldest terminal receipts first. Within the 30-day deduplication window, retrying an evicted job returns HTTP 410.

At startup, Beatsprinter checks the latest stable GitHub Release. Use **Settings → Software update → Check for updates** to check again and open the release page when an update is available. No account is required.

### Print from a browser

1. Open **本地服务 → 运行网页测试** (Local service → Run web test) in the sidebar to launch the demo in your default browser. Choose **打印机** (Printers) to return to the list. No Node.js installation is required.
2. Settings shows the running services, ports, dependencies and release notes. The API listens on loopback port 17861. The demo opens port 17862 on demand, or another available loopback port. Select **停止测试** (Stop test) to release it. Business websites can continue printing. Local service also shows the main process’s current and lifetime peak resident memory in MiB. Browser and renderer child processes are excluded.
3. Choose an installed queue and the multilingual PDF or SVG sample. Enter 1–100 labels (default 1) and click **打印标签** (Print labels). The selected copies are submitted as a single job. Use the lookup button to check its receipt.
4. Click the printer’s latest job time in the desktop app to check the receipt. If its outcome is uncertain, check the physical output and OS queue before deciding whether to reprint.

In the sidebar, open **网页集成** (Web integration) and choose **下载示例** (Download example). Extract the ZIP to a directory on your website and serve index.html over HTTP(S). Use `bindPrinterSelect(client, select)` and call `refresh()` to show printer names with automatically updated online, offline or unknown hints. Call `dispose()` when unmounting.

Integrate the [browser SDK](sdk/client.js) using the [working example](examples/demo.js). **Website access.** By default all reachable HTTP(S) sites can print. To restrict access, open **Settings → 网站访问 (Website access)**, enable the allowlist, enter one exact hostname or IP per line, then save. Hosts cover HTTP and HTTPS on all ports. List subdomains separately and use ASCII/Punycode for international domains. An enabled empty list blocks every website. Add `127.0.0.1` to allow the built-in browser demo. Changes apply immediately to HTTP, WebSocket requests and status subscriptions. Accepted jobs continue and desktop test printing remains available. This setting checks the browser Origin and does not authenticate local applications. A browser or enterprise policy may prompt for or block local network access. Use HTTPS for production sites and verify the connection in your target browsers.

![Website access settings with a saved ERP domain](docs/images/website-access.png)

**Submission and retries.** Generate and save a stable ID with `createJobId()` before submitting. On a lost reply, look up the ID. A `failed` receipt indicates a pre-submission failure and can be retried with the same ID, document and options. For `uncertain`, reconcile the OS queue and physical output first. The assistant never replays an uncertain job. Each origin may hold up to eight active jobs, 32 MiB of queued documents and six WebSocket connections. Task and request limits return 429. Temporary storage outages return 503. Keep the original ID when querying or retrying later.

### Web integration (TypeScript first)

Download the example from Settings. Keep the archive layout and copy it under your project’s source tree (for example, `src/beatsprinter/`). React and Vue use your existing framework build. Copy `testpage.pdf` into your public assets directory (e.g. `public/testpage.pdf`), served by default at `/testpage.pdf`. For a subpath use `connectPrintForm(form, "/erp/testpage.pdf")` or the `sampleURL` component prop. The plain JavaScript example works directly over HTTP(S).

| Integration | Getting started | Source |
| --- | --- | --- |
| **TypeScript** | Bind a form after its DOM is ready using `connectPrintForm(form)`. Call its returned cleanup function on unmount. The SDK and printer selector ship with type declarations. | [Typed form, print and receipt lookup](examples/integration/print-form.ts) |
| **React · TSX** | Import the default export from `./beatsprinter/integration/ReactPrint` and render `<ReactPrint />`. The effect mounts the picker and cleans it up on unmount. | [React component](examples/integration/ReactPrint.tsx) |
| **Vue 3 · TypeScript** | Import the default export from `./beatsprinter/integration/VuePrint.vue` in `<script setup lang="ts">` and render `<VuePrint />`. The component uses mounted and unmounted hooks. | [Vue component](examples/integration/VuePrint.vue) |
| **Plain JavaScript** | Serve the extracted `index.html` from your site. Its ES module lists printers, submits PDF or SVG and checks the last receipt. | [HTML](examples/index.html) · [JavaScript](examples/demo.js) |

Use a select named `printer`, submit button named `print`, ordinary buttons named `lookup` and `retry`, and output named `receipt` in the TypeScript form. To print your own content pass a Blob, dimensions in millimetres and the copy count to `client.print()`. Save the job ID before submitting and use `client.status(jobId)` to reconcile a missing receipt. Online, offline and unknown are informational only.

### Print behavior and verification

- Content prints at its requested physical size. The requested width and height determine both the PDF page and the per-job driver page. Queue defaults do not determine the job size. Copies are submitted separately from page count; the driver and device handle label gaps.
- On macOS the composed PDF goes to CUPS. On Windows the bundled PDFium renderer prepares pages offline for GDI at device resolution, capped at 600 DPI and 24 megapixels per page. See the [renderer notices](frontend/print-licenses.txt). Prefer final-form PDF or self-contained SVG. For small multilingual text, use installed fonts or a PDF with embedded fonts.
- Temporary spool files have a 128 MiB per-job and 384 MiB aggregate budget. Going over budget fails during preparation. On restart the assistant reclaims abandoned files in its own spool directory, preserving pages still in use by a Windows print process.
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
