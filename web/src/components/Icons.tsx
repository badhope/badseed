type P = { size?: number; className?: string }
const base = (size: number) => ({ width: size, height: size, viewBox: "0 0 24 24", fill: "none", stroke: "currentColor", strokeWidth: 1.7, strokeLinecap: "round" as const, strokeLinejoin: "round" as const })

export const IconPlus = ({ size = 20, className }: P) => (
  <svg {...base(size)} className={className}><path d="M12 5v14M5 12h14" /></svg>
)
export const IconSearch = ({ size = 20, className }: P) => (
  <svg {...base(size)} className={className}><circle cx="11" cy="11" r="7" /><path d="m20 20-3.2-3.2" /></svg>
)
export const IconFolder = ({ size = 20, className }: P) => (
  <svg {...base(size)} className={className}><path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7Z" /></svg>
)
export const IconUser = ({ size = 20, className }: P) => (
  <svg {...base(size)} className={className}><circle cx="12" cy="8" r="4" /><path d="M4 20c1.6-3.6 4.4-5 8-5s6.4 1.4 8 5" /></svg>
)
export const IconGear = ({ size = 20, className }: P) => (
  <svg {...base(size)} className={className}><circle cx="12" cy="12" r="3" /><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.9l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.9-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.2a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.9.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.9 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.2a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.9l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.9.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.2a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.9-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.9V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.2a1.7 1.7 0 0 0-1.4 1Z" /></svg>
)
export const IconSend = ({ size = 18, className }: P) => (
  <svg {...base(size)} className={className}><path d="M12 19V5M6 11l6-6 6 6" /></svg>
)
export const IconPaperclip = ({ size = 18, className }: P) => (
  <svg {...base(size)} className={className}><path d="m20 11-7.8 7.8a5 5 0 0 1-7-7L13 3.9a3.3 3.3 0 0 1 4.7 4.7l-7.8 7.8a1.7 1.7 0 0 1-2.3-2.3L14.5 7" /></svg>
)
export const IconGlobe = ({ size = 16, className }: P) => (
  <svg {...base(size)} className={className}><circle cx="12" cy="12" r="9" /><path d="M3 12h18M12 3c2.6 2.6 3.9 5.6 3.9 9s-1.3 6.4-3.9 9c-2.6-2.6-3.9-5.6-3.9-9S9.4 5.6 12 3Z" /></svg>
)
export const IconTrash = ({ size = 16, className }: P) => (
  <svg {...base(size)} className={className}><path d="M4 7h16M10 11v6M14 11v6M6 7l1 12a2 2 0 0 0 2 2h6a2 2 0 0 0 2-2l1-12M9 7V4h6v3" /></svg>
)
export const IconDownload = ({ size = 16, className }: P) => (
  <svg {...base(size)} className={className}><path d="M12 4v11M7 10l5 5 5-5M4 20h16" /></svg>
)
export const IconCopy = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><rect x="9" y="9" width="11" height="11" rx="2" /><path d="M5 15V5a2 2 0 0 1 2-2h10" /></svg>
)
export const IconLogout = ({ size = 18, className }: P) => (
  <svg {...base(size)} className={className}><path d="M15 12H4M9 7l-5 5 5 5M14 4h4a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-4" /></svg>
)
export const IconRefresh = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><path d="M20 11a8 8 0 0 0-14.9-3M4 4v4h4M4 13a8 8 0 0 0 14.9 3M20 20v-4h-4" /></svg>
)
export const IconThumbUp = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><path d="M7 11v9H4v-9h3Zm0 0 4.2-6.6a1.7 1.7 0 0 1 3.1 1V9H19a2 2 0 0 1 2 2.3l-1.2 6.5A2 2 0 0 1 17.8 19H7" /></svg>
)
export const IconThumbDown = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><path d="M17 13V4h3v9h-3Zm0 0-4.2 6.6a1.7 1.7 0 0 1-3.1-1V15H5a2 2 0 0 1-2-2.3l1.2-6.5A2 2 0 0 1 6.2 5H17" /></svg>
)
export const IconClose = ({ size = 16, className }: P) => (
  <svg {...base(size)} className={className}><path d="M6 6l12 12M18 6 6 18" /></svg>
)
export const IconShare = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><circle cx="18" cy="5" r="3" /><circle cx="6" cy="12" r="3" /><circle cx="18" cy="19" r="3" /><path d="m8.6 13.5 6.8 4M15.4 6.5l-6.8 4" /></svg>
)
export const IconVolume = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><path d="M4 10v4h3l5 4V6l-5 4H4Z" /><path d="M15.5 9a4 4 0 0 1 0 6M18 6.5a7.5 7.5 0 0 1 0 11" /></svg>
)
export const IconStop = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><rect x="6" y="6" width="12" height="12" rx="2" /></svg>
)
export const IconPencil = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><path d="M4 20h4l10-10-4-4L4 16v4Z" /><path d="m13 7 4 4" /></svg>
)
export const IconBell = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><path d="M6 16V11a6 6 0 1 1 12 0v5l1.5 2h-15L6 16Z" /><path d="M10 21a2 2 0 0 0 4 0" /></svg>
)
export const IconHelp = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><circle cx="12" cy="12" r="9" /><path d="M9.5 9.5a2.5 2.5 0 1 1 3.5 2.3c-.6.3-1 .9-1 1.6" /><path d="M12 17h.01" /></svg>
)
export const IconColumns = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><rect x="3" y="4" width="7.5" height="16" rx="2" /><rect x="13.5" y="4" width="7.5" height="16" rx="2" /></svg>
)
export const IconExpand = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><path d="M8 3H3v5M16 3h5v5M8 21H3v-5M21 16v5h-5" /></svg>
)
export const IconExternal = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><path d="M14 4h6v6M20 4l-9 9M18 14v4a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h4" /></svg>
)
export const IconRobot = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><rect x="4" y="8" width="16" height="12" rx="3" /><path d="M12 8V5M9 14h.01M15 14h.01M9 17h6" /><circle cx="12" cy="4" r="1.2" /></svg>
)
export const IconPin = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><path d="M9 4h6M10 4v7l-3 4h10l-3-4V4M12 15v5" /></svg>
)
export const IconMic = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><rect x="9" y="3" width="6" height="11" rx="3" /><path d="M5 11a7 7 0 0 0 14 0M12 18v3M8 21h8" /></svg>
)

export const IconTerminal = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><path d="m5 7 4 4-4 4M12 16h7" /></svg>
)
export const IconFeedback = ({ size = 16, className }: P) => (
  <svg {...base(size)} className={className}><path d="M4 5.5A2.5 2.5 0 0 1 6.5 3h11A2.5 2.5 0 0 1 20 5.5v8a2.5 2.5 0 0 1-2.5 2.5H11l-4.5 4v-4H6.5A2.5 2.5 0 0 1 4 13.5v-8Z" /><path d="M12 7.2v3.6M12 13.6h.01" /></svg>
)
export const IconChat = ({ size = 16, className }: P) => (
  <svg {...base(size)} className={className}><path d="M4 6.5A2.5 2.5 0 0 1 6.5 4h11A2.5 2.5 0 0 1 20 6.5v7a2.5 2.5 0 0 1-2.5 2.5H10l-4.5 3.6v-3.6A2.5 2.5 0 0 1 4 13.5v-7Z" /><path d="M8.5 9h7M8.5 12h4.5" /></svg>
)
export const IconWand = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><path d="m4 20 9.5-9.5M14.5 4.5l.8-1.8.8 1.8 1.8.8-1.8.8-.8 1.8-.8-1.8-1.8-.8 1.8-.8ZM19 12l.6-1.3.6 1.3 1.3.6-1.3.6-.6 1.3-.6-1.3-1.3-.6 1.3-.6Z" /></svg>
)
export const IconBack = ({ size = 15, className }: P) => (
  <svg {...base(size)} className={className}><path d="M19 12H5M11 6l-6 6 6 6" /></svg>
)
export const IconTask = ({ size = 16, className }: P) => (
  <svg {...base(size)} className={className}><path d="M9 6h11M9 12h11M9 18h8" /><path d="m3 6 1.6 1.6L7 5.2M3 12l1.6 1.6L7 11.2M3 18l1.6 1.6L7 17.2" /></svg>
)
