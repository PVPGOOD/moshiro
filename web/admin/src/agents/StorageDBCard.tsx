import type { StorageDBReport } from '../api'
import { Badge, Card, CardHeader } from '../components'
import { formatBytes, pctLabel } from './storageFormat'

export function StorageDBCard({ db }: { db: StorageDBReport }) {
  return (
    <Card>
      <CardHeader
        title={`数据库 · ${db.label}`}
        extra={(
          <div className="row-actions">
            <Badge tone={db.auto_vacuum === 2 ? 'success' : 'warning'}>
              {db.auto_vacuum === 2 ? '增量回收' : `auto_vacuum=${db.auto_vacuum}`}
            </Badge>
            <span className="muted">
              总 {formatBytes(db.total_bytes)}（主库 {formatBytes(db.db_bytes)} / WAL {formatBytes(db.wal_bytes)} / 可回收 {formatBytes(db.reclaimable_bytes)}）
            </span>
          </div>
        )}
      />
      <div className="ui-table-card">
        <div className="traffic-table-wrap">
          <table className="traffic-table">
            <thead>
              <tr>
                <th>表名</th>
                <th className="is-num">行数</th>
                <th className="is-num">占用大小</th>
                <th className="is-num">库内占比</th>
              </tr>
            </thead>
            <tbody>
              {db.tables.map(tbl => (
                <tr key={tbl.name}>
                  <td><code>{tbl.name}</code>{tbl.estimated ? <span className="muted">（估算）</span> : null}</td>
                  <td className="is-num">{tbl.rows.toLocaleString()}</td>
                  <td className="is-num">{formatBytes(tbl.bytes)}</td>
                  <td className="is-num">{pctLabel(tbl.bytes, db.db_bytes)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </Card>
  )
}
