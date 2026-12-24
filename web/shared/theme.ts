export type ThemePalette = 'neutral' | 'cool' | 'warm'

export type ThemeOption = {
  code: ThemePalette
  label: string
  description: string
  dotColor: string
  swatches: readonly [string, string, string]
}

export const THEME_OPTIONS: readonly ThemeOption[] = [
  {
    code: 'neutral',
    label: '纯净中性白',
    description: '纯白表面配中性灰阶与极细描边',
    dotColor: '#fafafa',
    swatches: ['#fafafa', '#e8e8e8', '#171717'],
  },
  {
    code: 'cool',
    label: '微冷白',
    description: '淡冷灰表面层级，视觉清透克制',
    dotColor: '#eef1f5',
    swatches: ['#f8f9fa', '#e5e8ec', '#1a1c1e'],
  },
  {
    code: 'warm',
    label: '微暖纸白',
    description: '柔和纸面灰白，降低长时阅读对比度',
    dotColor: '#f3f1eb',
    swatches: ['#f7f7f5', '#e8e6e0', '#1c1917'],
  },
] as const

const STORAGE_KEY = 'moshiro_theme_palette'
const VALID_THEMES = new Set<ThemePalette>(['neutral', 'cool', 'warm'])

export function getStoredTheme(): ThemePalette {
  try {
    const raw = localStorage.getItem(STORAGE_KEY) as ThemePalette | null
    if (raw && VALID_THEMES.has(raw)) return raw
  } catch {
    // ignore storage failures
  }
  return 'neutral'
}

export function applyTheme(theme: ThemePalette): void {
  document.documentElement.dataset.theme = theme
  try {
    localStorage.setItem(STORAGE_KEY, theme)
  } catch {
    // ignore storage failures
  }
}

export function initTheme(): ThemePalette {
  const theme = getStoredTheme()
  document.documentElement.dataset.theme = theme
  return theme
}
