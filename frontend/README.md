# DrawPilot Frontend

DrawPilot 的 Next.js 工作台：提供登录、个人知识库入口、对话式绘图和可编辑的 Draw.io 画布。

## 本地开发

```bash
cp .env.local.example .env.local
npm ci
npm run dev
```

打开 `http://localhost:3000`。默认配置为：

```dotenv
NEXT_PUBLIC_API_BASE_URL=/api/v1
DRAWPILOT_BACKEND_ORIGIN=http://127.0.0.1:8091
```

浏览器只访问同源 `/api/v1`，Next.js 开发服务器转发到 Go 后端。因此认证 Cookie 与本地跨域策略保持一致。不要在 `NEXT_PUBLIC_*` 变量中放置 API Key、JWT 密钥或其他敏感信息：这些变量会暴露给浏览器。

## 验证

```bash
npm test
npm run build
```

完整的启动步骤、后端配置和 RAG 说明见仓库根目录 [README](../README.md)。
