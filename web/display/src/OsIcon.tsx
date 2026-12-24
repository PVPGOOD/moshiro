/* Minimalist crisp inline SVG emblems for common OS and Linux distributions. */

type OsKind = 'windows' | 'macos' | 'debian' | 'ubuntu' | 'fedora' | 'openwrt' | 'arch' | 'alpine' | 'rocky' | 'linux'

function detectOsKind(osName?: string, os?: string): OsKind {
  const s = `${osName ?? ''} ${os ?? ''}`.toLowerCase()
  if (s.includes('windows') || s.includes('win32')) return 'windows'
  if (s.includes('mac') || s.includes('darwin')) return 'macos'
  if (s.includes('debian')) return 'debian'
  if (s.includes('ubuntu')) return 'ubuntu'
  if (s.includes('fedora')) return 'fedora'
  if (s.includes('openwrt')) return 'openwrt'
  if (s.includes('arch')) return 'arch'
  if (s.includes('alpine')) return 'alpine'
  if (s.includes('rocky') || s.includes('alma') || s.includes('centos') || s.includes('red hat')) return 'rocky'
  return 'linux'
}

export function OsIcon({ osName, os, size = 14 }: { osName?: string; os?: string; size?: number }) {
  const kind = detectOsKind(osName, os)

  switch (kind) {
    case 'windows':
      return (
        <svg className="os-svg" width={size} height={size} viewBox="0 0 24 24" aria-hidden="true">
          <path fill="#0078D4" d="M3 3h8.5v8.5H3V3zm9.5 0H21v8.5h-8.5V3zM3 12.5h8.5V21H3v-8.5zm9.5 0H21V21h-8.5v-8.5z" />
        </svg>
      )
    case 'macos':
      return (
        <svg className="os-svg" width={size} height={size} viewBox="0 0 24 24" aria-hidden="true">
          <path fill="currentColor" d="M16.37 12.42c-.02-2.06 1.68-3.05 1.76-3.1-.96-1.4-2.45-1.59-2.98-1.61-1.26-.13-2.48.75-3.12.75-.65 0-1.64-.73-2.7-.71-1.38.02-2.67.81-3.38 2.05-1.45 2.52-.37 6.24 1.03 8.28.69 1 1.51 2.12 2.58 2.08 1.04-.04 1.43-.67 2.69-.67 1.25 0 1.61.67 2.7.65 1.12-.02 1.82-1.01 2.5-2.02.79-1.15 1.11-2.27 1.13-2.33-.02-.01-2.19-.84-2.21-3.34zM14.3 6.37c.57-.69.96-1.65.85-2.61-.82.03-1.83.55-2.42 1.24-.52.6-.99 1.58-.86 2.52.92.07 1.86-.47 2.43-1.15z" />
        </svg>
      )
    case 'debian':
      return (
        <svg className="os-svg" width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <path
            stroke="#A80030"
            strokeWidth="2.1"
            strokeLinecap="round"
            d="M12.8 19.6c-4.4-.5-7.6-4.2-7.3-8.6.3-4.1 3.7-7.1 7.7-6.9 3.4.2 6 3 5.8 6.4-.2 2.8-2.4 4.8-5.1 4.6-2.2-.1-3.8-1.9-3.6-4 .1-1.6 1.4-2.8 3-2.7 1.2.1 2.1 1 2 2.2-.1.8-.8 1.4-1.6 1.3"
          />
        </svg>
      )
    case 'ubuntu':
      return (
        <svg className="os-svg" width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <circle cx="12" cy="12" r="7" stroke="#E95420" strokeWidth="2.1" />
          <circle cx="18.6" cy="8.2" r="2.1" fill="#E95420" />
          <circle cx="18.6" cy="15.8" r="2.1" fill="#E95420" />
          <circle cx="5.2" cy="12" r="2.1" fill="#E95420" />
        </svg>
      )
    case 'fedora':
      return (
        <svg className="os-svg" width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <rect x="3" y="3" width="18" height="18" rx="9" fill="#3C6EB4" />
          <path
            stroke="#ffffff"
            strokeWidth="2"
            strokeLinecap="round"
            d="M13 17V9.8a2.5 2.5 0 1 1 2.5 2.5h-5.2a2.5 2.5 0 1 0 2.5 2.5"
          />
        </svg>
      )
    case 'openwrt':
      return (
        <svg className="os-svg" width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <circle cx="12" cy="12" r="2.4" fill="#00B5E2" />
          <path stroke="#00B5E2" strokeWidth="2" strokeLinecap="round" d="M8.5 8.5a5 5 0 0 0 0 7M15.5 8.5a5 5 0 0 1 0 7" />
          <path stroke="#0077A8" strokeWidth="2" strokeLinecap="round" d="M5.7 5.7a9 9 0 0 0 0 12.6M18.3 5.7a9 9 0 0 1 0 12.6" />
        </svg>
      )
    case 'arch':
      return (
        <svg className="os-svg" width={size} height={size} viewBox="0 0 24 24" aria-hidden="true">
          <path fill="#1793D1" d="M12 2.5 4.2 20.5c2.2-1.2 4.3-1.9 6.3-2.1-.3-1.4.2-3 1.5-3.4 1.3.4 1.8 2 1.5 3.4 2 .2 4.1.9 6.3 2.1L12 2.5z" />
        </svg>
      )
    case 'alpine':
      return (
        <svg className="os-svg" width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <path stroke="#0D597F" strokeWidth="2.1" strokeLinejoin="round" strokeLinecap="round" d="M3 17.5 9.5 7.5 14 14.5l2.5-3.5L21 17.5H3z" />
        </svg>
      )
    case 'rocky':
      return (
        <svg className="os-svg" width={size} height={size} viewBox="0 0 24 24" aria-hidden="true">
          <path fill="#10B981" d="M12 2.5a9.5 9.5 0 1 0 9.5 9.5A9.5 9.5 0 0 0 12 2.5zm-4.5 13 4.8-5.2 2.6 2.8 2.4-2.5 1.8 2-4.2 4.4-2.6-2.8-3 3.2-1.8-1.9z" />
        </svg>
      )
    default:
      return (
        <svg className="os-svg" width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <rect x="3.5" y="4.5" width="17" height="15" rx="3" stroke="currentColor" strokeWidth="1.8" />
          <path stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" d="m8 9.5 2.8 2.5L8 14.5M12.5 14.5H16" />
        </svg>
      )
  }
}
