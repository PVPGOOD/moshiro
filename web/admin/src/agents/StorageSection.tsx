import { useCallback, useEffect, useState } from 'react'
import { api, errorMessage, type MigrateInspectReport, type StorageOverview } from '../api'
import { Badge, Card, CardHeader, EmptyState, MetricSummaryCard } from '../components'
import { StorageASNCacheCard } from './StorageASNCacheCard'
import { StorageDBCard } from './StorageDBCard'
import { StorageFilesCard } from './StorageFilesCard'
import { formatBytes } from './storageFormat'

export function StorageSection() {
  const [data, setData] = useState<StorageOverview | null>(null)
  const [inspect, setInspect] = useState<MigrateInspectReport | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState('')
  const [error, setError] = useState('')

  const load = useCallback(async (signal?: AbortSignal) => {
    setLoading(true)
    setError('')
    try {
      const [ov, rep] = await Promise.all([
        api.storageOverview(signal),
        api.storageMigrateInspect(signal).catch(() => null),
      ])
      if (signal?.aborted) return
      setData(ov)
      setInspect(rep)
    } catch (err) {
      if (!signal?.aborted) setError(errorMessage(err))
    } finally {
      if (!signal?.aborted) setLoading(false)
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    void load(controller.signal)
    return () => controller.abort()
  }, [load])

  const runBusy = async (fn: () => Promise<string>, reloadAfter = true) => {
    setBusy(true)
    setError('')
    setNotice('')
    try {
      setNotice(await fn())
      if (reloadAfter) await load()
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const handleCompact = (fullVacuum: boolean) => runBusy(async () => {
    await api.storageCompact(fullVacuum)
    return fullVacuum ? '已完成全量压缩与 WAL 截断。' : '已完成冷数据封块、增量回收与 WAL 截断。'
  })

  const handlePrune = (dryRun: boolean) => runBusy(async () => {
    const res = await api.storagePrune(dryRun)
    const m = res.moshiro || {}
    const msg = `探针明细 ${m.probe_rows ?? 0} 条、RTT 样本 ${m.rtt_samples_stripped ?? 0} 条、诊断明细 ${m.diag_rows ?? 0} 条、HTTP 日志 ${res.traffic_rows ?? 0} 条、进程快照 ${res.proc_hot_rows ?? 0} 行 / ${res.proc_chunks ?? 0} 块`
    return dryRun ? `预检可清理：${msg}` : `已清理：${msg}`
  }, !dryRun)

  const handleRefreshASN = (source: string) => runBusy(async () => {
    const res = await api.storageRefreshASN(source)
    const okCount = Object.values(res.results || {}).filter(v => v === 'ok').length
    const total = Object.keys(res.results || {}).length
    return res.error ? `部分源刷新失败（成功 ${okCount}/${total}）：${res.error}` : `已重新下载 ${source}（成功 ${okCount}/${total}）。`
  })

  const handleDeleteFile = (relPath: string) => runBusy(async () => {
    const res = await api.storageDeleteFile(relPath, false)
    return `已删除 ${res.file.path}（释放 ${formatBytes(res.file.bytes)}）。`
  })

  const handleCleanLegacy = (dryRun: boolean) => runBusy(async () => {
    const res = await api.storageCleanLegacy(dryRun)
    return dryRun
      ? `发现 ${res.count} 个遗留文件，共可释放 ${formatBytes(res.total_bytes)}。`
      : `已清理 ${res.count} 个遗留文件，释放 ${formatBytes(res.total_bytes)}。`
  }, !dryRun)

  const totalReclaimable = (data?.databases || []).reduce((acc, db) => acc + (db.reclaimable_bytes || 0), 0)
  const totalWAL = (data?.databases || []).reduce((acc, db) => acc + (db.wal_bytes || 0), 0)
  const pendingSteps = (inspect?.steps || []).filter(s => s.status === 'planned')

  return (
    <div className="ui-stack">
      {error && <p className="error" role="alert">{error}</p>}
      {notice && <p className="muted" role="status">{notice}</p>}

      {data && (
        <MetricSummaryCard
          label="data 目录总占用"
          value={formatBytes(data.total_bytes)}
          badge={(
            <Badge tone={totalWAL > (data.policy?.journal_size_limit_mb ?? 4) * 1024 * 1024 ? 'warning' : 'success'}>
              {data.data_dir}
            </Badge>
          )}
          metrics={[
            { label: '分区剩余', value: data.disk_total_bytes > 0 ? formatBytes(data.disk_free_bytes) : '—', hint: data.disk_total_bytes > 0 ? `总 ${formatBytes(data.disk_total_bytes)}` : '未知' },
            { label: 'WAL 占用', value: formatBytes(totalWAL), hint: `上限 ${data.policy?.journal_size_limit_mb ?? 4} MB/库` },
            { label: '可回收空闲页', value: formatBytes(totalReclaimable), hint: `编码 ${data.policy?.codec ?? 'zlib'}` },
            { label: '遗留文件', value: data.legacy_count ?? 0, hint: formatBytes(data.legacy_bytes ?? 0) },
          ]}
        />
      )}

      <Card>
        <CardHeader
          title="目录类别占比"
          extra={(
            <div className="row-actions">
              <button type="button" className="button secondary" disabled={busy || loading} onClick={() => void handlePrune(true)}>清理预检</button>
              <button type="button" className="button secondary" disabled={busy || loading} onClick={() => void handleCompact(false)}>增量压缩</button>
              <button type="button" className="button secondary" disabled={loading || busy} onClick={() => void load()}>刷新</button>
            </div>
          )}
        />
        <div className="ui-table-card">
          <div className="traffic-table-wrap">
            <table className="traffic-table">
              <thead>
                <tr>
                  <th>类别</th>
                  <th className="is-num">占用空间</th>
                  <th className="is-num">占比</th>
                </tr>
              </thead>
              {data && data.categories.length > 0 && (
                <tbody>
                  {data.categories.map(cat => (
                    <tr key={cat.code}>
                      <td>{cat.label}</td>
                      <td className="is-num"><strong>{formatBytes(cat.bytes)}</strong></td>
                      <td className="is-num">{cat.percent.toFixed(2)}%</td>
                    </tr>
                  ))}
                </tbody>
              )}
            </table>
          </div>
          {!loading && (!data || data.categories.length === 0) && (
            <EmptyState title="暂无磁盘统计" description="刷新后查看 Backend 数据目录的真实占比。" />
          )}
        </div>
      </Card>

      {data && (
        <StorageASNCacheCard
          sources={data.asn_sources || []}
          busy={busy}
          loading={loading}
          onRefresh={src => void handleRefreshASN(src)}
          onDeleteFile={p => void handleDeleteFile(p)}
        />
      )}

      {data && (
        <StorageFilesCard
          files={data.largest_files || []}
          totalBytes={data.total_bytes}
          legacyCount={data.legacy_count ?? 0}
          busy={busy}
          onRefreshSource={src => void handleRefreshASN(src)}
          onDeleteFile={p => void handleDeleteFile(p)}
          onCleanLegacy={dry => void handleCleanLegacy(dry)}
        />
      )}

      {(data?.databases || []).map(db => <StorageDBCard key={db.label} db={db} />)}

      {pendingSteps.length > 0 && (
        <Card>
          <CardHeader title={`待执行迁移项（${pendingSteps.length}）`} />
          <div className="ui-table-card">
            <div className="traffic-table-wrap">
              <table className="traffic-table">
                <thead>
                  <tr><th>目标</th><th>说明</th><th>详情</th></tr>
                </thead>
                <tbody>
                  {pendingSteps.map(step => (
                    <tr key={step.id}>
                      <td><code>{step.target}</code></td>
                      <td>{step.description}</td>
                      <td className="muted">{step.detail || '—'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        </Card>
      )}
    </div>
  )
}
