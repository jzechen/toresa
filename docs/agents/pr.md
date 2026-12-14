# Pull request 约定

PR 正文固定四段结构（先例见 PR #43 / #55）。用 `gh pr create --title ... --body`（heredoc）创建。

## 正文模板

```markdown
## Summary
做了什么 + 怎么落的（worktree 并行/逐票合并等落地方式一段带过）。大改动附目录树代码块。

## Evidence
客观验证结果：跑过哪些门禁（make check / make test 等）与真实结论、平价/回归门禁的具体核实方式、code-review 发现已修复等。写实际跑出来的东西，不写预期。

## Merge Danger
**Door:** two-way（整体可 revert）
**Blast Radius:** 影响面（repo-wide / 限某模块）
合并后行为变化逐条列出：部署需要的新配置（如 `server.webRoot`）、旧 URL/调用方受影响点、已知未验证项（如真实端点冒烟）、新引入依赖的问题（如 npm audit 漏洞数）。没有就写"无"。

Closes #<issue>

🤖 Generated with [Claude Code](https://claude.com/claude-code)
```

## 规则

- 关联的票一律用 `Closes #N` 行（合并自动关票）；不写 "Fixes" 混用。
- commit message 结尾带 `Co-Authored-By: Claude Code <noreply@anthropic.com>`。
- Merge Danger 是必填段：宁可列出"尚未验证"，也不省略——PR 评审者靠这段决定合并顺序与回滚预案。
