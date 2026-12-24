import { useEffect, useState } from 'react'
import { api, errorMessage, type BuildInfo, type RuntimeInfo, type SystemState } from './api'
import { formatLocalTime } from './time'

const runtimeLabels: Record<RuntimeInfo['mode'], string> = {
  direct: '直接运行',
  managed: '托管运行',
  container: '容器运行',
}

const stateLabels: Record<SystemState, string> = {
  initializing: '初始化中',
  healthy: '健康中',
  updating: '更新中',
  maintenance: '维护中',
  degraded: '降级',
}

export function AboutPage() {
  const [build, setBuild] = useState<BuildInfo | null>(null)
  const [runtime, setRuntime] = useState<RuntimeInfo | null>(null)
  const [state, setState] = useState<SystemState | null>(null)
  const [error, setError] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    api.adminHealth(controller.signal)
      .then(res => {
        if (res.build) setBuild(res.build)
        if (res.runtime) setRuntime(res.runtime)
        setState(res.state)
      })
      .catch(err => {
        if (!controller.signal.aborted) setError(errorMessage(err))
      })
    return () => controller.abort()
  }, [])

  return (
    <>
      <h1 className="page-title">关于</h1>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="about-grid">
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
          <h2 id="about-runtime">运行环境</h2>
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

        <section className="about-card about-card-wide" aria-labelledby="about-update">
          <div className="about-update-row">
            <div>
              <h2 id="about-update">更新</h2>
              <p className="about-desc">
                {runtime?.mode === 'container'
                  ? '当前为容器运行，拉取新版本镜像并重建容器即可完成更新。'
                  : runtime?.mode === 'managed'
                    ? '当前为托管运行，替换发行包后重启托管服务即可完成更新。'
                    : '当前为直接运行，下载最新发行包或重新构建后重启进程即可完成更新。'}
              </p>
            </div>
            <a
              className="button secondary"
              href="https://github.com/PVPGOOD/moshiro/releases"
              target="_blank"
              rel="noreferrer"
            >
              查看 Releases
            </a>
          </div>
        </section>
      </div>
    </>
  )
}
