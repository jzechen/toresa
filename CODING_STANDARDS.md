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
