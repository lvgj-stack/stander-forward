import { fileURLToPath, URL } from 'node:url'
import { defineConfig, loadEnv } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd())
  const proxy = {
    // 默认同源代理到 naive-admin-go；设置 VITE_API_BASE_URL 时前端直连后端，此代理不会被用到
    '/api': {
      target: env.VITE_PROXY_TARGET || 'http://localhost:8085',
      changeOrigin: true,
      rewrite: (p: string) => p.replace(/^\/api/, ''),
    },
  }
  return {
    plugins: [vue()],
    resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
    // dev 与 preview 都监听所有网卡，局域网/服务器上可直接用 IP 访问
    server: { host: '0.0.0.0', port: 3200, proxy },
    preview: { host: '0.0.0.0', port: 3200, proxy },
    build: {
      chunkSizeWarningLimit: 1500,
      rollupOptions: {
        output: {
          manualChunks(id) {
            if (id.includes('echarts') || id.includes('zrender')) return 'echarts'
            if (id.includes('naive-ui')) return 'naive'
          },
        },
      },
    },
  }
})
