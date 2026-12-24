import { useEffect, useSyncExternalStore } from 'react'
import { backgroundUrl, DEFAULT_PHOTO, PHOTOS } from './backgrounds'

export interface AppearanceSettings {
  enabled: boolean
  density: number
  speed: number
  wind: number
  size: number
  blur: number
  opacity: number
  bullet: boolean
  mouse: boolean
  photo: string
  bgBlurred: boolean
  bgOriginal: boolean
  bgBlur: number
  sway: boolean
  parallax: number
  bgVeil: number
}

export const APPEARANCE_DEFAULTS: AppearanceSettings = {
  enabled: true,
  density: 1,
  speed: 1,
  wind: 1,
  size: 1,
  blur: 1,
  opacity: 1,
  bullet: true,
  mouse: true,
  photo: DEFAULT_PHOTO,
  bgBlurred: true,
  bgOriginal: false,
  bgBlur: 0,
  sway: true,
  parallax: 1,
  bgVeil: 1,
}

export const APPEARANCE_RANGES = {
  density: { min: 0.2, max: 3, step: 0.05 },
  speed: { min: 0.3, max: 3, step: 0.05 },
  wind: { min: 0, max: 3, step: 0.05 },
  size: { min: 0.5, max: 2.5, step: 0.05 },
  blur: { min: 0, max: 2, step: 0.05 },
  opacity: { min: 0.2, max: 2.5, step: 0.05 },
  bgBlur: { min: 0, max: 30, step: 1 },
  parallax: { min: 0, max: 1.5, step: 0.05 },
  bgVeil: { min: 0, max: 1.6, step: 0.05 },
} as const

const KEY = 'moshiro.appearance'
const listeners = new Set<() => void>()

function load(): AppearanceSettings {
  try {
    const saved = JSON.parse(localStorage.getItem(KEY) ?? '{}') as Partial<AppearanceSettings>
    const merged: Record<string, unknown> = { ...APPEARANCE_DEFAULTS }
    for (const name of Object.keys(APPEARANCE_DEFAULTS) as (keyof AppearanceSettings)[]) {
      const value = saved[name]
      if (typeof value !== typeof APPEARANCE_DEFAULTS[name]) continue
      if (name === 'photo' && !PHOTOS.some(photo => photo.id === value)) continue
      merged[name] = value
    }
    return merged as unknown as AppearanceSettings
  } catch {
    return { ...APPEARANCE_DEFAULTS }
  }
}

let current = load()

export const getAppearance = () => current

export function setAppearance(patch: Partial<AppearanceSettings>) {
  current = { ...current, ...patch }
  try {
    localStorage.setItem(KEY, JSON.stringify(current))
  } catch {
    // Ignore storage quota or private-mode errors.
  }
  listeners.forEach(listener => listener())
}

export const resetAppearance = (keys: (keyof AppearanceSettings)[]) =>
  setAppearance(Object.fromEntries(keys.map(name => [name, APPEARANCE_DEFAULTS[name]])) as Partial<AppearanceSettings>)

export function subscribeAppearance(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

export const useAppearance = () => useSyncExternalStore(subscribeAppearance, getAppearance)

export function useAppearanceVars() {
  useEffect(() => {
    const root = document.documentElement
    const apply = () => {
      const { bgBlur, bgBlurred, bgOriginal, photo, bgVeil, sway } = getAppearance()
      root.style.setProperty('--bg-veil-scale', String(bgVeil))
      root.style.setProperty('--bg-filter', bgBlurred && bgBlur > 0 ? `blur(${bgBlur}px)` : 'none')
      root.style.setProperty('--bg-image', `url("${backgroundUrl(photo, root.dataset.theme === 'dark', bgBlurred, bgOriginal)}")`)
      root.dataset.sway = sway ? 'on' : 'off'
    }
    apply()
    const observer = new MutationObserver(apply)
    observer.observe(root, { attributes: true, attributeFilter: ['data-theme'] })
    const unsubscribe = subscribeAppearance(apply)
    return () => {
      observer.disconnect()
      unsubscribe()
    }
  }, [])
}
