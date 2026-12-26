import { memo, useState } from "react"
import ReactMarkdown from "react-markdown"
import remarkGfm from "remark-gfm"
import { copyText } from "../utils"

function CodeBlock({ lang, code }: { lang: string; code: string }) {
  const [copied, setCopied] = useState(false)
  function copy() {
    void copyText(code).then((ok) => {
      if (!ok) return
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    })
  }
  return (
    <div className="code-block">
      <div className="code-head">
        <span className="code-lang">{lang || "代码"}</span>
        <button onClick={copy}>{copied ? "已复制" : "复制代码"}</button>
      </div>
      <pre><code>{code}</code></pre>
    </div>
  )
}

export const Markdown = memo(function Markdown({ text }: { text: string }) {
  return (
    <div className="md">
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        components={{
          a: ({ href, children }) => (
            <a href={href} target="_blank" rel="noreferrer noopener">
              {children}
            </a>
          ),
          pre: ({ children }) => {
            const el: any = Array.isArray(children) ? children[0] : children
            const raw = el?.props?.children
            const cls = String(el?.props?.className || "")
            const lang = (/language-([\w+#.-]+)/.exec(cls) || [])[1] || ""
            const code = (Array.isArray(raw) ? raw.join("") : String(raw ?? "")).replace(/\n$/, "")
            return <CodeBlock lang={lang} code={code} />
          },
          table: ({ children }) => (
            <div className="table-wrap">
              <table>{children}</table>
            </div>
          ),
          img: ({ src, alt }) => (
            typeof src === "string" ? <img className="md-image" src={src} alt={alt || ""} loading="lazy" /> : null
          ),
        }}
      >
        {text}
      </ReactMarkdown>
    </div>
  )
})
