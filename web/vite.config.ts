import { defineConfig } from "vite"
import react from "@vitejs/plugin-react"
import { existsSync, readFileSync, writeFileSync } from "node:fs"
import { resolve } from "node:path"

// 每次构建都给 service worker 写入新的缓存标识，线上 sw.js 字节变化后浏览器才会触发更新检测
function stampServiceWorker() {
  return {
    name: "stamp-service-worker",
    closeBundle() {
      const file = resolve(process.cwd(), "dist/sw.js")
      if (!existsSync(file)) return
      const stamp = Date.now().toString(36)
      writeFileSync(file, readFileSync(file, "utf8").replace(/__SW_BUILD__/g, stamp))
    },
  }
}

const proxyTarget = process.env.BS_PROXY_TARGET || "http://127.0.0.1:4400"

export default defineConfig({
  plugins: [react(), stampServiceWorker()],
  server: { port: 5173, proxy: { "/api": proxyTarget, "/admin": proxyTarget } },
  build: {
    rollupOptions: {
      output: {
        // 把稳定依赖拆成可长期缓存的 vendor 块，首屏业务包不再被 Markdown / Radix 撑到 500 KB。
        manualChunks(id) {
          if (!id.includes("node_modules")) return
          if (/node_modules\/(react-markdown|remark-|unified|bail|trough|vfile|micromark|mdast|hast|unist|devlop|character-entities|decode-named-character-reference|comma-separated-tokens|estree-util|property-information|space-separated-tokens|style-to-js|style-to-object|html-url-attributes|zwitch|longest-streak|markdown-table|ccount|escape-string-regexp|parse-entities|stringify-entities|trim-lines|inline-style-parser|is-plain-obj|extend|@ungestalt)/.test(id)) return "markdown-vendor"
          if (id.includes("node_modules/@radix-ui/")) return "radix-vendor"
          if (id.includes("node_modules/lucide-react/")) return "icons-vendor"
          if (id.includes("node_modules/sonner/") || id.includes("node_modules/qrcode/")) return "ui-vendor"
          if (/node_modules\/(react|react-dom|scheduler)\//.test(id)) return "react-vendor"
        },
      },
    },
  },
})
