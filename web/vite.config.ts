import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// base 必须与网关挂载路径一致：后台通过 http://host/admin 访问。
export default defineConfig({
  base: "/admin/",
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      "/api": "http://127.0.0.1:8080",
    },
  },
  build: {
    // 构建产物直接输出到 Go 端 embed 目录，保持单二进制部署。
    outDir: "../internal/api/webui/dist",
    emptyOutDir: true,
  },
});
