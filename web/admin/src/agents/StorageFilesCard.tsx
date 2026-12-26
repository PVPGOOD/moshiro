import { useState } from 'react'
import type { StorageFileEntry } from '../api'
import { Badge, Card, CardHeader, EmptyState, SegmentedControl } from '../components'
import { formatBytes, managedTone, pctLabel } from './storageFormat'

type FileFilter = 'all' | 'managed' | 'legacy' | 'unmanaged'

type Props = {
  files: StorageFileEntry[]
  totalBytes: number
  legacyCount: number
  busy: boolean
  onRefreshSource: (code: string) => void
  onDeleteFile: (relPath: string) => void
  onCleanLegacy: (dryRun: boolean) => void
}

export function StorageFilesCard({
  files,
  totalBytes,
  legacyCount,
  busy,
  onRefreshSource,
  onDeleteFile,
  onCleanLegacy,
}: Props) {
  const [filter, setFilter] = useState<FileFilter>('all')
  if (files.length === 0) return null
  const visible = files.filter(f => filter === 'all' || f.managed_state === filter)

  return (
    <Card>
      <CardHeader
        title="工作区文件归属（托管 / 遗留 / 未托管）"
        extra={(
          <div className="row-actions">
            <SegmentedControl<FileFilter>
              ariaLabel="文件归属筛选"
              value={filter}
              onChange={setFilter}
              options={[
                { value: 'all', label: '全部' },
                { value: 'managed', label: '托管中' },
                { value: 'legacy', label: '遗留' },
                { value: 'unmanaged', label: '未托管' },
              ]}
            />
            {legacyCount > 0 && (
              <>
                <button type="button" className="button secondary" disabled={busy} onClick={() => onCleanLegacy(true)}>
                  遗留预检
                </button>
                <button type="button" className="button secondary traffic-danger-btn" disabled={busy} onClick={() => onCleanLegacy(false)}>
                  清理遗留
                </button>
              </>
            )}
          </div>
        )}
      />
      <div className="ui-table-card">
        <div className="traffic-table-wrap">
          <table className="traffic-table">
            <thead>
              <tr>
                <th>相对路径</th>
                <th>归属</th>
                <th>类别</th>
                <th className="is-num">大小</th>
                <th className="is-num">占比</th>
                <th className="is-num">操作</th>
              </tr>
            </thead>
            <tbody>
              {visible.map(f => (
                <tr key={f.path}>
                  <td><code>{f.path}</code></td>
                  <td><Badge tone={managedTone(f.managed_state)}>{f.managed_label}</Badge></td>
                  <td>{f.category_label}</td>
                  <td className="is-num">{formatBytes(f.bytes)}</td>
                  <td className="is-num">{pctLabel(f.bytes, totalBytes)}</td>
                  <td className="is-num traffic-nowrap">
                    <div className="row-actions" style={{ justifyContent: 'flex-end' }}>
                      {f.source_code && (
                        <button type="button" className="button secondary" disabled={busy} onClick={() => onRefreshSource(f.source_code!)}>
                          刷新
                        </button>
                      )}
                      {f.deletable ? (
                        <button type="button" className="button secondary traffic-danger-btn" disabled={busy} onClick={() => onDeleteFile(f.path)}>
                          删除
                        </button>
                      ) : (
                        <span className="muted">活跃库</span>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {visible.length === 0 && (
          <EmptyState title="当前筛选下无文件" description="可切换至其他归属分类查看。" />
        )}
      </div>
    </Card>
  )
}
