type BrandProps = { size?: number; className?: string }

/** Badseed 品牌印记：细光环里的一枚发芽种子，暗夜种子图书馆的识别核心。 */
export function BrandMark({ size = 28, className }: BrandProps) {
  return (
    <svg className={className} width={size} height={size} viewBox="0 0 64 64" role="img" aria-label="Badseed" aria-hidden="true">
      <circle cx="32" cy="32" r="29.2" fill="#0A0A0A" />
      <circle cx="32" cy="32" r="29.2" fill="none" stroke="#FAFAFA" strokeOpacity=".22" strokeWidth="1.4" />
      <circle cx="32" cy="32" r="23.6" fill="none" stroke="#FAFAFA" strokeOpacity=".14" strokeWidth="1" strokeDasharray="1.5 3.5" />
      <path d="M32 47.5c-6.4-2.8-10.4-7.6-10.4-13.6 0-4.3 2.4-8 6.3-10.5 3.9 2.5 6.3 6.2 6.3 10.5 0 5-2.4 9.6-6.4 12.4" fill="#FAFAFA" />
      <path d="M32 46.8V27.2" fill="none" stroke="#0A0A0A" strokeWidth="2.6" strokeLinecap="round" />
      <path d="M32.6 30.8c4.6-.5 8.1-2.9 10.2-7.2-5.1.2-8.6 2.8-10.2 7.2Z" fill="#D4D4D4" />
      <path d="M31.2 37.6c-4.1-.6-7-2.9-8.7-6.8 4.5.1 7.6 2.5 8.7 6.8Z" fill="#A3A3A3" opacity=".92" />
      <circle cx="45.5" cy="15.5" r="1.9" fill="#FAFAFA" />
    </svg>
  )
}

export function BrandWord({ className = "" }: { className?: string }) {
  return <span className={`brand-word ${className}`.trim()}>Badseed<i className="brand-dot">.</i></span>
}
