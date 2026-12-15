# _legacy/

**此目录被 Go 工具链忽略**（`_` 前缀目录不参与 `go build ./...`），存放仓库改名（`WeiboSpiderGo` → `github.com/jzechen/toresa`）时未完成迁移的旧代码。

- `_legacy/cmd/spider/`：微博爬虫入口
- `_legacy/pkg/scrapy_rules/`：colly 采集规则

**为什么隔离**：这些代码依赖旧项目的 `config.Conf` 全局 viper 与 `mdb.FindAll/Update` 等符号，迁移到新模块结构时未同步移植，导致 `go build ./...` 长期失败。隔离后主线构建恢复绿色。

**恢复路径**：如需重新启用爬虫，把文件移回 `back/cmd/spider/` 与 `back/pkg/manager/scrapy_rules/`，将旧 import（`WeiboSpiderGo/pkg/...`）改写为新模块路径，并补齐缺失的依赖符号。git 历史（`main` 分支）中亦有原始位置可考。
