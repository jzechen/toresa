# toresa-shop 正式启动：双端形态与 React+TS+Vite web 先行、Tauri 后置

toresa-shop 正式启用，拆分为两个前端：**管理端**（密钥/Provider Profile 配置、终审裁决）与**业务端**（采集/改造全链路操作、全过程 assets 查看、批量导出、AI agent 对话）。技术栈选型 React + TypeScript + Vite 构建 SPA，**web 端先行交付**，桌面/移动端由 Tauri 2.0 复用同一 SPA 套壳后置引入；后端沿用 manager（Go/gin）REST 并扩展，不另起后端服务。否决 Flutter（Dart 新语言、web 端图片网格体验弱）与独立后端（单用户阶段运维成本不值）。

## Considered Options

- Flutter 单代码库四端：渲染性能天花板，但 Dart 全新语言 + web DOM 体验弱
- Vue 3 + Tauri：跨端路线与 React 方案相同，生态备选（若实施者更熟 Vue 可等价替换）
