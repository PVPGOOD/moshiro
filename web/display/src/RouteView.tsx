import type { RouteHopDto } from '@shared/api/types'
import { Chip } from '@shared/ui'

/** 线路标记的颜色：高品质线路（CN2、9929、CMIN2）绿色，国际出口（CMI、CTG、CUG）蓝色，普通骨干（163、169、CMNET）黄色。 */
const LINE_TONE: Record<string, 'ok' | 'accent' | 'warn'> = {
  CN2: 'ok',
  '9929': 'ok',
  CMIN2: 'ok',
  CMI: 'accent',
  CTG: 'accent',
  CUG: 'accent',
  '163': 'warn',
  '169': 'warn',
  CMNET: 'warn',
}

export function LineChip({ line, name }: { line: string | null; name?: string | null }) {
  if (!line) return null
  return <Chip tone={LINE_TONE[line] ?? ''}>{name ?? line}</Chip>
}

const SOURCE_LABEL: Record<string, string> = { peak: '高峰', baseline: '平时', quality: '质量变差', manual: '手动' }
export const sourceLabel = (source: string) => SOURCE_LABEL[source] ?? source

const ms = (v: number) => `${v < 10 ? v.toFixed(1) : v.toFixed(0)} ms`

/** 一跳的时延：最小值（平均值），多个探测包时才显示平均。 */
function rtt(hop: RouteHopDto): string {
  if (hop.rtt_ms.length === 0) return ''
  const min = Math.min(...hop.rtt_ms)
  const avg = hop.rtt_ms.reduce((a, b) => a + b, 0) / hop.rtt_ms.length
  return hop.rtt_ms.length > 1 && avg - min >= 1 ? `${ms(min)} · 均 ${ms(avg)}` : ms(min)
}

/** 逐跳表：标出相比上一处应答时延突增 30 ms 以上的跳。 */
export function HopTable({ hops }: { hops: RouteHopDto[] }) {
  let previous = 0
  return (
    <table className="table hop-table">
      <thead>
        <tr>
          <th>跳</th>
          <th>线路</th>
          <th>时延</th>
          <th>丢包</th>
        </tr>
      </thead>
      <tbody>
        {hops.map((hop) => {
          const best = hop.rtt_ms.length > 0 ? Math.min(...hop.rtt_ms) : null
          const jump = best !== null && previous > 0 && best - previous >= 30
          if (best !== null) previous = best
          return (
            <tr key={hop.ttl} className={jump ? 'hop-jump' : undefined}>
              <td className="num">{hop.ttl}</td>
              <td>
                <LineChip line={hop.line} />
              </td>
              <td className="num">
                {rtt(hop) || '—'}
                {jump ? <span className="hop-jump-mark"> ↑</span> : null}
              </td>
              <td className="num">{hop.lost > 0 ? `${hop.lost}/${hop.lost + hop.rtt_ms.length}` : ''}</td>
            </tr>
          )
        })}
      </tbody>
    </table>
  )
}
