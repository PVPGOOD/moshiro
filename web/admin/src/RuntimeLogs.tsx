import type { NodeRuntimeLogsDto } from '@shared/api/types'
import { fmtTime } from '@shared/format'
import { useQuery } from '@shared/hooks'
import { Chip, Empty, ErrorNotice, Spinner } from '@shared/ui'
import { api } from '@shared/api/client'

export function RuntimeLogs({ nodeId }: { nodeId: string }) {
  const logs = useQuery(
    () => api.get<NodeRuntimeLogsDto>(`/api/admin/nodes/${encodeURIComponent(nodeId)}/logs`, { limit: 100 }),
    [nodeId],
    5000,
  )

  return (
    <section className="card">
      <div className="card-title row">
        运行日志
        <span className="right muted">最近 {logs.data?.items.length ?? 0} 条</span>
      </div>
      <ErrorNotice error={logs.error} />
      {logs.data?.dropped ? <p className="faint">节点或后端缓冲区累计丢弃 {logs.data.dropped} 条较早日志。</p> : null}
      {logs.loading && !logs.data ? <Spinner /> : null}
      {!logs.loading && (logs.data?.items.length ?? 0) === 0 ? <Empty>还没有收到运行日志</Empty> : null}
      {(logs.data?.items.length ?? 0) > 0 ? (
        <div className="runtime-logs">
          {logs.data?.items.map((entry) => (
            <div className="runtime-log" key={entry.id}>
              <time className="muted num">{fmtTime(entry.at)}</time>
              <Chip tone={entry.level === 'error' ? 'bad' : entry.level === 'warn' ? 'warn' : ''}>{entry.level}</Chip>
              <div className="runtime-log-message">
                <div>{entry.message}</div>
                {Object.keys(entry.fields).length ? (
                  <div className="runtime-log-fields">
                    {Object.entries(entry.fields).map(([key, value]) => (
                      <span key={key}><b>{key}</b>={value}</span>
                    ))}
                  </div>
                ) : null}
              </div>
            </div>
          ))}
        </div>
      ) : null}
    </section>
  )
}
