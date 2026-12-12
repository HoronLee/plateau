import path from "node:path"
import tailwindcss from "@tailwindcss/vite"
import { tanstackRouter } from "@tanstack/router-plugin/vite"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vite"

const rmProxyTarget = process.env.CONSOLE_RM_PROXY_TARGET ?? "http://127.0.0.1:20030"
const idProxyTarget = process.env.CONSOLE_ID_PROXY_TARGET ?? "http://127.0.0.1:20000"
const cloudRunProxyTarget = process.env.CONSOLE_CLOUDRUN_PROXY_TARGET ?? "http://127.0.0.1:20050"

export default defineConfig({
  plugins: [
    tanstackRouter({
      target: "react",
      autoCodeSplitting: true,
    }),
    react(),
    tailwindcss(),
  ],
  resolve: {
    alias: {
      "@": path.resolve(__dirname, "./src"),
    },
    dedupe: ["@horonlee/plateau-utils", "@servora/proto-utils", "react", "react-dom"],
  },
  server: {
    host: "0.0.0.0",
    port: 20042,
    strictPort: true,
    proxy: {
      "/v1/cloudrun": {
        target: cloudRunProxyTarget,
        changeOrigin: true,
      },
      "/v1/resourcemanager": {
        target: rmProxyTarget,
        changeOrigin: true,
      },
      "/userinfo": {
        target: idProxyTarget,
        changeOrigin: true,
      },
    },
  },
  preview: {
    host: "0.0.0.0",
    port: 20042,
    strictPort: true,
  },
})
