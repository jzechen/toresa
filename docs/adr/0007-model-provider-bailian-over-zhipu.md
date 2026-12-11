# 模型服务选型：百炼为 caption/score/generate 主力，否决智谱平替

日期：2026-12-11。背景：DashScope 控制台域名下线引发「要不要换免费平替」的评估；同时 qwen-vl-max 已于 2026-10-10 下线、wanx2.1-t2i-turbo 挂 2027-03-01 下线通知，config 三个 profile 反正必须改模型。基于两份调研（百炼现状、免费平替）与三方实测（同题样张 ×3、同图 caption/评分 ×2，2026-12-11）决策。

## 决定

- **caption / score → 百炼 qwen3-vl-plus**（OpenAI 兼容端点直连，实测 2–4s/次，caption 细节最丰富、评分带理由）
- **generate → 百炼 z-image-turbo**（实测质量第一且无水印）；百炼生图无 OpenAI 兼容 `/images/generations` 端点，走 ADR-0002 的 Adapter 机制接原生 messages 协议（`dashscope-image` Adapter，实现票落实）
- **否决智谱 BigModel 全系**，两条硬伤：① CogView 系（含付费 CogView-4）**强制「AI生成」可见水印**，`watermark: false` 实测无效——对改造工具的产出物是硬伤；② 免费 VLM（GLM-4.6V-Flash）实测**持续 429 过载**，4 轮重试 3 分钟内全部失败，不能当主力
- 硅基流动（Kolors 免费生图）未实测，留作 generate 的后备平替；OpenRouter 因国内直连不稳排除（本决策硬约束）

## Consequences

- config.yaml 三 profile 换模型 ID：caption/score → `qwen3-vl-plus`，generate → `z-image-turbo` + `adapter: dashscope-image`（Adapter 未实现前 generate 任务报错，属预期状态）
- 百炼 API key 走 `config.local.yaml`（git 隔离）；ADR-0006 落地后迁 MongoDB settings 热生效
- 智谱 key 已留存不入配置（`~/.config/toresa/zhipu.env`），仅作日后 fallback 候选；智谱免费 VLM 若要复用须接受 `<answer>` 标签清洗（thinking 模型）或等其过载缓解
- wan2.7-image（wan 系现款，支持 `watermark: false`、质量或优于 z-image-turbo）因需控制台手动开通未实测；z-image-turbo/wan2.7 单价官方公开文档均未列，实施票落地前在控制台确认成本
- toresa 生图产出物如遇厂商水印政策变化（尤其免费档），需重新评估
