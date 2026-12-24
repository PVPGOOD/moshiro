import { type BuildInfo, type RuntimeInfo, type SystemState } from '../api'
import { formatLocalTime } from '../time'

const runtimeLabels: Record<RuntimeInfo['mode'], string> = {
  direct: '直接运行',
  managed: '托管运行',
  container: '容器运行',
}

const envLabels: Record<RuntimeInfo['env'], string> = {
  development: '开发环境',
  production: '生产环境',
}

const stateLabels: Record<SystemState, string> = {
  initializing: '初始化中',
  healthy: '健康中',
  updating: '更新中',
  maintenance: '维护中',
  degraded: '降级',
}

export function VersionSection({ build, runtime, state }: {
  build: BuildInfo | null
  runtime: RuntimeInfo | null
  state: SystemState | null
}) {
  return (
    <div className="about-top-grid">
      <section className="about-card" aria-labelledby="about-version">
        <div className="about-card-head">
          <h2 id="about-version">版本与构建</h2>
          {state && <span className="role">{stateLabels[state] ?? state}</span>}
        </div>
        <dl className="about-list">
          <div><dt>当前版本</dt><dd>{build ? <code>{build.version}</code> : '加载中…'}</dd></div>
          <div><dt>Commit Hash</dt><dd>{build ? <code>{build.commit}</code> : '—'}</dd></div>
          <div><dt>构建时间</dt><dd>{build ? <time dateTime={build.build_time}><code>{formatLocalTime(build.build_time)}</code></time> : '—'}</dd></div>
        </dl>
      </section>

      <section className="about-card" aria-labelledby="about-runtime">
        <div className="about-card-head">
          <h2 id="about-runtime">运行环境</h2>
          {runtime && (
            <span className="env-badge" data-env={runtime.env}>
              {envLabels[runtime.env] ?? runtime.env}
            </span>
          )}
        </div>
        <dl className="about-list">
          <div>
            <dt>运行方式</dt>
            <dd>
              {runtime ? (
                <>{runtimeLabels[runtime.mode] ?? runtime.mode}{runtime.engine ? `（${runtime.engine}）` : ''}</>
              ) : '检测中…'}
            </dd>
          </div>
          <div><dt>平台架构</dt><dd>{runtime ? <code>{runtime.os}/{runtime.arch}</code> : '—'}</dd></div>
          <div><dt>Go 运行时</dt><dd>{runtime ? <code>{runtime.go}</code> : '—'}</dd></div>
        </dl>
      </section>
    </div>
  )
}
