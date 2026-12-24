type BrandProps = { size?: number; className?: string }

/** Badseed 品牌印记：一枚裂开一点、准备发芽的种子。所有入口共用同一枚图形，不再使用通用 AI 星芒。 */
export function BrandMark({ size = 28, className }: BrandProps) {
  return (
    <svg className={className} width={size} height={size} viewBox="0 0 64 64" role="img" aria-label="Badseed" aria-hidden="true">
      <rect width="64" height="64" rx="15" fill="#1c3a2e" />
      <path d="M31.5 13c8.7 7.1 13.4 15.2 13.4 23.1 0 8-6.2 13.6-13.4 13.6s-13.4-5.6-13.4-13.6c0-7.9 4.7-16 13.4-23.1Z" fill="#f6efe0" />
      <path d="M31.5 20.5c-1.2 8.7-1.2 17 0 25.4" fill="none" stroke="#1c3a2e" strokeWidth="3.1" strokeLinecap="round" />
      <path d="M32.4 30.2c6.2-.5 10.9-3.6 14-8.8-6.8.2-11.6 3.4-14 8.8Z" fill="#c7502e" />
      <path d="M30.7 39.5c-5.2-.7-8.8-3.6-11-8.6 5.7.1 9.7 3.2 11 8.6Z" fill="#c7502e" opacity=".88" />
      <circle cx="46.5" cy="14.5" r="2.3" fill="#c7502e" />
    </svg>
  )
}

export function BrandWord({ className = "" }: { className?: string }) {
  return <span className={`brand-word ${className}`.trim()}>Badseed<i className="brand-dot">.</i></span>
}
