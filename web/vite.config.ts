import { fileURLToPath, URL } from 'node:url'
import { defineConfig, loadEnv } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd())
  return {
    plugins: [vue()],
    resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
    server: {
      host: '0.0.0.0',
      port: 3200,
      proxy: {
        // 后端 naive-admin-go 的 CORS 未放行 Authorization 头，因此统一走同源代理
        '/api': {
          target: env.VITE_PROXY_TARGET || 'http://localhost:8085',
          changeOrigin: true,
          rewrite: (p) => p.replace(/^\/api/, ''),
        },
      },
    },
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
