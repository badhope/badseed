type BrandProps = { size?: number; className?: string }

/** Badseed 品牌印记：细光环里的一枚发芽种子，暗夜种子图书馆的识别核心。 */
export function BrandMark({ size = 28, className }: BrandProps) {
  return (
    <svg className={className} width={size} height={size} viewBox="0 0 64 64" role="img" aria-label="Badseed" aria-hidden="true">
      <circle cx="32" cy="32" r="29.2" fill="#0B1511" />
      <circle cx="32" cy="32" r="29.2" fill="none" stroke="#C8F36A" strokeOpacity=".55" strokeWidth="1.4" />
      <circle cx="32" cy="32" r="23.6" fill="none" stroke="#C8F36A" strokeOpacity=".22" strokeWidth="1" strokeDasharray="1.5 3.5" />
      <path d="M32 47.5c-6.4-2.8-10.4-7.6-10.4-13.6 0-4.3 2.4-8 6.3-10.5 3.9 2.5 6.3 6.2 6.3 10.5 0 5-2.4 9.6-6.4 12.4" fill="#F3E9D2" />
      <path d="M32 46.8V27.2" fill="none" stroke="#0B1511" strokeWidth="2.6" strokeLinecap="round" />
      <path d="M32.6 30.8c4.6-.5 8.1-2.9 10.2-7.2-5.1.2-8.6 2.8-10.2 7.2Z" fill="#C8F36A" />
      <path d="M31.2 37.6c-4.1-.6-7-2.9-8.7-6.8 4.5.1 7.6 2.5 8.7 6.8Z" fill="#7FAF49" opacity=".92" />
      <circle cx="45.5" cy="15.5" r="1.9" fill="#C8F36A" />
    </svg>
  )
}

export function BrandWord({ className = "" }: { className?: string }) {
  return <span className={`brand-word ${className}`.trim()}>Badseed<i className="brand-dot">.</i></span>
}

/** 登录/首页装饰：星轨同心圆里的发光种子与根系，纯 SVG 保持清晰。 */
export function SeedOrb({ className = "", size = 520 }: { className?: string; size?: number }) {
  return (
    <svg className={className} width={size} height={size} viewBox="0 0 520 520" fill="none" aria-hidden="true">
      <defs>
        <radialGradient id="orb-core" cx="42%" cy="36%" r="64%">
          <stop offset="0" stopColor="#F2FFC7" />
          <stop offset=".38" stopColor="#C8F36A" />
          <stop offset=".8" stopColor="#6D9B3B" />
          <stop offset="1" stopColor="#27431C" />
        </radialGradient>
        <radialGradient id="orb-ring" cx="50%" cy="50%" r="50%">
          <stop offset=".55" stopColor="#C8F36A" stopOpacity="0" />
          <stop offset=".86" stopColor="#C8F36A" stopOpacity=".12" />
          <stop offset="1" stopColor="#C8F36A" stopOpacity="0" />
        </radialGradient>
      </defs>
      <circle cx="260" cy="256" r="238" fill="url(#orb-ring)" />
      <g stroke="#C8F36A" strokeOpacity=".26" strokeWidth="1">
        <circle cx="260" cy="256" r="210" />
        <circle cx="260" cy="256" r="172" strokeDasharray="2 8" />
        <circle cx="260" cy="256" r="128" />
        <circle cx="260" cy="256" r="82" strokeDasharray="1 6" />
        <path d="M22 256h476M260 18v476" strokeOpacity=".10" />
        <path d="M92 92l336 328M428 92L92 420" strokeOpacity=".08" />
      </g>
      <g stroke="#C8F36A" strokeOpacity=".42" strokeWidth="1.5" strokeLinecap="round">
        <path d="M260 432c-6-58 4-102 28-150 22-44 30-88 22-136" />
        <path d="M276 362c-32-8-54-27-66-56 30 6 52 24 66 56Z" />
        <path d="M286 330c32-12 54-34 66-66-32 8-56 30-66 66Z" />
        <path d="M300 292c-24-14-38-34-44-62 24 12 38 34 44 62Z" />
        <path d="M310 262c24-10 42-28 52-54-24 10-42 28-52 54Z" />
        <path d="M244 404c-24-6-42-20-54-40 22 2 40 14 54 40Z" />
        <path d="M318 216c-2-32 8-58 30-80-2 30-12 56-30 80Z" />
      </g>
      <g transform="translate(260 236) rotate(-24)">
        <path d="M0-62c34 26 52 54 52 84 0 31-24 54-52 54S-52 53-52 22c0-30 18-58 52-84Z" fill="url(#orb-core)" />
        <path d="M0-46c-5 32-5 63 0 96" stroke="#132014" strokeOpacity=".62" strokeWidth="5" strokeLinecap="round" />
        <path d="M4-10c24-2 42-14 54-34-26 0-44 12-54 34Z" fill="#E9FFB5" fillOpacity=".9" />
        <path d="M-3 30c-20-3-34-14-43-32 22 0 37 12 43 32Z" fill="#E9FFB5" fillOpacity=".65" />
      </g>
      <g fill="#C8F36A">
        <circle cx="408" cy="152" r="3" fillOpacity=".8" />
        <circle cx="132" cy="338" r="2.2" fillOpacity=".55" />
        <circle cx="382" cy="378" r="1.8" fillOpacity=".6" />
        <circle cx="142" cy="170" r="1.6" fillOpacity=".5" />
      </g>
    </svg>
  )
}
