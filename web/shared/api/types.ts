import type { components } from './schema'

type S = components['schemas']

/** 生成的类型把整数写成 number | string（后端的 JSON 序列化允许字符串）：这里统一成 number。 */
type NarrowValue<V> = unknown extends V ? string : number extends V ? Exclude<V, string> : V extends readonly (infer U)[] ? NarrowValue<U>[] : V extends object ? Narrow<V> : V
type Narrow<T> = { [K in keyof T]: NarrowValue<T[K]> }

export type HostDto = Narrow<S['HostDto']>
export type HostItemDto = Narrow<S['HostItemDto']>
export type AgentDto = Narrow<S['AgentDto']>
export type NodeRuntimeLogsDto = Narrow<S['NodeRuntimeLogsDto']>
export type NodeRuntimeStatus = S['NodeRuntimeStatus']
export type AgentIpv6Dto = Narrow<S['AgentIpv6Dto']>
export type LineDto = Narrow<S['LineDto']>
export type NodeInfoDto = Narrow<S['NodeInfoDto']>
export type AboutDto = Narrow<S['AboutDto']>
export type BuildDto = Narrow<S['BuildDto']>
export type BuildInfoDto = Narrow<S['BuildInfoDto']>
export type BackendUpdateDto = Narrow<S['BackendUpdateDto']>
export type NodeBuildDto = Narrow<S['NodeBuildDto']>
export type NodeUpdateDto = Narrow<S['NodeUpdateDto']>
export type NodeOwnerDto = Narrow<S['NodeOwnerDto']>
export type ReleaseDto = Narrow<S['ReleaseDto']>
export type ReleaseKeysDto = Narrow<S['ReleaseKeysDto']>
export type ReleaseKeyDto = Narrow<S['ReleaseKeyDto']>
export type LinkDto = Narrow<S['LinkDto']>
export type LinkRetryDto = Narrow<S['LinkRetryDto']>
export type LinkMatrixDto = Narrow<S['LinkMatrixDto']>
export type OverviewDto = Narrow<S['OverviewDto']>
export type OverviewLineDto = Narrow<S['OverviewLineDto']>
export type SeriesDto = Narrow<S['SeriesDto']>
export type CompareDto = Narrow<S['CompareDto']>
export type SummaryDto = Narrow<S['SummaryDto']>
export type TaskDto = Narrow<S['TaskDto']>
export type TestDto = Narrow<S['TestDto']>
export type TestResultDto = Narrow<S['TestResultDto']>
export type ScoreDto = Narrow<S['ScoreDto']>
export type PlanDto = Narrow<S['PlanDto']>
export type KindDto = Narrow<S['KindDto']>
export type ParamDto = Narrow<S['ParamDto']>
export type MetricDto = Narrow<S['MetricDto']>
export type JoinTokenDto = Narrow<S['JoinTokenDto']>
export type CreatedJoinTokenDto = Narrow<S['CreatedJoinTokenDto']>
export type ComposeInstallDto = Narrow<S['ComposeInstallDto']>
export type ApiTokenDto = Narrow<S['ApiTokenDto']>
export type CreatedApiTokenDto = Narrow<S['CreatedApiTokenDto']>
export type CapabilityCatalogDto = Narrow<S['CapabilityCatalogDto']>
export type PasskeyDto = Narrow<S['PasskeyDto']>
export type TrustStateDto = Narrow<S['TrustStateDto']>
export type SignedStatementDto = Narrow<S['SignedStatementDto']>
export type PasskeyCreationOptionsDto = Narrow<S['PasskeyCreationOptionsDto']>
export type PasskeyRequestOptionsDto = Narrow<S['PasskeyRequestOptionsDto']>
export type MeDto = Narrow<S['MeDto']>
export type SettingDto = Narrow<S['SettingDto']>
export type UserDto = Narrow<S['UserDto']>
export type EventDto = Narrow<S['EventDto']>
export type AuditDto = Narrow<S['AuditDto']>
export type GapDto = Narrow<S['GapDto']>
export type RecomputeDto = Narrow<S['RecomputeDto']>
export type RawChunkMetaDto = Narrow<S['RawChunkMetaDto']>
export type LoginResponse = Narrow<S['LoginResponse']>
export type SetupStatusDto = Narrow<S['SetupStatusDto']>

export interface Page<T> {
  items: T[]
  next_cursor?: string | null
}

/** 后端数字有时按 integer|string 声明：统一成 number。 */
export const n = (v: number | string | null | undefined): number => (v === null || v === undefined ? 0 : Number(v))

export interface TargetDto {
  task_id: string
  agent_id: string
  agent_name: string
  kind: string
  target: string
  status: 'running' | 'waiting' | 'stale' | 'rejected' | 'offline'
  reason?: string | null
  last_sample?: string | null
  from: string
  to: string
  step: string
  t: number[]
  values: Record<string, (number | null)[]>
  summary: { metrics: Record<string, number | null>; samples: Record<string, number>; coverage: number }
}

export interface AdaptiveBucketDto {
  start: string
  quiet_seconds: number
  watch_seconds: number
  active_seconds: number
  dead_seconds: number
  average_hz: number | null
  changes: number
  max_loss_pct: number
}

export interface AdaptiveChangeDto {
  at: string
  kind: string
  from: string
  to: string
  hz: number
  reason: string
  loss_pct: number
  sent: number
  lost: number
}

export interface AdaptiveDto {
  line_id: string
  from: string
  to: string
  step: string
  kinds: { kind: string; buckets: AdaptiveBucketDto[] }[]
  changes: AdaptiveChangeDto[]
}

export interface RouteHopDto {
  ttl: number
  rtt_ms: number[]
  lost: number
  line: string | null
}

export interface RouteDto {
  reached: boolean
  line: string | null
  line_name: string | null
  final_rtt_ms: number | null
  elapsed_ms: number
  hops: RouteHopDto[]
}

export interface TraceSummaryDto {
  id: number
  at: string
  ip_version: string
  direction: 'fwd' | 'rev'
  source: 'peak' | 'baseline' | 'quality' | 'manual'
  reached: boolean
  route_key: string | null
  line: string | null
  line_name: string | null
  final_rtt_ms: number | null
}

export interface TraceDto {
  summary: TraceSummaryDto
  hops: RouteHopDto[]
}

export interface TraceJobDto {
  id: string
  state: 'queued' | 'running' | 'done' | 'failed'
  agent_id: string
  route: RouteDto | null
  error: string | null
}
