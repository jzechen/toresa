import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// https://vite.dev/config/
export default defineConfig({
  plugins: [react()],
  server: {
    // 开发期把 API 请求代理到本机 manager（9302），生产由 manager 同源托管
    proxy: {
      '/v1/collector/manager': {
        target: 'http://localhost:9302',
        changeOrigin: true,
      },
    },
  },
})
