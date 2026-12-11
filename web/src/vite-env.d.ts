/// <reference types="vite/client" />

interface ImportMetaEnv {
  /** manager API 地址；生产同源托管时留空走相对路径 */
  readonly VITE_API_BASE?: string
}

interface ImportMeta {
  readonly env: ImportMetaEnv
}
