/// <reference types="vite/client" />

interface ImportMetaEnv {
  /** 控制面地址，如 https://api.example.com；留空则使用同源 /api 代理 */
  readonly VITE_API_BASE_URL?: string
  readonly VITE_PROXY_TARGET?: string
  /** 前端构建版本，web 镜像构建时注入 sha-xxx（spec 0008） */
  readonly VITE_APP_VERSION?: string
}
interface ImportMeta {
  readonly env: ImportMetaEnv
}
