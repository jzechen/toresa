# i18n：Accept-Language 后端翻译 + 前端语言包，无 URL 语言前缀

日期：2026-12-14。背景：toresa-shop 需要支持中英文。此前全部用户可见文案硬编码：前端 25 个源文件内嵌中文，后端 errcode 的 stringer 文本中英混杂地充当响应 `msg`。语言决策、文案来源与翻译位置是 API 契约层面的选择，事后更换成本高（涉及前端路由结构、响应体语义、缓存键），故立此 ADR。

## 决定

- **语言决策无 URL 前缀**：SPA 由 manager 同进程托管、无 SSR/SEO 基建，语言不入路由（不做 `/en/...`）。默认中文；前端在 header 右上角提供「中/EN」切换，偏好存 localStorage（key `toresa.lang`），缺失或不支持时回退中文。URL 前缀方案被否决：需要为搜索引擎收录时再改判（届时后端托管层与路由需联动，见 Consequences）。
- **文案唯一来源是语言包**：前端 `web/src/locales/{zh,en}.json`（react-i18next，单 namespace）；后端 `back/pkg/manager/utils/lang/locales/{zh,en}.json`（go-i18n，键为 errcode 常量名等稳定标识）。代码内字符串不再充当用户文案——errcode stringer 的 `String()` 回归纯开发者标识（常量名，禁止 linecomment 当文案，那会改变 `String()` 输出并让翻译键漂移）。
- **后端按 Accept-Language 翻译接口文案**：`lang.Middleware()` 协商语言并存 Localizer 入请求上下文，注册顺序先于任何写响应文案的中间件；错误响应收口在 `middleware.ErrorHandler` 与 `response` 包，按 errcode 键查语言包翻译 `msg`；未注册语言包中间件时回退 errcode 常量名（防御路径）。
- **错误文案权威在后端**：前端不按 errcode 自行翻译接口错误，直接展示响应 `msg`（仅网络层/超时等拿不到响应的错误在前端本地化），避免两处翻译漂移。agent 会话中 LLM 产出的内容不进语言包——内容语言由 prompt 与用户输入决定，属内容而非接口文案。
- **键位一致性有门禁**：前端 `bun run check:locales`（脚本比对两份 JSON 键集合，挂 `make test-web` 与 CI web job）+ 后端 Go 单测（语言包键集合一致、且覆盖全部 errcode 常量，新错误码漏翻译即红）。

## 备选与否决理由

- **URL 语言前缀（`/en/` 路由）**：SEO/分享场景的标配，但本项目无搜索引擎收录诉求，付路由与托管回退的复杂度无回报。
- **前端按 errcode 映射错误文案**：响应 `msg` 已翻译时是重复建设，且键位一致性无法借后端门禁保障。
- **后端手写 `map[lang]map[key]string`**：errcode 持续增加、插值需求（如确认卡有效期分钟数）会很快超出手写能力，go-i18n 成本低。
- **TOML/YAML 语言包**：go-i18n 支持，但前端用 JSON，统一格式减少心智负担。

## Consequences

- **接口契约变化**：响应 `msg` 从固定英文（`"Success"`、errcode stringer 文本）变为随 `Accept-Language` 变化的翻译文本；按 `msg` 字符串做断言的旧客户端/测试需改按 `code` 字段判断（`code` 语义不变）。
- **双语言包需同步维护**：前端与后端各持 zh/en 两份，语义上不必键位对齐（键空间不同：前端是页面文案，后端是接口文案），但各自内部的 zh/en 必须同步——由上述两道门禁保障。
- **改为 URL 前缀的改判成本**：需动 SPA 路由、manager 的 SPA 托管回退逻辑、语言偏好存储三处，语言包本身可复用。
- **CheckError 的 msg 参数仍是技术标识**（如 `"validate"`）：它更像模块/阶段标识而非面向用户的文案，暂不翻译；若未来要面向用户展示校验细节，应改为 errcode + 参数，而非翻译该字符串。
