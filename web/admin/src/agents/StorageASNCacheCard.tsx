import type { ASNSourceMeta } from '../api'
import { Badge, Card, CardHeader } from '../components'
import { formatBytes } from './storageFormat'

type Props = {
  sources: ASNSourceMeta[]
  busy: boolean
  loading: boolean
  onRefresh: (source: string) => void
  onDeleteFile: (relPath: string) => void
}

export function StorageASNCacheCard({ sources, busy, loading, onRefresh, onDeleteFile }: Props) {
  if (sources.length === 0) return null
  return (
    <Card>
      <CardHeader
        title="IP/ASN 缓存源"
        extra={(
          <button type="button" className="button secondary" disabled={busy || loading} onClick={() => onRefresh('all')}>
            全部重新下载
          </button>
        )}
      />
      <div className="ui-table-card">
        <div className="traffic-table-wrap">
          <table className="traffic-table">
            <thead>
              <tr>
                <th>数据源</th>
                <th>文件名</th>
                <th>状态</th>
                <th className="is-num">大小</th>
                <th>更新时间</th>
                <th className="is-num">操作</th>
              </tr>
            </thead>
            <tbody>
              {sources.map(src => (
                <tr key={src.code}>
                  <td>{src.label}</td>
                  <td><code>{src.file}</code></td>
                  <td>
                    <Badge tone={src.exists ? 'success' : 'neutral'}>
                      {src.exists ? '托管中' : '未缓存'}
                    </Badge>
                  </td>
                  <td className="is-num">{src.exists ? formatBytes(src.bytes) : '—'}</td>
                  <td className="muted traffic-nowrap">{src.updated_at ? src.updated_at.slice(0, 19).replace('T', ' ') : '—'}</td>
                  <td className="is-num traffic-nowrap">
                    <div className="row-actions" style={{ justifyContent: 'flex-end' }}>
                      <button type="button" className="button secondary" disabled={busy} onClick={() => onRefresh(src.code)}>
                        重新下载
                      </button>
                      {src.exists && (
                        <button type="button" className="button secondary traffic-danger-btn" disabled={busy} onClick={() => onDeleteFile(src.file)}>
                          删除
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </Card>
  )
}
