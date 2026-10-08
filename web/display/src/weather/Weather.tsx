import { useRef } from 'react'
import { useWeather } from './engine'
import type { Preset } from './presets'

/** 整页的天气画布（雪、雨……）：preset 换一个就换一种天气，见 presets.ts。 */
export function Weather({ preset }: { preset: Preset }) {
  const canvas = useRef<HTMLCanvasElement>(null)
  useWeather(canvas, preset)
  return <canvas ref={canvas} className="weather-layer" aria-hidden="true" />
}
