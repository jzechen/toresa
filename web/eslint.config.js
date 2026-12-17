// ESLint flat config：tsc 之外的前端守门（spec 不引入前端测试框架，lint 不是
// 测试框架）。核心是 react-hooks 规则——stale closure / 缺依赖是本仓库页面
// 轮询式数据流的真实风险；typescript-eslint 只做类型无关的语法层检查
//（类型正确性由 `bun run build` 的 tsc --noEmit 负责CI 已有）。
import js from '@eslint/js'
import globals from 'globals'
import reactHooks from 'eslint-plugin-react-hooks'
import tseslint from 'typescript-eslint'

export default tseslint.config(
  { ignores: ['dist', 'node_modules'] },
  {
    files: ['**/*.{ts,tsx}'],
    extends: [js.configs.recommended, ...tseslint.configs.recommended],
    plugins: { 'react-hooks': reactHooks },
    rules: {
      ...reactHooks.configs.recommended.rules,
      // 服务端状态已收口到 TanStack Query；页面仍保留少量同步本地视图态的
      // effect（如查询结果驱动本地气泡/勾选），该规则要求的事件驱动重构超出取舍范围
      'react-hooks/set-state-in-effect': 'off',
    },
    languageOptions: {
      ecmaVersion: 2022,
      globals: globals.browser,
    },
  },
)
