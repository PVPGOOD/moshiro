import { useEffect, type RefObject } from 'react'
import { getAppearance, subscribeAppearance } from './appearance'

const POSITION_SHIFT = 30
const SWAY_MAX = 90
const MAX_OFFSET = 125
const SWAY_GAIN = 0.8
const SWAY_DECAY = 0.94
const EASE = 0.05

export function useBackgroundParallax(layer: RefObject<HTMLElement | null>) {
  useEffect(() => {
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return
    const element = layer.current
    if (!element) return
    let baseX = 0
    let baseY = 0
    let swayX = 0
    let swayY = 0
    let x = 0
    let y = 0
    let lastX: number | null = null
    let lastY: number | null = null
    let frame = 0

    const step = () => {
      swayX *= SWAY_DECAY
      swayY *= SWAY_DECAY
      const targetX = baseX + swayX
      const targetY = baseY + swayY
      x += (targetX - x) * EASE
      y += (targetY - y) * EASE
      element.style.transform = `translate3d(${Math.max(-MAX_OFFSET, Math.min(MAX_OFFSET, x)).toFixed(2)}px, ${Math.max(-MAX_OFFSET, Math.min(MAX_OFFSET, y)).toFixed(2)}px, 0)`
      const moving = Math.abs(targetX - x) > 0.05 || Math.abs(targetY - y) > 0.05 || Math.abs(swayX) > 0.05 || Math.abs(swayY) > 0.05
      frame = moving ? requestAnimationFrame(step) : 0
    }
    const schedule = () => {
      if (!frame) frame = requestAnimationFrame(step)
    }
    const clamp = (value: number) => Math.max(-SWAY_MAX, Math.min(SWAY_MAX, value))
    const swayAmount = () => {
      const { sway, parallax } = getAppearance()
      return sway ? parallax : 0
    }
    const move = (event: PointerEvent) => {
      const amount = swayAmount()
      baseX = ((event.clientX / window.innerWidth) * 2 - 1) * POSITION_SHIFT * amount
      baseY = ((event.clientY / window.innerHeight) * 2 - 1) * POSITION_SHIFT * amount
      if (lastX !== null && lastY !== null) {
        swayX = clamp(swayX + (event.clientX - lastX) * SWAY_GAIN * amount)
        swayY = clamp(swayY + (event.clientY - lastY) * SWAY_GAIN * amount)
      }
      lastX = event.clientX
      lastY = event.clientY
      schedule()
    }
    const leave = () => {
      baseX = 0
      baseY = 0
      lastX = null
      lastY = null
      schedule()
    }

    window.addEventListener('pointermove', move, { passive: true })
    document.documentElement.addEventListener('mouseleave', leave)
    const unsubscribe = subscribeAppearance(() => {
      if (swayAmount() === 0) {
        swayX = 0
        swayY = 0
        leave()
      }
    })
    return () => {
      unsubscribe()
      window.removeEventListener('pointermove', move)
      document.documentElement.removeEventListener('mouseleave', leave)
      cancelAnimationFrame(frame)
      element.style.transform = ''
    }
  }, [layer])
}
