# toresa web（管理端 SPA）

toresa-shop 管理端前端：React + TypeScript + Vite（ADR-0005）。

## 开发

```bash
npm install
npm run dev   # http://localhost:5173，API 经 vite 代理到 http://localhost:9302
```

## 构建

```bash
npm run build   # tsc -b && vite build，产物在 dist/
```

## 现状（票 #29）

- 登录页：POST `/v1/collector/manager/admin/auth/login`，token + expiresAt 存 localStorage。
- 管理端壳：侧栏（终审 / 密钥设置 / 退出），页面占位，由后续票接入。
- 401 拦截：统一 fetch 封装收到 401 时清除会话并回到登录页。

业务端（采集 / 素材库 / agent）由后续票在同一 SPA 扩展；业务端路由保持匿名。
