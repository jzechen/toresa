# CODING_STANDARDS

Review 阶段执行的规则（实现阶段不加载）。来源：spec-1 code-review 实抓的 bug 沉淀。

## 测试

1. **测试与 .vscode 任务/launch 配置不得硬编码机器特定路径或主机地址**。依赖外部服务的测试用 testcontainers；确需外部实例的用环境变量开关并默认 skip（先例：`TORESA_TEST_MONGO`、`TORESA_TEST_DRIVE`）。.vscode 的平台差异（compose 命令、socket 路径、testcontainers 环境变量）用 `windows`/`osx` 分支表达，不得顶格写死单机值（曾因顶格写死 macOS Colima 路径导致 Windows 环境整体不可用）。审查任何新增测试与 tasks/launch 配置的地址、路径字面量时执行此规则。

## 错误处理

2. **每个新增 errcode 与每个返回 errcode 的调用点，必须有对应的 HTTP 状态码映射**。`errcode.ServerErr`/`DBErr` 映射 5xx，`NotFound`/`Conflict` 等映射 4xx；新增错误码后确认 gin 中间件的映射分支覆盖（曾出现 ServerErr 掉入 400 分支、把服务端故障报成客户端错误的 bug）。存储/依赖不可用时必须返回 5xx，不得 400。

## 数据模型

3. **内联（`bson:",inline"`）结构体与被内联结构体不得声明重复的 bson key**。重复 key 由驱动静默决定取值方（外层优先），被遮蔽方恒为零值，driver 升级或字段重排会静默翻转语义。审查涉及 inline 的模型改动时逐 key 核对。

4. **以 int64 形式存储的位运算值（如感知哈希）必须有"无值"哨兵语义**（当前约定：phash=0 表示无指纹），所有查询过滤必须排除哨兵值，不得用 `null` 判断（Mongo 数值 0 与 null 不同）。

## 并发与任务

5. **可重试的任务必须幂等**：重试不得产生重复记录（依赖唯一索引兜底）或孤儿副作用（对象存储 key 必须确定性生成，重试复写同一对象）；任务状态变更前先持久化任务记录，插入失败不得把实体留在中间状态。

## 仓库任务配置

6. **tasks.json 的 shell 命令 flag 一律空格传值（`-c x`），不得用 `-c=x` 形式，也不得依赖引号存活**。PowerShell（5.x 与 7 实测一致）把裸 `-c=x` 在 `=` 处拆开，程序收到空 flag 值 + 裸位置参数；且 VSCode 经 `pwsh -Command` 裸 token 传输任务文本时会剥掉引号，引号包裹救不了（实抓 bug：`run: manager` 在 Windows 必然起不来）。CI 对此有 grep 检查；审查 .vscode 改动时同样核对（launch.json 的 args 是 dlv 直传数组、不经 shell，不受此限）。

## 外部 IO

7. **外部 HTTP 响应体的读取必须限界并探测超限，不得静默截断**。所有对外的响应体（模型服务返回、图片/文件下载、第三方代理）用 `io.LimitReader` 等机制设上限，且读 `limit+1` 字节判定超限——超限按 5xx 语义报错，不得把截断内容当正常数据返回（实抓 bug：源文件代理截断 20 MiB 后仍返回 200 + 图片 Content-Type，网格渲染坏图无任何错误迹象；生图适配器无界 `ReadAll` 可被异常端点打爆内存）。审查涉及响应体读取的改动时核对此规则；无 linter 覆盖，属人工评审点。

## 外部 Provider 请求形状

8. **仅被测试替身验证过的 Provider 请求字段形态，必须在 `docs/integrations/<provider>.md` 落「真机核对项」并标注依据来源（官方文档 / 官方源码推导 / 假设）**。Provider 端点（OpenAI 兼容层、Gradio、供应商私有 HTTP）的字段形态只对着 httptest fake 跑绿不代表真实端点接受（实抓 bug：`input_audio` 发了 `data:;base64,` 空 MIME data URI，OpenAI 兼容规范要求裸 base64 + 独立 format 字段，fake 接受而真实 DashScope 端点大概率全量 4xx）。审查涉及 generation/adapter 与外部 API 客户端的改动时核对：每个仅靠 fake 断言的请求形状，要么有官方一手材料背书并在代码注释引用，要么有核对项文档；两者皆无即为发现。

## 测试装配

9. **测试装配期解耦进程级共享单例，测试修复的 diff 不得触及生产路径**。测试引擎构造期共享的进程级单例（限流器、缓存、连接池等）会让用例经由单例互相污染，产生按用例顺序漂移的偶发失败（实抓：共享限流桶 10/s 突发 100，高频轮询用例累计耗尽配额后偶发 429）——装配期解耦或显式重置。核验「测试期修复」时的红线：对限流/中间件/配置等生产路径做定向 diff 必须为零。审查涉及测试引擎/夹具装配的改动时核对此规则。
