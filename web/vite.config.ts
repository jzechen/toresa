import path from 'node:path'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// 开发期跨域不走 proxy：manager 的 CORS 中间件已放行 http://localhost:5173
// （back/cmd/manager/config.yaml server.corsOrigins），前端直连 API_BASE。
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      // shadcn/ui 组件约定用 "@/..." 引用 lib/utils 与相互之间
      '@': path.resolve(__dirname, './src'),
    },
  },
})
