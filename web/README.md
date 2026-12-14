# Web

React + TypeScript：`display` 提供展示端，`admin` 提供管理端，两者共享 `shared/` 的 API 类型与组件。

在 `web/` 目录运行：

```sh
npm ci
npm run dev
```

展示端访问 <http://localhost:5173/>，管理端访问 <http://localhost:5173/admin/>。`BACKEND_URL` 可指定开发代理的 Backend。构建使用 `npm run build`；API 变更后运行 `npm run gen:api`。

[开发约定](../docs/dev/project-layout.md)
