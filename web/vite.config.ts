import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// 开发期跨域不走 proxy：manager 的 CORS 中间件已放行 http://localhost:5173
// （cmd/manager/config.yaml server.corsOrigins），前端直连 API_BASE。
export default defineConfig({
  plugins: [react()],
})
