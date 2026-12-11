# 调研：Tauri 2.0 web/桌面/移动复用方案（issue #9）

- 日期：2026-12-11
- 关联：issue #9、ADR-0005（React + TS + Vite web 先行 + Tauri 2.0 后置套壳）
- 调研方式：一手来源（tauri.app 官方文档与博客、tauri-apps/tauri 与 tauri-apps/plugins-workspace 源码及 issue/release、tauri-apps/tauri-action README），均于 2026-12-11 实际抓取核实。注：本次调研环境中 WebSearch 工具不可用，未引用二手博客，全部结论出自官方来源。

---

## 结论摘要

**判定：成立但有注意点。**

"web 先行、后置套壳"路线对 toresa 成立：toresa 前端是纯静态 SPA + Go/gin REST 后端，大部分功能不需要本地/原生能力，这正是 Tauri 复用模式代价最小的场景。Tauri 2.0 移动端自 2024-10 GA 后经过 2 年多迭代（最新 2.13，2026-11-28）已可用，但桌面/移动端的支持矩阵、CI 签名和 iOS 内存行为仍有一批需要在排期时预留的注意点（见下）。**没有发现需要推翻 ADR-0005、提前调整技术栈的信号**；需要提前做的只有一件小事：前端里所有 `invoke` 调用保持集中封装 + 可条件化，其余全部可以推迟到真正做壳的时候。

### 五个问题的简答

1. **移动端成熟度**：iOS/Android 支持是 Tauri 2.0 stable（2024-10-02）的核心 GA 特性，此后持续活跃改进（2.13 仍在修 Android 16/17 兼容、加 iOS 能力），但官方从未宣称移动端开发体验与桌面持平；已知最大坑是 iOS WebKit 内容进程因内存压力被杀导致白屏（2026-03 起有官方自动恢复兜底）。
2. **SPA 复用工作量**：给现有 Vite 项目加 Tauri 是官方文档化路径（`@tauri-apps/cli` + `tauri init` 生成 src-tauri），前端代码核心改动只有"invoke 调用条件化 + dev server 加 TAURI_DEV_HOST"；history 路由模式在生产壳内可用（Tauri 对未命中路径回退 index.html）。
3. **构建管线差异**：`tauri build` 先跑 `beforeBuildCommand`（就是同一个 `vite build`，复用同一 dist）再做 Rust 编译与打包；桌面三平台各需对应 runner + Rust 工具链，iOS 只能 macOS runner + Xcode + 证书，Android 可任意 runner + JDK/Android SDK；纯 web 部署则完全不需要 Rust。
4. **移动端限制**：官方插件中 updater、global-shortcut、single-instance、window-state、autostart、cli、localhost、positioner、process 等在移动端完全不可用；clipboard/dialog/fs/shell/opener 在移动端为 partial（仅文本、无文件夹选择、仅应用目录、仅 open URL）；社区插件支持参差，需逐个查证。
5. **同仓库双产出**：单一 Vite 项目 + src-tauri，`frontendDist` 指向同一个 `dist`；纯 web 部署 = `vite build` + gin 静态服务（无 Rust 依赖），Tauri 壳消费同一个 dist，代码上不需要分支，只需 `window.__TAURI_INTERNALS__` 探测 + 条件化 invoke。

### 最重要的 3 条注意点

1. **插件可用性是"按端裁剪"而非"全端一致"**：移动端没有 updater（只能走应用商店更新）、process 插件不可用；dialog 无文件夹选择器、fs 仅限应用目录。toresa 的"批量导出"功能如果依赖 fs/dialog 在移动端会出现能力降级——做移动端时需要为导出走分享面板（opener/移动专属方案）或后端打包下载的替代路径。
2. **iOS 图片密集 UI 的内存风险是真实存在过的问题**：WKWebView 的 WebContent 进程在内存压力/后台切换时会被系统终止，表现为 webview 白屏无响应（issue #14371，2025-10 报告）；Tauri 已在 2026-03 合并自动重载兜底（PR #14523）。toresa 的大量缩略图网格必须配虚拟列表 + 服务端缩略图 + `loading="lazy"`，不能把原尺寸图直接铺到网格里。
3. **移动 CI/签名成本要提前计入**：tauri-action 的移动构建官方标注 EXPERIMENTAL（只产 apk/ipa 产物，不自动上传商店）；iOS 需要 Apple Developer 账号 + macOS runner + 证书，Android 需要 keystore。相比之下"web 先行"阶段的 CI 只需 Node，无需 Rust——这个差异是路线的后置收益，不用提前付。

---

## 各问题详查

### 1. Tauri 2.0 的 iOS/Android 支持成熟度

**GA 状态**：Tauri 2.0 stable 于 2024-10-02 发布，移动支持是发布核心特性之一（博客原文："A very much awaited part of this release is the mobile operating system support"）。同一篇博客坦承两点：移动端官方插件"not all of the official plugins are supported"；开发体验"not completely happy about the developer experience at the moment but are actively improving"；且当时 tauri-action 尚不支持移动构建。
来源：https://tauri.app/blog/tauri-2.0/

**2024-10 之后的迭代（到 2026-12）**：主线版本已到 tauri v2.13.0（2026-11-28），release note 显示移动端仍在高频修复与增强，例如 2.13 中：
- Android 16 预测性返回手势适配（back 回调仅在 webview 可回退或注册了监听时接管，来源同 release）；
- `tauri android dev` 修复 Android 17 真机访问开发服务器需 `ACCESS_LOCAL_NETWORK` 权限的问题（#16651）；
- 新增 `app > androidTauriProtocolHostname`（凭证自动填充 + Digital Asset Links）、`RunEvent::ActivityRequested`（前台服务保活后重建 Activity）、iOS `set_badge_count` 等移动 API。

这既说明移动端受官方持续投入（对路线是利好），也说明设备系统版本演进（Android 16/17、iOS 新版）仍会不断产生新兼容问题（对"移动端排期要留 buffer"是依据）。
来源：https://github.com/tauri-apps/tauri/releases/tag/tauri-v2.13.0 、https://tauri.app/blog/tauri-2.13/

**平台/版本基线**（源码核实）：
- iOS deployment target：13.0（默认值，可覆盖）——crates/tauri-utils/src/build.rs：`with_ios(&std::env::var("IPHONEOS_DEPLOYMENT_TARGET").unwrap_or_else(|_| "13.0".into()))`。https://github.com/tauri-apps/tauri/blob/dev/crates/tauri-utils/src/build.rs
- Android minSdk 21 / compileSdk 36（tauri 主 crate）——https://github.com/tauri-apps/tauri/blob/dev/crates/tauri/mobile/android/build.gradle.kts

**WebView 运行时**：iOS/macOS 用系统 WKWebView（随 OS 更新，旧 OS 不再收 WebKit 安全修复）；Android 用系统 Android WebView（Chromium 内核，多数设备经 Play 更新，但 WebView provider 可被设备厂商替换/用户切换，运行时版本取决于设备当前 provider——即存在一定碎片化，Tauri 不捆绑任何 WebView）。
来源：https://tauri.app/reference/webview-versions/

**已知坑（截至 2026-12）**：
- **iOS 内容进程被杀 → 白屏**：issue #14371 "[bug] iOS webview becomes blank and unresponsive when resuming from the background"（2025-10），根因是 WKWebView 的 WebKit content process 因内存压力/后台化被 OS 终止。修复 PR #14523（fix #14371，2025-11 提出，2026-03 合并）：内容进程终止时自动重载 webview（带 3 次/10 秒限流防循环），并暴露 `on_web_content_process_terminate` 自定义钩子。对图片密集应用（toresa）这条是直接相关的历史案例。
  https://github.com/tauri-apps/tauri/issues/14371 、https://github.com/tauri-apps/tauri/pull/14523
- iOS 多窗口此前缺失，2025 年已补（feat #12142，含 learn 文档 mobile-multiwindow）。https://github.com/tauri-apps/tauri/issues/12142
- 开发体验：移动 hot reload/HMR 官方支持（`tauri ios dev` / `tauri android dev`），但真机调试要求设备与开发机同网、dev server 绑定 `TAURI_DEV_HOST`，iOS 真机还要 `--host`；官方明确提醒内置开发服务器无加密，不应在不可信网络使用。调试：iOS 用 Safari Web Inspector（Xcode），Android 用 chrome://inspect。https://tauri.app/develop/

**代码签名与上架**（官方要求，均为硬性）：
- iOS/上架 App Store：必须加入 Apple Developer Program，且必须配置 iOS 代码签名；可用 `tauri ios build -- --open` 交给 Xcode archive。
- Android/Google Play：需要 Play Console 开发者账号 + 代码签名 keystore，用 `tauri android build -- --aab` 产 AAB 上传。
来源：https://tauri.app/distribute/app-store/ 、https://tauri.app/distribute/google-play/ 、https://tauri.app/distribute/sign/ios/ 、https://tauri.app/distribute/sign/android/

### 2. 同一 React SPA 复用为桌面/移动壳的实际工作量

**接入方式**：官方文档支持两种路径——`npm create tauri-app`（脚手架新项目）与给现有项目手动加壳（Manual Setup）：`npm install -D @tauri-apps/cli` → `npx tauri init`，回答 app 名称、web assets 位置（指向 Vite 的 `dist`）、dev server URL（Vite 默认 `http://localhost:5173`）、dev/build command。生成 `src-tauri/`（Rust 工程 + 移动工程壳），不动前端代码结构。`create-tauri-app` 的 React+Vite 模板会"开箱即用"地配好移动 dev server；手动接入的现有项目需要自己在 `vite.config` 加 `server.host = process.env.TAURI_DEV_HOST`（真机 HMR 需要）。
来源：https://tauri.app/start/create-project/ （Manual Setup (Tauri CLI) 一节）、https://tauri.app/develop/

**前端代码需要改动多少**（toresa 场景的评估）：
- **核心改动只有 invoke 条件化**：浏览器环境没有 Tauri 注入的内部对象，直接调用 `@tauri-apps/api` 的 `invoke` 会失败。官方没有发布正式的 `isTauri` API；官方文档在测试/mocking 一节直接使用 `window.__TAURI_INTERNALS__` 作为探针（可作探测依据）。对 toresa 的含义：业务端/管理端大部分功能走 REST，不碰 invoke 即零改动；凡是碰 Tauri API 的代码集中到一个 adapter 层，用 `('__TAURI_INTERNALS__' in window)` gate 即可。
  来源：https://tauri.app/develop/Tests/mocking/ （spyOn(window.__TAURI_INTERNALS__, 'invoke')）
- **路由 history 模式**：React Router `BrowserRouter` 在 Tauri 生产壳内可用——Tauri 生产资源处理器对未命中的路径依次回退 `path.html`、`path/index.html`、`index.html`（源码 crates/tauri/src/manager/mod.rs 的 asset fallback 逻辑），`tauri://localhost`（iOS/macOS，2.13 起统一带尾斜杠）下不会 404。纯 web 部署侧的 SPA 回退则由 gin 静态服务负责，与 Tauri 无关。
  来源：https://github.com/tauri-apps/tauri/blob/dev/crates/tauri/src/manager/mod.rs
- **开发期 HMR 配置**：vite `server.host`/`hmr.host` 绑 `TAURI_DEV_HOST`。来源：https://tauri.app/develop/

**结论**：复用工作量 = 一个 src-tauri 工程 + 一个条件化 invoke adapter + vite config 两行，前端 UI/状态/路由代码预计零改动。属于"低工作量、低风险"项。

### 3. 与纯 web 部署的构建管线差异

- **纯 web**：`vite build` → 静态 `dist/`，gin 静态托管。任何 CI runner，只需要 Node。无 Rust、无签名、无打包。
- **Tauri**：`tauri build` 先执行 `tauri.conf.json > build > beforeBuildCommand`（通常就是 `npm run build`，即同一个 `vite build`，产出同一个 dist），随后进入 Rust 编译与平台打包。因此 Tauri 管线**是**纯 web 管线的超集，不是替代：前端构建步骤完全共享。
- **CI 矩阵需求**（官方示例工作流，docs/distribute/Pipelines/github.mdx）：
  - 桌面：Windows（windows runner）、macOS（macos runner；x64 与 aarch64 可用 `--target` 交叉或分别构建）、Linux（ubuntu runner + webkit2gtk 等系统依赖）；均需 Rust 工具链（dtolnay/rust-toolchain + swatinem/rust-cache 是官方推荐缓存）。
  - Android：官方建议 ubuntu runner（`tauri-action` 的 `mobile: "android"` 在所有 runner 可用），需 JDK + Android SDK；签名 keystore 自备。
  - iOS：**只能 macOS runner**（需 Xcode）；需 Apple 证书/描述文件。
  来源：https://tauri.app/distribute/pipelines/github/
- **tauri-action 现状**（tauri-action README，2026-12 核实）：桌面构建 GA；移动构建通过 `mobile` 输入开启，README 明确标注 "EXPERIMENTAL"，且 "the action does not upload the app to the App Store or Play Store"，只把 apk/ipa 作为 release/artifact 上传，并提醒 "plain .ipa files are generally useless"（未签名 ipa 基本无用）。iOS/Android 支持被描述为 "considered experimental"。
  来源：https://github.com/tauri-apps/tauri-action
- **对 toresa 的含义**：web 部署 job 与 Tauri 构建 job 在 CI 里是并列的独立 job（共享同一个前端构建步骤），可以在 monorepo 用 paths 过滤避免互不必要地触发。移动端签名的密钥管理（Apple 证书、Android keystore）是纯 web 阶段完全没有的新增运维成本。

### 4. 已知限制：移动端插件生态（官方支持矩阵）

以下矩阵直接提取自 tauri-apps/plugins-workspace 各插件 Cargo.toml 的 `package.metadata.platforms.support`（官方文档站 tauri.app/plugin/ 的矩阵即由此生成，2026-12 核实），支持级别 full / partial / none：

| 插件 | Android | iOS | 说明 |
|---|---|---|---|
| updater | none | none | 移动端无应用内更新（走应用商店） |
| global-shortcut | none | none | |
| single-instance | none | none | |
| window-state | none | none | |
| autostart | none | none | |
| cli | none | none | |
| localhost | none | none | |
| positioner | none | none | |
| process | none | none | 注意：移动端连 process 插件都不可用 |
| clipboard-manager | partial | partial | 仅纯文本读写 |
| dialog | partial | partial | 不支持文件夹选择器 |
| fs | partial | partial | 默认仅限应用目录 |
| shell | partial | partial | 仅允许 `open` URL |
| opener | partial | partial | 仅允许 `open` URL |
| deep-link | partial | partial | 必须在 config 注册，不支持运行时动态注册 |
| http / log / notification / os / persisted-scope / sql / store / stronghold / upload / websocket | full | full | |
| barcode-scanner / biometric / geolocation / haptics / nfc | full | full | 移动专属能力 |

来源：https://github.com/tauri-apps/plugins-workspace （plugins/*/Cargo.toml）、https://tauri.app/plugin/

**要点**：
- toresa 需要重点关注的降级项：批量导出（fs + dialog 在移动端受限，需改为分享面板或后端打包下载）；如果将来做桌面自动更新，updater 只在桌面端可用（纯 web 部署天然自带"更新"，不受影响）。
- 社区插件（awesome-tauri 等）的移动支持参差不齐，官方矩阵不覆盖；采用任何社区插件前需逐个验证 Android/iOS 目标。官方博客也长期呼吁社区补移动端插件。

### 5. 纯 web 部署与 Tauri 部署的代码分支策略（同仓库双产出）

**推荐做法（官方机制原生支持）**：单一 main 分支 + 单一 Vite 工程 + `src-tauri/`。
- `tauri.conf.json > build`：`beforeDevCommand`/`beforeBuildCommand` 指向 npm 脚本，`devUrl` 指向 5173，`frontendDist` 指向 `../dist`。`tauri build` 消费的就是 `vite build` 产出的同一个 `dist`，并把它嵌入二进制；`vite build` 本身对"要不要 Tauri"零感知。
- **纯 web 部署完全不需要 Rust 工具链**：Tauri 相关物只有 npm devDependency（`@tauri-apps/cli`，仅在被调用时运行）与 src-tauri 目录（不被 web job 触碰）。web CI job 只装 Node 依赖跑 `vite build`。
- **Tauri 是否要求 dist 里有 index.html**：生产壳按 index.html 回退逻辑加载（见第 2 节源码），Vite 产物天然满足，无需特殊处理。
- **代码层面的"分支"只在运行时**：`('__TAURI_INTERNALS__' in window)` 探测 + 条件化调用（见第 2 节），不需要 git 分支或单独的构建变体；如果将来需要微调（如仅 Tauri 环境显示某个入口），用同一探测变量做条件渲染即可。
- **CI 编排**：web job（Node only）与 tauri 桌面矩阵 job、移动 job 分开定义；web job 永远跑，Tauri job 可按 tag/paths 触发。这与 ADR-0005 的"后置套壳"顺序吻合：先上 web job，套壳工作全部增量追加，不回头改 web 管线。

---

## 补充：图片密集 UI 在移动 WebView 的内存表现

- 没有官方公开的"WKWebView 单页内存上限"数字（WebKit 不公开该硬限制；社区普遍反馈 iOS 上单个 WebContent 进程在约 1GB 量级会被系统终止，此为社区经验值、无一手来源，仅供参考）。
- 一手证据链：WKWebView 的 content process 会被 OS 因内存压力终止 → Tauri issue #14371（2025-10，"iOS webview becomes blank and unresponsive"）→ 官方修复 PR #14523（2026-03 合并，自动重载 + 限流）。这说明：(a) 该风险真实存在且官方已给出兜底；(b) 兜底是"重载页面"，对用户表现为状态丢失，不能替代内存治理。
- 对 toresa 的建议（无论最终是否套壳都应做，web 端同样受益）：网格用虚拟列表；服务端生成缩略图（manager 出多尺寸），网格只加载缩略图；`loading="lazy"` + 解码并发控制；批量导出走后端打包，避免前端拼大图。
  来源：https://github.com/tauri-apps/tauri/issues/14371 、https://github.com/tauri-apps/tauri/pull/14523

---

## 来源清单

官方文档（tauri.app，2026-12-11 抓取）：
1. Tauri 2.0 发布公告：https://tauri.app/blog/tauri-2.0/
2. Tauri 2.13 博客：https://tauri.app/blog/tauri-2.13/
3. 插件总览与支持矩阵页：https://tauri.app/plugin/
4. 开发文档（含移动 dev/HMR/调试）：https://tauri.app/develop/
5. 创建项目/手动接入现有项目：https://tauri.app/start/create-project/
6. GitHub Actions 管线：https://tauri.app/distribute/pipelines/github/
7. App Store / Google Play 上架：https://tauri.app/distribute/app-store/ 、https://tauri.app/distribute/google-play/
8. 代码签名（iOS / Android / 桌面各端）：https://tauri.app/distribute/sign/ios/ 、https://tauri.app/distribute/sign/android/
9. WebView 版本说明：https://tauri.app/reference/webview-versions/

Tauri GitHub（gh API 实查）：
10. tauri v2.13.0 release notes（移动相关改动）：https://github.com/tauri-apps/tauri/releases/tag/tauri-v2.13.0
11. issue #14371（iOS webview 白屏）：https://github.com/tauri-apps/tauri/issues/14371
12. PR #14523（内容进程终止自动重载，fix #14371）：https://github.com/tauri-apps/tauri/pull/14523
13. issue #12142（iOS 多窗口，2025 已实现）：https://github.com/tauri-apps/tauri/issues/12142
14. 生产资源 index.html 回退逻辑：https://github.com/tauri-apps/tauri/blob/dev/crates/tauri/src/manager/mod.rs
15. iOS deployment target 13.0：https://github.com/tauri-apps/tauri/blob/dev/crates/tauri-utils/src/build.rs
16. Android minSdk 21 / compileSdk 36：https://github.com/tauri-apps/tauri/blob/dev/crates/tauri/mobile/android/build.gradle.kts
17. 官方插件平台支持矩阵（各插件 Cargo.toml `metadata.platforms.support`）：https://github.com/tauri-apps/plugins-workspace
18. tauri-action README（mobile: EXPERIMENTAL）：https://github.com/tauri-apps/tauri-action
19. 官方插件 mocking 文档（`__TAURI_INTERNALS__` 探测依据）：https://tauri.app/develop/Tests/mocking/
