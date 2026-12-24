import packageInfo from '../../package.json'
import { type BuildInfo, type RuntimeInfo, type SystemState } from '../api'
import { formatLocalTime } from '../time'

const frontendVersion = `v${packageInfo.version}`

export function VersionSection({ build, runtime, state, stateLabel }: {
  build: BuildInfo | null
  runtime: RuntimeInfo | null
  state: SystemState | null
  stateLabel?: string
}) {
  return (
    <div className="about-top-grid">
      <section className="about-card" aria-labelledby="about-version">
        <div className="about-card-head">
          <h2 id="about-version">版本与构建</h2>
          {state && <span className="role">{stateLabel ?? state}</span>}
        </div>
        <dl className="about-list">
          <div><dt>后端版本</dt><dd>{build ? <code>{build.version}</code> : '加载中…'}</dd></div>
          <div><dt>前端版本</dt><dd><code>{frontendVersion}</code></dd></div>
          <div><dt>Commit Hash</dt><dd>{build ? <code>{build.commit}</code> : '—'}</dd></div>
          <div><dt>构建时间</dt><dd>{build ? <time dateTime={build.build_time}><code>{formatLocalTime(build.build_time)}</code></time> : '—'}</dd></div>
        </dl>
      </section>

      <section className="about-card" aria-labelledby="about-runtime">
        <div className="about-card-head">
          <h2 id="about-runtime">运行环境</h2>
          {runtime && (
            <span className="env-badge" data-env={runtime.env}>
              {runtime.env_label ?? runtime.env}
            </span>
          )}
        </div>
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
      </section>
    </div>
  )
}
