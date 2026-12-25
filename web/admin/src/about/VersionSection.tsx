import { type BuildInfo, type RuntimeInfo, type SystemState } from '../api'
import { Badge, Card, CardHeader } from '../components'
import { formatLocalTime } from '../time'

export function VersionSection({ build, webVersion, runtime, state, stateLabel }: {
  build: BuildInfo | null
  webVersion?: string
  runtime: RuntimeInfo | null
  state: SystemState | null
  stateLabel?: string
}) {
  const frontendVersion = webVersion || build?.version
  const envTone = runtime?.env === 'production' ? 'success' : runtime?.env === 'development' ? 'warning' : 'neutral'
  return (
    <div className="ui-stack">
      <div className="ui-section-head">
        <div>
          <h2>版本与环境</h2>
          <p className="ui-section-desc">当前前后端构建信息与运行环境。</p>
        </div>
      </div>
      <div className="about-top-grid">
        <Card>
          <CardHeader
            title="版本与构建"
            extra={state ? <Badge tone={state === 'healthy' ? 'success' : state === 'degraded' ? 'danger' : 'warning'}>{stateLabel ?? state}</Badge> : undefined}
          />
          <dl className="about-list">
            <div><dt>后端版本</dt><dd>{build ? <code>{build.version}</code> : '加载中…'}</dd></div>
            <div><dt>前端版本</dt><dd>{frontendVersion ? <code>{frontendVersion}</code> : '加载中…'}</dd></div>
            <div><dt>Commit Hash</dt><dd>{build ? <code>{build.commit}</code> : '—'}</dd></div>
            <div><dt>构建时间</dt><dd>{build ? <time dateTime={build.build_time}><code>{formatLocalTime(build.build_time)}</code></time> : '—'}</dd></div>
          </dl>
        </Card>

        <Card>
          <CardHeader
            title="运行环境"
            extra={runtime ? <Badge tone={envTone}>{runtime.env_label ?? runtime.env}</Badge> : undefined}
          />
          <dl className="about-list">
            <div>
              <dt>运行方式</dt>
              <dd>
                {runtime ? (
                  <>{runtime.mode_label ?? runtime.mode}{runtime.engine ? `（${runtime.engine}）` : ''}</>
                ) : '检测中…'}
              </dd>
            </div>
            <div><dt>平台架构</dt><dd>{runtime ? <code>{runtime.os}/{runtime.arch}</code> : '—'}</dd></div>
            <div><dt>编译版本</dt><dd>{runtime ? <code>{runtime.go}（native）</code> : '—'}</dd></div>
          </dl>
        </Card>
      </div>
    </div>
  )
}
