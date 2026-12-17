import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import path from 'node:path'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// 主 worktree 固定 5173（文档/惯例的主端口）；其他 worktree 按路径哈希分配
// 5174–5273，避免多 worktree 并行时抢占主端口或互相撞端口。
// strictPort：端口被占直接失败，不静默递增漂到别的端口。
function devPort(): number {
  try {
    const commonDir = execFileSync('git', ['rev-parse', '--path-format=absolute', '--git-common-dir'], {
      cwd: __dirname,
      encoding: 'utf8',
    }).trim()
    const mainRoot = path.dirname(commonDir)
    const repoRoot = path.resolve(__dirname, '..')
    if (repoRoot === mainRoot) return 5173
    const hash = createHash('sha1').update(repoRoot).digest().readUInt16BE(0)
    return 5174 + (hash % 100)
  } catch {
    return 5173
  }
}

// 开发期跨域不走 proxy：manager 的 CORS 中间件放行本机来源
// （back/cmd/manager/config.yaml server.corsOrigins 端口通配），前端直连 API_BASE。
export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    port: devPort(),
    strictPort: true,
  },
  resolve: {
    alias: {
      // shadcn/ui 组件约定用 "@/..." 引用 lib/utils 与相互之间
      '@': path.resolve(__dirname, './src'),
    },
  },
})
