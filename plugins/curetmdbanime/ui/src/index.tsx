import { useCallback, useEffect, useMemo, useRef, useState, type ComponentType, type ReactNode, type ChangeEvent, type FormEvent } from 'react'
import { isRecord } from './type-guard'

type JsonRecord = Record<string, unknown>
type Timestamp = string | number | null | undefined
type HostProps = { children?: ReactNode; [key: string]: unknown }
type HostComponent = ComponentType<HostProps>
type UIName = 'Surface' | 'Well' | 'SectionHeader' | 'SettingRow' | 'ChoiceChip' | 'SegmentedControl'
  | 'Button' | 'Badge' | 'InlineNote' | 'Input' | 'SearchInput' | 'Label' | 'NumberInput' | 'Select'
  | 'Switch' | 'Checkbox' | 'EmptyState' | 'UnsavedChangesBar' | 'ConfirmDialog' | 'Dialog'
  | 'DialogContent' | 'DialogHeader' | 'DialogTitle' | 'DialogDescription' | 'DialogBody' | 'DialogFooter'
interface HostUI extends Record<UIName, HostComponent> {
  MetricTile?: HostComponent
  useUnsavedGuard: (dirty: boolean, options?: { count?: number }) => { guardDialog: ReactNode; confirmLeave: (proceed: () => void) => void }
}
interface PluginSDK {
  ui: HostUI
  lucide: Record<string, ComponentType<{ className?: string }>>
  api: {
    get: (path: string, params?: Record<string, string | number | boolean>) => Promise<unknown>
    post: (path: string, body?: unknown) => Promise<unknown>
  }
  toast: { success: (message: string) => void }
  openLogModal?: (options: { scope: string }) => void
}
interface PluginPanelProps { pluginId: string; sdk: PluginSDK }
type View = 'overview' | 'config' | 'simulate' | 'history' | 'upstreams'
interface ConfigDraft {
  enabled: boolean
  service_mode: 'local' | 'external'
  external_url: string
  management_token: string
  management_token_set: boolean
  clear_management_token: boolean
  external_tmdb_api_key: string
  external_tmdb_api_key_set: boolean
  clear_external_tmdb_api_key: boolean
  bangumi_api_url: string
  tvdb_api_url: string
  reference_priority: string
  bangumi_use_proxy: boolean
  enable_correction: boolean
  assume_season_by_window: boolean
  production_cycle_gap_days: number
  grace_episodes: number
  source: string
  port: number
  history_max_records: number
}
interface Point { season: number; episode: number }
interface EpisodeRange { begin: Point; end: Point }
interface Decision {
  before: EpisodeRange; after: EpisodeRange; updated: boolean; status?: string
  reason: string; strategy: string; evidence?: string[]
}
interface HistoryRecord {
  id: string; time: string; tmdb_id?: number; title: string; resource_title?: string
  before: string | EpisodeRange; after: string | EpisodeRange; updated: boolean
  reason?: string; strategy?: string; stage?: string; count: number; counts?: Record<string, number>
  status?: string; result?: string
}
interface HistoryPage { items: HistoryRecord[]; total: number; page: number; page_size: number; retention_days?: number }
interface ServiceStatus {
  state?: string; mode?: string; active?: boolean; core_compatible?: boolean; error?: string
  address?: string; version?: string; installed_version?: string; health?: { version?: string }; cache?: unknown
}
interface Overview {
  config: ConfigDraft; status: ServiceStatus
  stats: { total_calls?: number; updated_calls?: number; last_hit_at?: Timestamp }
  history: HistoryRecord[]; upstreams: UpstreamSample[]
}
interface ProbeResult { state?: unknown; upstreams: UpstreamSample[] }
interface ShowSeason { season_number: number; episode_count?: number; episodes?: unknown[] }
interface ShowDetail { name?: string; tmdb_id?: number; anime?: boolean; source?: string; seasons?: ShowSeason[] }
interface SimForm {
  tmdb_id: number | null; title: string; subtitle: string; publish_date: string
  season: number | null; episode: number | null
  season_end: number | null; episode_end: number | null; explicit_season: boolean
}
interface MappingPair { before: Point; after: Point }
interface MappingResult { show?: ShowDetail; pairs: MappingPair[]; tmdb_id: number }
interface UpstreamSample {
  name?: string; state?: string; reachable?: boolean | null; available?: boolean | null
  status_code?: number | null; latency_ms?: number | null; message?: string
  slot_start?: number | string; slot_end?: number | string; checked_at?: number | string | null
}
interface UpstreamStats {
  sample_count: number; reachable_count: number; reachability_percent: number | null
  latency_sample_count: number; avg_latency_ms: number | null; p90_latency_ms: number | null
}
interface UpstreamSeries {
  name: string; latest: UpstreamSample | null; samples: UpstreamSample[]; stats: UpstreamStats
}
interface UpstreamHistory { series: UpstreamSeries[]; window_start?: Timestamp; window_end?: Timestamp }
interface LogPage { items: { time: string; level: string; message: string }[]; total: number }

const DEFAULT_CONFIG: ConfigDraft = {
  enabled: false, service_mode: 'local', external_url: 'http://127.0.0.1:8632',
  management_token: '', management_token_set: false, clear_management_token: false,
  external_tmdb_api_key: '', external_tmdb_api_key_set: false, clear_external_tmdb_api_key: false,
  bangumi_api_url: 'https://api.bgm.tv', tvdb_api_url: 'https://api4.thetvdb.com/v4',
  reference_priority: 'tvdb,bangumi', bangumi_use_proxy: true, enable_correction: true,
  assume_season_by_window: false, production_cycle_gap_days: 70, grace_episodes: 2,
  source: 'https://raw.githubusercontent.com/wikrin/CureTMDb/main/tv.json',
  port: 8632, history_max_records: 10000,
}
const EMPTY_SIM: SimForm = {
  tmdb_id: null, title: '', subtitle: '', publish_date: '', season: 1, episode: 1,
  season_end: null, episode_end: null, explicit_season: false,
}
const CONFIG_KEYS = Object.keys(DEFAULT_CONFIG).filter(k => !k.endsWith('_set')) as (keyof ConfigDraft)[]
const RESULT_OPTIONS = [
  { value: '', label: '全部结果' }, { value: 'changed', label: '已修正' },
  { value: 'unchanged', label: '未改动' }, { value: 'skipped', label: '已跳过' },
  { value: 'failed', label: '失败' },
]
const REFERENCE_OPTIONS = [
  { value: 'tvdb,bangumi', label: 'TVDB → Bangumi（默认）' },
  { value: 'bangumi,tvdb', label: 'Bangumi → TVDB' },
  { value: 'tvdb', label: '仅 TVDB' }, { value: 'bangumi', label: '仅 Bangumi' },
]

function errorText(error: unknown, fallback: string): string {
  if (error instanceof Error && error.message.trim()) return error.message
  return isRecord(error) && typeof error.message === 'string' && error.message.trim() ? error.message : fallback
}
function envelope(response: unknown): { data: unknown; message: string } {
  if (isRecord(response) && typeof response.success === 'boolean') {
    const message = typeof response.message === 'string' ? response.message : ''
    if (!response.success) throw new Error(message || '请求失败')
    return { data: response.data, message }
  }
  return { data: response, message: '' }
}
function isOverview(data: unknown): data is JsonRecord & { config: JsonRecord; status: JsonRecord } {
  return isRecord(data) && isRecord(data.config) && isRecord(data.status)
}
function stringValue(value: unknown, fallback = ''): string { return typeof value === 'string' ? value : fallback }
function numberValue(value: unknown, fallback: number): number { return typeof value === 'number' && Number.isFinite(value) ? value : fallback }
function boolValue(value: unknown, fallback: boolean): boolean { return typeof value === 'boolean' ? value : fallback }
function timestamp(value: unknown): Timestamp { return typeof value === 'number' || typeof value === 'string' ? value : null }
function normalizeConfig(raw: JsonRecord): ConfigDraft {
  return {
    enabled: boolValue(raw.enabled, false), service_mode: raw.service_mode === 'external' ? 'external' : 'local',
    external_url: stringValue(raw.external_url),
    // Never echo returned secret values or send a masked value back as a new credential.
    management_token: '', management_token_set: boolValue(raw.management_token_set, Boolean(raw.management_token)), clear_management_token: false,
    external_tmdb_api_key: '', external_tmdb_api_key_set: boolValue(raw.external_tmdb_api_key_set, Boolean(raw.external_tmdb_api_key)), clear_external_tmdb_api_key: false,
    bangumi_api_url: stringValue(raw.bangumi_api_url, DEFAULT_CONFIG.bangumi_api_url),
    tvdb_api_url: stringValue(raw.tvdb_api_url, DEFAULT_CONFIG.tvdb_api_url),
    reference_priority: stringValue(raw.reference_priority, DEFAULT_CONFIG.reference_priority),
    bangumi_use_proxy: boolValue(raw.bangumi_use_proxy, true), enable_correction: boolValue(raw.enable_correction, true),
    assume_season_by_window: boolValue(raw.assume_season_by_window, false),
    production_cycle_gap_days: numberValue(raw.production_cycle_gap_days, 70), grace_episodes: numberValue(raw.grace_episodes, 2),
    source: raw.source === null ? '' : stringValue(raw.source, DEFAULT_CONFIG.source),
    port: numberValue(raw.port, 8632), history_max_records: numberValue(raw.history_max_records, 10000),
  }
}
function configPayload(draft: ConfigDraft): JsonRecord {
  const result: JsonRecord = {}
  for (const key of CONFIG_KEYS) result[key] = draft[key]
  result.external_url = draft.external_url.trim().replace(/\/+$/, '')
  result.reference_priority = draft.reference_priority.trim().toLowerCase()
  return result
}
function isValidHttpURL(raw: string): boolean {
  try {
    const url = new URL(raw)
    return ['http:', 'https:'].includes(url.protocol) && Boolean(url.hostname) && !url.username && !url.password && !url.search && !url.hash
  } catch { return false }
}
function validateConfig(draft: ConfigDraft): string[] {
  const errors: string[] = []
  const externalURL = draft.external_url.trim()
  if (draft.service_mode === 'external') {
    if (!externalURL || !isValidHttpURL(externalURL)) {
      errors.push('外部服务地址必须为不含账号、查询参数或片段的 HTTP(S) 基础地址。')
    }
  } else if (externalURL && !isValidHttpURL(externalURL)) {
    errors.push('外部服务地址格式无效，请切换到「外部服务」模式修正或清空。')
  }
  const tvdbURL = draft.tvdb_api_url.trim()
  if (!tvdbURL || !isValidHttpURL(tvdbURL)) {
    errors.push('TVDB API 地址必须为不含账号、查询参数或片段的 HTTP(S) 地址。')
  }
  const bangumiURL = draft.bangumi_api_url.trim().replace(/\/+$/, '')
  if (!bangumiURL || !isValidHttpURL(bangumiURL)) {
    errors.push('Bangumi API 地址必须为不含账号、查询参数或片段的 HTTP(S) 地址。')
  } else if (draft.bangumi_use_proxy && bangumiURL !== DEFAULT_CONFIG.bangumi_api_url) {
    errors.push('启用 Bangumi 代理时必须使用默认地址 https://api.bgm.tv；自定义地址请先关闭代理。')
  }
  const sourceURL = draft.source.trim()
  if (sourceURL && !isValidHttpURL(sourceURL)) {
    errors.push('自定义分季 JSON 数据源必须为不含账号、查询参数或片段的 HTTP(S) 地址。')
  }
  const references = draft.reference_priority.split(',').map(v => v.trim().toLowerCase())
  if (references.some(v => !['tvdb', 'bangumi'].includes(v)) || new Set(references).size !== references.length) {
    errors.push('分季参照源仅支持 tvdb、bangumi，且不能重复或包含空项。')
  }
  for (const [key, label, min, max] of [
    ['production_cycle_gap_days', '制作周期切分间隔', 20, 365],
    ['grace_episodes', '最新季越界宽限', 0, 5], ['port', '兼容监听端口', 1024, 65535],
    ['history_max_records', '历史保留资源数', 100, 100000],
  ] as const) {
    if (!Number.isInteger(draft[key]) || draft[key] < min || draft[key] > max) errors.push(`${label}须为 ${min}–${max} 的整数。`)
  }
  return errors
}
function timeText(value: unknown): string {
  if (typeof value !== 'string' && typeof value !== 'number' || value === '') return '—'
  const date = new Date(typeof value === 'number' ? (value < 1e12 ? value * 1000 : value) : value)
  return Number.isNaN(date.getTime()) ? String(value) : date.toLocaleString('zh-CN', { hour12: false })
}
function parsePoint(value: unknown): Point {
  if (!isRecord(value) || typeof value.season !== 'number' || typeof value.episode !== 'number'
    || !Number.isInteger(value.season) || !Number.isInteger(value.episode)) throw new Error('响应包含无效的季集坐标。')
  return { season: value.season, episode: value.episode }
}
function parseRange(value: unknown): EpisodeRange {
  if (!isRecord(value)) throw new Error('响应包含无效的季集范围。')
  return { begin: parsePoint(value.begin), end: parsePoint(value.end) }
}
function pointText(point: Point): string {
  return `S${String(point.season).padStart(2, '0')}E${String(point.episode).padStart(2, '0')}`
}
function rangeText(range: string | EpisodeRange | undefined): string {
  if (typeof range === 'string') return range || '—'
  if (!range) return '—'
  const begin = pointText(range.begin), end = pointText(range.end)
  return begin === end ? begin : `${begin} – ${end}`
}
function statusInfo(status: unknown): { label: string; tone: string } {
  switch (String(status || '').toLowerCase()) {
    case 'running': case 'active': case 'ready': return { label: '运行中', tone: 'ok' }
    case 'stopped': return { label: '已停止', tone: 'neutral' }
    case 'disabled': return { label: '未启用', tone: 'neutral' }
    case 'degraded': return { label: '部分上游异常', tone: 'warn' }
    case 'incompatible': return { label: '宿主不兼容', tone: 'err' }
    case 'starting': return { label: '启动中', tone: 'info' }
    case 'connecting': return { label: '连接中', tone: 'info' }
    case 'error': case 'failed': case 'unhealthy': return { label: '异常', tone: 'err' }
    default: return { label: status ? String(status) : '—', tone: 'neutral' }
  }
}
function resultInfo(record: Pick<HistoryRecord, 'status' | 'result' | 'updated'>): { label: string; tone: string } {
  const status = record.status || record.result || (record.updated === true ? 'changed' : record.updated === false ? 'unchanged' : '')
  switch (status) {
    case 'changed': return { label: '已修正', tone: 'ok' }
    case 'unchanged': return { label: '未改动', tone: 'neutral' }
    case 'skipped': return { label: '已跳过', tone: 'warn' }
    case 'failed': return { label: '失败', tone: 'err' }
    default: return { label: status || '未知', tone: 'neutral' }
  }
}
function parseHistoryRecord(value: unknown): HistoryRecord {
  if (!isRecord(value) || typeof value.id !== 'string' || typeof value.updated !== 'boolean' || typeof value.count !== 'number') {
    throw new Error('修正历史包含无效的记录。')
  }
  let counts: Record<string, number> | undefined
  if (isRecord(value.counts)) {
    counts = {}
    for (const [k, v] of Object.entries(value.counts)) {
      if (typeof v === 'number' && Number.isFinite(v)) counts[k] = v
    }
  }
  return {
    id: value.id, time: stringValue(value.time), title: stringValue(value.title), resource_title: stringValue(value.resource_title),
    tmdb_id: typeof value.tmdb_id === 'number' ? value.tmdb_id : undefined,
    before: typeof value.before === 'string' ? value.before : parseRange(value.before),
    after: typeof value.after === 'string' ? value.after : parseRange(value.after),
    updated: value.updated, count: value.count, counts, reason: stringValue(value.reason), strategy: stringValue(value.strategy),
    stage: stringValue(value.stage), status: stringValue(value.status), result: stringValue(value.result),
  }
}
function parseMappings(data: unknown, tmdbID: number): MappingResult {
  if (!isRecord(data) || !isRecord(data.mapping)) throw new Error('映射响应格式无效：缺少 mapping 对象。')
  const pairs: MappingPair[] = []
  for (const [seasonKey, episodes] of Object.entries(data.mapping)) {
    if (!isRecord(episodes)) throw new Error('映射响应包含无效的原始季。')
    for (const [episodeKey, target] of Object.entries(episodes)) {
      const before = parsePoint({ season: Number(seasonKey), episode: Number(episodeKey) })
      pairs.push({ before, after: parsePoint(target) })
    }
  }
  pairs.sort((a, b) => a.before.season - b.before.season || a.before.episode - b.before.episode)
  const show = isRecord(data.show) ? data.show : undefined
  return { pairs, tmdb_id: tmdbID, show: show ? {
    name: stringValue(show.name), tmdb_id: typeof show.tmdb_id === 'number' ? show.tmdb_id : undefined,
    anime: typeof show.anime === 'boolean' ? show.anime : undefined, source: stringValue(show.source),
    seasons: Array.isArray(show.seasons) ? show.seasons.map(value => {
      if (!isRecord(value) || typeof value.season_number !== 'number') throw new Error('映射响应包含无效的季信息。')
      return { season_number: value.season_number, episode_count: typeof value.episode_count === 'number' ? value.episode_count : undefined,
        episodes: Array.isArray(value.episodes) ? value.episodes : undefined }
    }) : undefined,
  } : undefined }
}
function upstreamInfo(sample: UpstreamSample | null): { label: string; tone: string; cell: string } {
  if (!sample) return { label: '尚无记录', tone: 'neutral', cell: 'bg-[var(--tile-bg)]' }
  if (sample.reachable === false || sample.state === 'failed') return { label: '连接失败', tone: 'err', cell: 'bg-[var(--status-err-soft)]' }
  if (sample.available === false && sample.reachable === true || sample.state === 'degraded') {
    return { label: '已响应但不可用', tone: 'warn', cell: 'bg-[var(--status-warn-soft)]' }
  }
  if (sample.reachable === true || sample.available === true) return { label: '响应正常', tone: 'ok', cell: 'bg-[var(--status-ok-soft)]' }
  return { label: sample.checked_at == null ? '未采样' : '无法探测', tone: 'neutral', cell: 'bg-[var(--tile-bg)]' }
}
function latencyText(value: unknown): string { return typeof value === 'number' && Number.isFinite(value) ? `${value.toFixed(1)} ms` : '—' }
function parseSample(value: unknown): UpstreamSample {
  if (!isRecord(value)) throw new Error('上游检测包含无效的样本。')
  return {
    name: stringValue(value.name), state: stringValue(value.state), message: stringValue(value.message),
    reachable: value.state !== 'unknown' && typeof value.reachable === 'boolean' ? value.reachable : null,
    available: value.state !== 'unknown' && typeof value.available === 'boolean' ? value.available : null,
    status_code: typeof value.status_code === 'number' ? value.status_code : null,
    latency_ms: value.state !== 'unknown' && typeof value.latency_ms === 'number' ? value.latency_ms : null,
    slot_start: typeof value.slot_start === 'number' || typeof value.slot_start === 'string' ? value.slot_start : undefined,
    slot_end: typeof value.slot_end === 'number' || typeof value.slot_end === 'string' ? value.slot_end : undefined,
    checked_at: timestamp(value.checked_at ?? value.time),
  }
}
function latestStatuses(source: unknown): UpstreamSample[] {
  const items = Array.isArray(source) ? source : isRecord(source) && Array.isArray(source.items) ? source.items : []
  const result: UpstreamSample[] = []
  for (const item of items) {
    if (!isRecord(item) || typeof item.name !== 'string') throw new Error('上游检测响应缺少有效的来源。')
    if ('latest' in item && item.latest == null) continue
    result.push(parseSample(isRecord(item.latest) ? { ...item.latest, name: item.name } : item))
  }
  return result
}
function sampleStats(samples: UpstreamSample[]): UpstreamStats {
  let observed = 0, reachable = 0
  const latencies: number[] = []
  for (const sample of samples) {
    if (typeof sample.reachable !== 'boolean') continue
    ++observed
    if (!sample.reachable) continue
    ++reachable
    if (typeof sample.latency_ms === 'number' && Number.isFinite(sample.latency_ms)) latencies.push(sample.latency_ms)
  }
  latencies.sort((a, b) => a - b)
  return {
    sample_count: observed, reachable_count: reachable,
    reachability_percent: observed ? reachable * 100 / observed : null,
    latency_sample_count: latencies.length,
    avg_latency_ms: latencies.length ? latencies.reduce((a, b) => a + b, 0) / latencies.length : null,
    p90_latency_ms: latencies.length ? latencies[Math.ceil(latencies.length * 0.9) - 1] : null,
  }
}
function latestSample(samples: UpstreamSample[]): UpstreamSample | null {
  for (let index = samples.length - 1; index >= 0; --index) {
    if (samples[index].checked_at != null) return samples[index]
  }
  return null
}
function parseUpstreamHistory(data: unknown): UpstreamHistory {
  if (!isRecord(data) || !Array.isArray(data.items)) throw new Error('上游监测历史响应格式无效：缺少 items。')
  const series: UpstreamSeries[] = []
  if (data.items.some(item => isRecord(item) && Array.isArray(item.samples))) {
    for (const item of data.items) {
      if (!isRecord(item) || typeof item.name !== 'string' || !Array.isArray(item.samples)) throw new Error('上游监测历史缺少来源或时段样本。')
      const samples = item.samples.map(parseSample)
      series.push({ name: item.name, samples, latest: isRecord(item.latest) ? parseSample(item.latest) : latestSample(samples),
        stats: sampleStats(samples) })
    }
  } else {
    // Native half-hour batches: display returned slots only, never invent missing samples.
    const grouped = new Map<string, UpstreamSample[]>()
    for (const slot of data.items) {
      if (!isRecord(slot)) throw new Error('上游监测历史包含无效的半小时时段。')
      const entries = Array.isArray(slot.items) ? slot.items : Array.isArray(slot.upstreams) ? slot.upstreams : null
      if (!entries) throw new Error('上游监测历史包含无效的半小时时段。')
      for (const value of entries) {
        const sample = parseSample(value)
        if (!sample.name) throw new Error('上游监测样本缺少来源。')
        const rows = grouped.get(sample.name) || []
        rows.push({ ...sample, slot_start: sample.slot_start ?? timestamp(slot.slot_start ?? slot.slot) ?? undefined,
          slot_end: sample.slot_end ?? timestamp(slot.slot_end) ?? undefined, checked_at: sample.checked_at ?? timestamp(slot.checked_at ?? slot.time) })
        grouped.set(sample.name, rows)
      }
    }
    for (const [name, samples] of grouped) series.push({ name, samples, latest: latestSample(samples), stats: sampleStats(samples) })
  }
  return { series, window_start: timestamp(data.window_start), window_end: timestamp(data.window_end) }
}

export default function CureTMDbAnimePanel({ pluginId = 'CureTMDbAnime', sdk }: PluginPanelProps) {
  const { ui, api, toast, lucide, openLogModal } = sdk
  const {
    Surface, Well, SectionHeader, SettingRow, ChoiceChip, SegmentedControl, Button, Badge,
    InlineNote, Input, SearchInput, Label, NumberInput, Select, Switch, Checkbox, EmptyState,
    UnsavedChangesBar, ConfirmDialog, Dialog, DialogContent, DialogHeader, DialogTitle,
    DialogDescription, DialogBody, DialogFooter, MetricTile: HostMetricTile,
  } = ui
  const { Activity, Play, Pause, RefreshCw, RotateCcw, ScrollText, Trash2, FlaskConical, Search } = lucide
  const MetricTile = HostMetricTile || (({ label, value, hint, tone }: { label: ReactNode; value: ReactNode; hint?: ReactNode; tone?: string }) => {
    const valueTone = tone === 'ok' ? 'text-[var(--status-ok)]' : tone === 'err' ? 'text-[var(--status-err)]' : tone === 'warn' ? 'text-[var(--status-warn)]' : tone === 'info' ? 'text-[var(--status-info)]' : 'text-[var(--fg-primary)]'
    return <Surface padding="sm">
      <p className="text-xs font-medium text-[var(--fg-muted)]">{label}</p>
      <p className={`mt-1.5 text-[20px] font-semibold leading-7 tracking-[-0.02em] tabular-nums break-words ${valueTone}`}>{value}</p>
      {hint && <p className="mt-1 text-xs leading-4 text-[var(--fg-muted)] break-words">{hint}</p>}
    </Surface>
  })
  const base = `plugin/${encodeURIComponent(pluginId)}/action`
  const mounted = useRef(true)
  const overviewSeq = useRef(0), historySeq = useRef(0), mappingSeq = useRef(0)
  const simSeq = useRef(0), upstreamSeq = useRef(0), probeSeq = useRef(0), logsSeq = useRef(0)
  const mutation = useRef(false)
  const [view, setView] = useState<View>('overview')
  const [overview, setOverview] = useState<Overview | null>(null)
  const [overviewLoading, setOverviewLoading] = useState(false)
  const [overviewError, setOverviewError] = useState('')
  const [draft, setDraft] = useState<ConfigDraft>({ ...DEFAULT_CONFIG })
  const [saved, setSaved] = useState<ConfigDraft | null>(null)
  const [busy, setBusy] = useState<string | null>(null)
  const [actionError, setActionError] = useState('')
  const [configError, setConfigError] = useState('')
  const [resetOpen, setResetOpen] = useState(false)
  const [controlConfirm, setControlConfirm] = useState<'stop' | 'restart' | null>(null)
  const [cacheOpen, setCacheOpen] = useState(false)
  const [cacheID, setCacheID] = useState('')
  const [cacheError, setCacheError] = useState('')
  const [simForm, setSimForm] = useState<SimForm>({ ...EMPTY_SIM })
  const [simResult, setSimResult] = useState<Decision | null>(null)
  const [simLoading, setSimLoading] = useState(false)
  const [simError, setSimError] = useState('')
  const [mappingID, setMappingID] = useState('')
  const [mappingResult, setMappingResult] = useState<MappingResult | null>(null)
  const [mappingLoading, setMappingLoading] = useState(false)
  const [mappingError, setMappingError] = useState('')
  const [history, setHistory] = useState<HistoryPage | null>(null)
  const [historyLoading, setHistoryLoading] = useState(false)
  const [historyError, setHistoryError] = useState('')
  const [historyPage, setHistoryPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [queryInput, setQueryInput] = useState('')
  const [query, setQuery] = useState('')
  const [historyStatus, setHistoryStatus] = useState('')
  const [historyReload, setHistoryReload] = useState(0)
  const [selected, setSelected] = useState<string[]>([])
  const [deleteIDs, setDeleteIDs] = useState<string[] | null>(null)
  const [cleanupConfirm, setCleanupConfirm] = useState<'expired' | 'filtered' | null>(null)
  const [upstreamHistory, setUpstreamHistory] = useState<UpstreamHistory | null>(null)
  const [upstreamLoading, setUpstreamLoading] = useState(false)
  const [upstreamError, setUpstreamError] = useState('')
  const [upstreamReload, setUpstreamReload] = useState(0)
  const [probe, setProbe] = useState<ProbeResult | null>(null)
  const [probing, setProbing] = useState(false)
  const [probeError, setProbeError] = useState('')
  const [logsOpen, setLogsOpen] = useState(false)
  const [logs, setLogs] = useState<LogPage | null>(null)
  const [logsLoading, setLogsLoading] = useState(false)
  const [logsError, setLogsError] = useState('')

  const dirtyCount = useMemo(() => saved ? CONFIG_KEYS.filter(key => draft[key] !== saved[key]).length : 0, [draft, saved])
  const isDirty = dirtyCount > 0
  const unsavedGuard = ui.useUnsavedGuard(isDirty, { count: dirtyCount })
  const validation = useMemo(() => validateConfig(draft), [draft])
  const acceptOverview = useCallback((data: unknown, syncConfig: boolean) => {
    if (!isOverview(data)) throw new Error('概览响应格式无效：缺少配置或服务状态。')
    const config = normalizeConfig(data.config)
    const rawStatus = data.status
    const rawStats: JsonRecord = isRecord(data.stats) ? data.stats : {}
    const health = isRecord(rawStatus.health) ? rawStatus.health : undefined
    const status: ServiceStatus = {
      state: stringValue(rawStatus.state), mode: stringValue(rawStatus.mode), error: stringValue(rawStatus.error),
      address: stringValue(rawStatus.address), version: stringValue(rawStatus.version), installed_version: stringValue(rawStatus.installed_version),
      active: typeof rawStatus.active === 'boolean' ? rawStatus.active : undefined,
      core_compatible: typeof rawStatus.core_compatible === 'boolean' ? rawStatus.core_compatible : undefined,
      cache: rawStatus.cache, health: health ? { version: stringValue(health.version) } : undefined,
    }
    const next: Overview = { config, status, stats: {
      total_calls: typeof rawStats.total_calls === 'number' ? rawStats.total_calls : undefined,
      updated_calls: typeof rawStats.updated_calls === 'number' ? rawStats.updated_calls : undefined,
      last_hit_at: timestamp(rawStats.last_hit_at),
    }, history: Array.isArray(data.history) ? data.history.map(parseHistoryRecord) : [], upstreams: latestStatuses(data.upstreams) }
    setOverview(next); setOverviewError('')
    if (syncConfig) { setSaved(config); setDraft({ ...config }) }
  }, [])
  const loadOverview = useCallback(async (syncConfig = false) => {
    const seq = ++overviewSeq.current
    setOverviewLoading(true); setOverviewError('')
    try {
      const { data } = envelope(await api.get(`${base}/overview`))
      if (mounted.current && seq === overviewSeq.current) acceptOverview(data, syncConfig)
    } catch (error) {
      if (mounted.current && seq === overviewSeq.current) setOverviewError(errorText(error, '服务概览加载失败。'))
    } finally { if (mounted.current && seq === overviewSeq.current) setOverviewLoading(false) }
  }, [api, base, acceptOverview])
  useEffect(() => {
    mounted.current = true
    void loadOverview(true)
    return () => { mounted.current = false }
  }, [loadOverview])
  const updateConfig = (patch: Partial<ConfigDraft>) => { setDraft(prev => ({ ...prev, ...patch })); setConfigError('') }
  const discard = () => { if (saved) setDraft({ ...saved }); setConfigError('') }

  const saveConfig = async () => {
    if (mutation.current || !saved || !isDirty || validation.length) return
    mutation.current = true; setBusy('save'); setConfigError('')
    try {
      const { data, message } = envelope(await api.post(`${base}/save_config`, { config: configPayload(draft) }))
      if (!mounted.current) return
      ++overviewSeq.current; setOverviewLoading(false)
      if (isOverview(data)) acceptOverview(data, true)
      else await loadOverview(true)
      toast.success(message || '配置已保存')
    } catch (error) { if (mounted.current) setConfigError(errorText(error, '配置保存失败。')) }
    finally { mutation.current = false; if (mounted.current) setBusy(null) }
  }
  const resetDefaults = async () => {
    if (mutation.current) return
    mutation.current = true; setBusy('reset'); setConfigError('')
    try {
      const { data, message } = envelope(await api.post(`${base}/reset_defaults`, {}))
      if (!mounted.current) return
      ++overviewSeq.current; setOverviewLoading(false); acceptOverview(data, true)
      setResetOpen(false); toast.success(message || '已恢复默认配置')
    } catch (error) { if (mounted.current) { setResetOpen(false); setConfigError(errorText(error, '恢复默认配置失败。')) } }
    finally { mutation.current = false; if (mounted.current) setBusy(null) }
  }
  const control = async (action: string, tmdbID?: number): Promise<string | null> => {
    if (mutation.current) return '另一项操作尚未完成。'
    mutation.current = true; setBusy(action); setActionError('')
    try {
      const { data, message } = envelope(await api.post(`${base}/control`, { action, ...(tmdbID ? { tmdb_id: tmdbID } : {}) }))
      if (!mounted.current) return null
      ++overviewSeq.current; setOverviewLoading(false); acceptOverview(data, false)
      toast.success(message || '控制请求已完成，请以当前运行状态为准')
      return null
    } catch (error) {
      const message = errorText(error, '服务控制失败。')
      if (mounted.current) setActionError(message)
      return message
    } finally { mutation.current = false; if (mounted.current) setBusy(null) }
  }
  const clearCache = async () => {
    const value = cacheID.trim()
    if (value && (!/^\d+$/.test(value) || !Number.isSafeInteger(Number(value)) || Number(value) < 1)) {
      setCacheError('TMDB ID 须为正整数，留空表示清理全部映射缓存。'); return
    }
    const error = await control('clear_cache', value ? Number(value) : undefined)
    if (mounted.current) { if (error) setCacheError(error); else setCacheOpen(false) }
  }
  const runProbe = async () => {
    if (probing || mutation.current) return
    const seq = ++probeSeq.current
    mutation.current = true
    setProbing(true); setProbeError(''); setProbe(null)
    try {
      const { data } = envelope(await api.post(`${base}/probe`, {}))
      if (!isRecord(data)) throw new Error('手动检测响应格式无效。')
      if (mounted.current && seq === probeSeq.current) { setProbe({ state: data.state, upstreams: latestStatuses(data.upstreams) }); void loadOverview(false) }
    } catch (error) { if (mounted.current && seq === probeSeq.current) setProbeError(errorText(error, '服务检测失败。')) }
    finally { mutation.current = false; if (mounted.current && seq === probeSeq.current) setProbing(false) }
  }
  const updateSim = (patch: Partial<SimForm>) => {
    ++simSeq.current; setSimForm(prev => ({ ...prev, ...patch })); setSimResult(null); setSimError(''); setSimLoading(false)
  }
  const simulate = async () => {
    if (simLoading) return
    const { tmdb_id, title, season, episode, season_end, episode_end } = simForm
    if (typeof tmdb_id !== 'number' || !Number.isSafeInteger(tmdb_id) || tmdb_id < 1
      || typeof season !== 'number' || !Number.isSafeInteger(season) || season < 0
      || typeof episode !== 'number' || !Number.isSafeInteger(episode) || episode < 1 || !title.trim()) {
      setSimError('请填写正整数 TMDB ID、集号及媒体标题；季号须为非负整数（S00 为特别篇）。'); return
    }
    const hasEnd = season_end !== null || episode_end !== null
    if (hasEnd && (typeof season_end !== 'number' || !Number.isSafeInteger(season_end) || season_end < 0
      || typeof episode_end !== 'number' || !Number.isSafeInteger(episode_end) || episode_end < 1
      || season_end < season || season_end === season && episode_end < episode)) {
      setSimError('结束季和结束集须同时填写，且结束点不得早于起始点。'); return
    }
    const seq = ++simSeq.current
    setSimLoading(true); setSimError(''); setSimResult(null)
    try {
      const { data } = envelope(await api.post(`${base}/simulate`, {
        tmdb_id, title: title.trim(), subtitle: simForm.subtitle, publish_date: simForm.publish_date,
        season, episode, explicit_season: simForm.explicit_season,
        ...(hasEnd ? { season_end, episode_end } : {}),
      }))
      if (!mounted.current || seq !== simSeq.current) return
      if (!isRecord(data) || typeof data.updated !== 'boolean') throw new Error('推演响应缺少有效的修正决策。')
      const decision: Decision = { before: parseRange(data.before), after: parseRange(data.after), updated: data.updated,
        status: stringValue(data.status), reason: stringValue(data.reason), strategy: stringValue(data.strategy),
        evidence: Array.isArray(data.evidence) ? data.evidence.map(value => {
          if (typeof value !== 'string') throw new Error('推演响应包含无效的决策依据。')
          return value
        }) : undefined }
      if (mounted.current && seq === simSeq.current) setSimResult(decision)
    } catch (error) { if (mounted.current && seq === simSeq.current) setSimError(errorText(error, '季集推演失败。')) }
    finally { if (mounted.current && seq === simSeq.current) setSimLoading(false) }
  }
  const lookupMappings = async () => {
    const id = Number(mappingID.trim())
    if (!/^\d+$/.test(mappingID.trim()) || !Number.isSafeInteger(id) || id < 1) { setMappingError('请输入正整数 TMDB ID。'); return }
    const seq = ++mappingSeq.current
    setMappingLoading(true); setMappingError(''); setMappingResult(null)
    try {
      const { data } = envelope(await api.get(`${base}/mappings`, { tmdb_id: id }))
      if (!mounted.current || seq !== mappingSeq.current) return
      const result = parseMappings(data, id)
      if (mounted.current && seq === mappingSeq.current) setMappingResult(result)
    } catch (error) { if (mounted.current && seq === mappingSeq.current) setMappingError(errorText(error, '映射查询失败。')) }
    finally { if (mounted.current && seq === mappingSeq.current) setMappingLoading(false) }
  }
  const loadHistory = useCallback(async () => {
    const seq = ++historySeq.current
    setHistoryLoading(true); setHistoryError(''); setSelected([])
    try {
      const { data } = envelope(await api.get(`${base}/history`, { page: historyPage, page_size: pageSize, query, status: historyStatus }))
      if (!mounted.current || seq !== historySeq.current) return
      if (!isRecord(data) || !Array.isArray(data.items) || typeof data.total !== 'number' || !Number.isInteger(data.total) || data.total < 0) throw new Error('修正历史响应格式无效。')
      const retentionDays = typeof data.retention_days === 'number' && Number.isFinite(data.retention_days) ? data.retention_days : undefined
      const result: HistoryPage = { items: data.items.map(parseHistoryRecord), total: data.total,
        page: typeof data.page === 'number' ? data.page : historyPage,
        page_size: typeof data.page_size === 'number' ? data.page_size : pageSize, retention_days: retentionDays }
      if (mounted.current && seq === historySeq.current) setHistory(result)
    } catch (error) { if (mounted.current && seq === historySeq.current) { setHistory(null); setHistoryError(errorText(error, '修正历史加载失败。')) } }
    finally { if (mounted.current && seq === historySeq.current) setHistoryLoading(false) }
  }, [api, base, historyPage, pageSize, query, historyStatus])
  useEffect(() => { if (view === 'history') void loadHistory() }, [view, loadHistory, historyReload])
  const deleteHistory = async () => {
    if (deleteIDs === null || mutation.current) return
    mutation.current = true; setBusy('delete'); setHistoryError('')
    try {
      const { message } = envelope(await api.post(`${base}/clear_history`, deleteIDs.length ? { ids: deleteIDs } : {}))
      if (!mounted.current) return
      setDeleteIDs(null); setSelected([]); setHistoryPage(1); setHistoryReload(n => n + 1)
      toast.success(message || '历史清理请求已完成')
    } catch (error) { if (mounted.current) { setDeleteIDs(null); setHistoryError(errorText(error, '修正历史清理失败。')) } }
    finally { mutation.current = false; if (mounted.current) setBusy(null) }
  }
  const cleanupHistory = async (scope: 'expired' | 'filtered') => {
    if (mutation.current) return
    mutation.current = true; setBusy(`cleanup_${scope}`); setHistoryError('')
    try {
      const { data, message } = envelope(await api.post(`${base}/cleanup_history`, {
        scope, ...(scope === 'filtered' ? { query, result: historyStatus } : {}), confirmed: true,
      }))
      if (!mounted.current) return
      setCleanupConfirm(null); setSelected([]); setHistoryPage(1); setHistoryReload(n => n + 1)
      const deleted = isRecord(data) && typeof data.deleted === 'number' ? data.deleted : 0
      toast.success(message || `已清理 ${deleted} 个资源`)
    } catch (error) {
      if (mounted.current) { setCleanupConfirm(null); setHistoryError(errorText(error, '修正历史清理失败。')) }
    } finally { mutation.current = false; if (mounted.current) setBusy(null) }
  }
  const loadUpstreams = useCallback(async () => {
    const seq = ++upstreamSeq.current
    setUpstreamLoading(true); setUpstreamError('')
    try {
      const { data } = envelope(await api.get(`${base}/upstreams/history`))
      if (!mounted.current || seq !== upstreamSeq.current) return
      const parsed = parseUpstreamHistory(data)
      if (mounted.current && seq === upstreamSeq.current) setUpstreamHistory(parsed)
    } catch (error) { if (mounted.current && seq === upstreamSeq.current) { setUpstreamHistory(null); setUpstreamError(errorText(error, '上游监测历史加载失败。')) } }
    finally { if (mounted.current && seq === upstreamSeq.current) setUpstreamLoading(false) }
  }, [api, base])
  useEffect(() => { if (view === 'upstreams') void loadUpstreams() }, [view, loadUpstreams, upstreamReload])
  const loadLogs = async () => {
    const seq = ++logsSeq.current
    setLogsLoading(true); setLogsError('')
    try {
      const { data } = envelope(await api.get(`${base}/logs`))
      if (!mounted.current || seq !== logsSeq.current) return
      if (!isRecord(data) || !Array.isArray(data.items) || typeof data.total !== 'number') throw new Error('服务日志响应格式无效。')
      const result: LogPage = { total: data.total, items: data.items.map(value => {
        if (!isRecord(value) || typeof value.message !== 'string') throw new Error('服务日志包含无效的记录。')
        return { time: stringValue(value.time), level: stringValue(value.level), message: value.message }
      }) }
      if (mounted.current && seq === logsSeq.current) setLogs(result)
    } catch (error) { if (mounted.current && seq === logsSeq.current) { setLogs(null); setLogsError(errorText(error, '服务日志加载失败。')) } }
    finally { if (mounted.current && seq === logsSeq.current) setLogsLoading(false) }
  }
  const showLogs = () => { setLogsOpen(true); void loadLogs() }
  const refresh = () => {
    if (view === 'history') setHistoryReload(n => n + 1)
    else if (view === 'upstreams') setUpstreamReload(n => n + 1)
    else void loadOverview(false)
  }
  const status = overview?.status || {}
  const mode = status.mode || overview?.config.service_mode || saved?.service_mode
  const external = mode === 'external'
  const state = statusInfo(status.state)
  const active = typeof status.active === 'boolean' ? status.active : null
  const refreshLoading = view === 'history' ? historyLoading : view === 'upstreams' ? upstreamLoading : overviewLoading
  const totalPages = history ? Math.max(1, Math.ceil(history.total / history.page_size)) : 1
  const pageIDs = history?.items.map(item => String(item.id)) || []
  const viewOptions = [
    { value: 'overview', label: '服务概览' }, { value: 'config', label: isDirty ? '配置 *' : '配置' },
    { value: 'simulate', label: '推演与映射' }, { value: 'history', label: '修正历史' },
    { value: 'upstreams', label: '上游监测' },
  ]
  const renderStatuses = (items: UpstreamSample[] = []) => {
    return items.length ? <div className="space-y-2">{items.map((item, index) => {
      const info = upstreamInfo(item)
      return <Well padding="sm" key={`${item.name}-${index}`}>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-xs font-medium">{item.name?.toUpperCase()}</span>
          <div className="flex items-center gap-2"><Badge tone={info.tone}>{info.label}</Badge><span className="text-xs tabular-nums">{latencyText(item.latency_ms)}</span>{typeof item.status_code === 'number' && item.status_code > 0 && <Badge tone="neutral">HTTP {item.status_code}</Badge>}</div>
        </div>
        {item.message && <p className="mt-1 text-xs text-[var(--fg-muted)] break-words">{item.message}</p>}
      </Well>
    })}</div> : <p className="text-xs text-[var(--fg-muted)]">尚无上游检测结果。</p>
  }
  const renderCacheState = (cache: unknown) => {
    if (!isRecord(cache)) return <p className="text-xs font-mono break-all">{String(cache)}</p>
    const inner = isRecord(cache.cache) ? cache.cache : cache
    const source = isRecord(cache.source) ? cache.source : null
    const failures = isRecord(cache.failures) ? Object.keys(cache.failures).length : Array.isArray(cache.failures) ? cache.failures.length : 0
    const cacheState = typeof cache.state === 'string' ? statusInfo(cache.state) : null
    const sourceState = source && typeof source.state === 'string' ? statusInfo(source.state) : null
    const count = typeof inner.count === 'number' ? inner.count : null
    const building = typeof inner.building === 'number' ? inner.building : null
    const priorityRaw = Array.isArray(cache.reference_priority) ? cache.reference_priority : typeof cache.reference_priority === 'string' ? cache.reference_priority.split(',') : []
    const priority = priorityRaw.map(value => String(value || '').trim()).filter(Boolean).map(value => {
      const lower = value.toLowerCase()
      return lower === 'tvdb' ? 'TVDB' : lower === 'bangumi' ? 'Bangumi' : value
    }).join(' → ')
    const cells: { label: string; value: string; hint?: string }[] = []
    if (count !== null) cells.push({ label: '映射缓存', value: `${count} 条`, hint: building ? `正在构建 ${building} 条` : '已缓存剧集映射' })
    else if (typeof cache.cached_shows === 'number') cells.push({ label: '映射缓存', value: `${cache.cached_shows} 条`, hint: '外部服务缓存' })
    if (typeof cache.bangumi_use_proxy === 'boolean') cells.push({ label: 'Bangumi 代理', value: cache.bangumi_use_proxy ? '已启用' : '未启用', hint: cache.bangumi_use_proxy ? '通过宿主受控能力桥访问' : '直接访问 Bangumi API' })
    if (priority) cells.push({ label: '分季参照顺序', value: priority, hint: 'CureTMDb 固定优先' })
    if (isRecord(cache.failures) || Array.isArray(cache.failures)) cells.push({ label: '缓存失败记录', value: `${failures} 项`, hint: failures ? '最近构建存在失败项' : '暂无失败项' })
    const sourceLoadedFalse = source && source.loaded === false && (typeof source.last_success !== 'string' || source.last_success.startsWith('0001-01-01'))
    return <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-xs font-medium text-[var(--fg-secondary)]">缓存状态</span>
        {cacheState && <Badge tone={cacheState.tone}>{cacheState.label}</Badge>}
      </div>
      {typeof cache.error === 'string' && cache.error && <InlineNote tone="err">{cache.error}</InlineNote>}
      {cells.length > 0 && <div className="grid grid-cols-2 lg:grid-cols-4 gap-3">{cells.map((cell, index) => <div key={index} className="min-w-0"><p className="text-xs font-medium text-[var(--fg-secondary)]">{cell.label}</p><p className="mt-0.5 text-xs break-words">{cell.value}</p>{cell.hint && <p className="mt-0.5 text-xs text-[var(--fg-muted)] break-words">{cell.hint}</p>}</div>)}</div>}
      {source && <div className="flex flex-wrap items-center gap-2">
        <span className="text-xs font-medium text-[var(--fg-secondary)]">分季数据源</span>
        {typeof source.configured === 'boolean' && <Badge tone={source.configured ? 'ok' : 'neutral'}>{source.configured ? '已配置源' : '未配置源'}</Badge>}
        {typeof source.loaded === 'boolean' && <Badge tone={source.loaded ? 'ok' : 'neutral'}>{source.loaded ? '数据源已加载' : '数据源未加载'}</Badge>}
        {source.stale === true && <Badge tone="warn">数据源已过期</Badge>}
        {typeof source.entries === 'number' && <Badge tone="neutral">{source.entries} 条目</Badge>}
        {sourceState && typeof source.state === 'string' && <Badge tone={sourceState.tone}>{sourceState.label}</Badge>}
        {typeof source.last_success === 'string' && !source.last_success.startsWith('0001-01-01') && <span className="text-xs text-[var(--fg-muted)]">上次成功 {timeText(source.last_success)}</span>}
      </div>}
      {sourceLoadedFalse && <p className="text-xs text-[var(--fg-muted)]">尚未成功加载</p>}
      {source && typeof source.error === 'string' && source.error && <InlineNote tone="err">{source.error}</InlineNote>}
      <details className="text-xs text-[var(--fg-muted)]">
        <summary className="cursor-pointer">查看原始缓存数据</summary>
        <pre className="mt-2 overflow-auto whitespace-pre-wrap break-words rounded-[10px] bg-[var(--field-bg)] p-3 font-mono text-xs leading-5 text-[var(--fg-secondary)]" style={{ maxHeight: 220 }}>{JSON.stringify(cache, null, 2)}</pre>
      </details>
    </div>
  }

  return <div className="space-y-4">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <SegmentedControl value={view} onValueChange={(value: View) => setView(value)} options={viewOptions} size="sm" roleMode="tab" ariaLabel="CTMDbA 视图切换" />
      <div className="flex items-center gap-2 shrink-0">
        {view === 'config' ? <Button size="sm" variant="ghost" disabled={!saved || busy !== null || probing} onClick={() => setResetOpen(true)}><RotateCcw className="h-3.5 w-3.5" />恢复默认</Button>
          : view !== 'simulate' && <Button size="sm" variant="secondary" loading={refreshLoading} disabled={busy !== null || probing} onClick={refresh}><RefreshCw className="h-3.5 w-3.5" />刷新</Button>}
        {view === 'overview' || view === 'upstreams'
          ? <Button size="sm" variant="secondary" loading={probing} disabled={!overview || busy !== null} onClick={() => void runProbe()}><Activity className="h-3.5 w-3.5" />立即检测</Button>
          : <Button size="sm" variant="ghost" onClick={showLogs}><ScrollText className="h-3.5 w-3.5" />服务日志</Button>}
      </div>
    </div>
    {overviewError && <InlineNote tone="err"><div className="flex flex-wrap items-center justify-between gap-2"><span>{overviewError}{overview ? '（当前显示上次加载的数据）' : ''}</span><Button size="xs" variant="ghost" loading={overviewLoading} onClick={() => void loadOverview(!saved)}>重试概览</Button></div></InlineNote>}
    {status.core_compatible === false && <InlineNote tone="err">当前宿主核心未提供 metadata.tmdb / media.correct 所需挂钩。修正不会在识别、搜索、订阅或整理流程生效，请升级宿主核心；推演结果不代表生产挂钩已生效。</InlineNote>}
    {overview && overview.config.enabled && active === false && status.core_compatible !== false && <InlineNote tone="warn">插件配置已启用，但修正挂钩当前未生效，请检查服务运行状态和错误信息。</InlineNote>}
    {status.error && <InlineNote tone="err">{String(status.error)}</InlineNote>}

    {view === 'overview' && <>
      <div className="grid grid-cols-2 lg:grid-cols-4 gap-3">
        <MetricTile label="累计处理" value={typeof overview?.stats.total_calls === 'number' ? overview.stats.total_calls : '—'} hint="实际修正处理调用" />
        <MetricTile label="已修正" value={typeof overview?.stats.updated_calls === 'number' ? overview.stats.updated_calls : '—'} hint="实际发生季集改写的调用" tone="ok" />
        <MetricTile label="最近命中" value={overview ? overview.stats.last_hit_at ? timeText(overview.stats.last_hit_at) : '尚无记录' : '—'} />
        <MetricTile label="挂钩状态" value={!overview ? '—' : status.core_compatible === false ? '不可用' : active === true ? '已生效' : active === false ? '未生效' : '未知'} tone={status.core_compatible === false ? 'err' : active === true ? 'ok' : 'neutral'} hint={mode === 'local' ? '本地内嵌 · 宿主 UDS' : external ? '外部服务' : '—'} />
      </div>
      <Surface padding="md" className="space-y-3">
        <SectionHeader title="运行状态与服务控制" description="运行状态以服务返回的数据为准；启停本地引擎会改变生产挂钩状态。" actions={<Button size="xs" variant="ghost" onClick={showLogs}><ScrollText className="h-3.5 w-3.5" />服务日志</Button>} />
        {!overview ? <p className="text-xs text-[var(--fg-muted)]">{overviewLoading ? '正在读取服务状态…' : '服务状态尚未加载。'}</p> : <>
          <Well padding="md" className="space-y-3">
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div><Label>运行状态</Label><Badge tone={state.tone} title={String(status.state || '')}>{state.label}</Badge></div>
              <div><Label>部署模式</Label><p className="text-xs">{external ? '外部服务' : '插件进程内嵌 · 宿主 UDS 能力桥'}</p></div>
              <div><Label>连接方式 / 地址</Label><p className="text-xs font-mono break-all">{external ? status.address || overview.config.external_url || '未配置' : '本地内嵌服务，不暴露独立 TCP 监听'}</p></div>
              <div><Label>核心兼容性</Label><Badge tone={status.core_compatible === true ? 'ok' : status.core_compatible === false ? 'err' : 'neutral'}>{status.core_compatible === true ? '支持所需挂钩' : status.core_compatible === false ? '缺少所需挂钩' : '未知'}</Badge></div>
              {(status.version || status.installed_version || status.health?.version) && <div><Label>服务版本</Label><p className="text-xs font-mono">{status.version || status.installed_version || status.health?.version}</p></div>}
            </div>
            {status.cache !== undefined && status.cache !== null && <div className="pt-3 border-t border-[var(--border-hairline)]">{renderCacheState(status.cache)}</div>}
          </Well>
          {external && <InlineNote tone="info">外部服务的启动、停止及重启由部署工具管理。插件不读取或转发宿主 TMDB 凭据，外部连接使用插件自行配置的令牌与可选 TMDB API Key。</InlineNote>}
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" variant="primary" disabled={external || active === true || busy !== null || probing || status.core_compatible === false} loading={busy === 'start'} onClick={() => void control('start')}><Play className="h-3.5 w-3.5" />启动服务</Button>
            <Button size="sm" variant="secondary" disabled={external || active === false || busy !== null || probing} onClick={() => setControlConfirm('stop')}><Pause className="h-3.5 w-3.5" />停止服务</Button>
            <Button size="sm" variant="ghost" disabled={external || busy !== null || probing} onClick={() => setControlConfirm('restart')}><RotateCcw className="h-3.5 w-3.5" />重启服务</Button>
            <Button size="sm" variant="ghost" disabled={busy !== null || probing} loading={busy === 'refresh'} onClick={() => void control('refresh')}><RefreshCw className="h-3.5 w-3.5" />刷新数据源</Button>
            <Button size="sm" variant="ghost" disabled={busy !== null || probing} onClick={() => { setCacheID(''); setCacheError(''); setCacheOpen(true) }}><Trash2 className="h-3.5 w-3.5" />清理映射缓存</Button>
          </div>
          {actionError && <InlineNote tone="err">{actionError}</InlineNote>}
        </>}
      </Surface>
      <Surface padding="md" className="space-y-3">
        <SectionHeader title={probe ? '最近手动检测' : '最近上游状态'} description={probe ? '手动检测不计入自动监测历史。' : '查看返回的最新上游状态，页面读取不会补入自动样本。'} actions={<Button size="xs" variant="ghost" onClick={() => setView('upstreams')}>监测历史</Button>} />
        {probeError && <InlineNote tone="err">{probeError}</InlineNote>}
        {probing && <p className="text-xs text-[var(--fg-muted)]">正在检测服务与上游…</p>}
        {probe?.state !== undefined && probe?.state !== null && <p className="text-xs">服务检测状态：{typeof probe.state === 'string' ? probe.state : JSON.stringify(probe.state)}</p>}
        {renderStatuses(probe ? probe.upstreams : overview?.upstreams)}
      </Surface>
      <Surface padding="md" className="space-y-3">
        <SectionHeader title="最近修正记录" description="聚合真实资源的处理记录；推演不会写入此历史。" actions={<Button size="xs" variant="ghost" onClick={() => setView('history')}>查看全部</Button>} />
        {overview?.history.length ? overview.history.slice(0, 5).map(record => <Well padding="sm" key={record.id}>
          <div className="flex flex-wrap items-center justify-between gap-2"><span className="text-xs font-medium break-words">{record.title || record.resource_title || '无标题'}</span><Badge tone={resultInfo(record).tone}>{resultInfo(record).label}</Badge></div>
          <p className="mt-1 text-xs font-mono">{rangeText(record.before)} → {rangeText(record.after)}</p><p className="mt-1 text-xs text-[var(--fg-muted)]">{timeText(record.time)} · {record.count} 次</p>
        </Well>) : <p className="text-xs text-[var(--fg-muted)]">{overview ? '暂无修正历史记录。' : '历史尚未加载。'}</p>}
      </Surface>
    </>}

    {view === 'config' && (!saved ? <Well padding="md"><p className="text-xs text-[var(--fg-muted)]">{overviewLoading ? '正在加载已保存配置…' : '请先成功加载服务概览后编辑配置。'}</p></Well> : <fieldset disabled={busy !== null || probing} className="space-y-4">
      {configError && <InlineNote tone="err">{configError}</InlineNote>}
      {validation.length > 0 && <InlineNote tone="err">{validation.join(' ')}</InlineNote>}
      <Surface padding="md" className="space-y-3">
        <SectionHeader title="插件与部署" description="配置改动统一由底部保存；未保存的启停选项不会改变生产行为。" />
        <SettingRow title="启用插件" description="启用后连接服务并注册 TMDB 元数据与季集修正挂钩；停用后恢复原始行为。" control={<Switch checked={draft.enabled} onCheckedChange={(value: boolean) => updateConfig({ enabled: value })} />} />
        <Well padding="md" className="space-y-3">
          <div><Label>部署方式</Label><div className="flex flex-wrap gap-2"><ChoiceChip selected={draft.service_mode === 'local'} onClick={() => updateConfig({ service_mode: 'local' })}>本地内嵌（UDS）</ChoiceChip><ChoiceChip selected={draft.service_mode === 'external'} onClick={() => updateConfig({ service_mode: 'external' })}>外部服务</ChoiceChip></div></div>
          {draft.service_mode === 'local' ? <InlineNote tone="info">原生分季引擎运行在插件进程内，通过宿主 UDS 能力桥访问元数据。不下载或启动额外二进制，也不暴露未鉴权的 TCP 监听。</InlineNote> : <>
            <div><Label htmlFor="ct-external-url">外部服务基础地址</Label><Input id="ct-external-url" value={draft.external_url} onChange={(event: ChangeEvent<HTMLInputElement>) => updateConfig({ external_url: event.target.value })} placeholder="填写后端可访问的 HTTP(S) 地址" /><p className="mt-1 text-xs text-[var(--fg-muted)]">可包含反向代理路径前缀；不允许账号、查询参数或片段。外部模式必须自行配置地址。</p></div>
            <div className="space-y-2"><Label htmlFor="ct-management-token">外部服务管理令牌</Label><Input id="ct-management-token" type="password" autoComplete="new-password" value={draft.management_token} disabled={draft.clear_management_token} onChange={(event: ChangeEvent<HTMLInputElement>) => updateConfig({ management_token: event.target.value, clear_management_token: false })} placeholder={draft.management_token_set ? '已设置；留空保持现有令牌' : '未设置（可选）'} />
              <div className="flex flex-wrap items-center gap-2"><Badge tone={draft.clear_management_token ? 'warn' : 'neutral'}>{draft.clear_management_token ? '保存后清除令牌' : draft.management_token_set ? '已保存令牌（不回显）' : '未设置令牌'}</Badge>{draft.management_token_set && <Button size="xs" variant="ghost" onClick={() => updateConfig({ clear_management_token: !draft.clear_management_token, management_token: '' })}>{draft.clear_management_token ? '撤销清除' : '清除已保存令牌'}</Button>}</div>
              <p className="text-xs text-[var(--fg-muted)]">与外部服务 MANAGEMENT_TOKEN 保持一致，仅发送到管理接口。留空保存不会覆盖现有值，清除须显式选择。</p>
            </div>
            <div className="space-y-2"><Label htmlFor="ct-tmdb-key">外部服务 TMDB API Key（可选）</Label><Input id="ct-tmdb-key" type="password" autoComplete="new-password" value={draft.external_tmdb_api_key} disabled={draft.clear_external_tmdb_api_key} onChange={(event: ChangeEvent<HTMLInputElement>) => updateConfig({ external_tmdb_api_key: event.target.value, clear_external_tmdb_api_key: false })} placeholder={draft.external_tmdb_api_key_set ? '已设置；留空保持现有 API Key' : '未设置（可选）'} />
              <div className="flex flex-wrap items-center gap-2"><Badge tone={draft.clear_external_tmdb_api_key ? 'warn' : 'neutral'}>{draft.clear_external_tmdb_api_key ? '保存后清除 API Key' : draft.external_tmdb_api_key_set ? '已保存 API Key（不回显）' : '未设置 API Key'}</Badge>{draft.external_tmdb_api_key_set && <Button size="xs" variant="ghost" onClick={() => updateConfig({ clear_external_tmdb_api_key: !draft.clear_external_tmdb_api_key, external_tmdb_api_key: '' })}>{draft.clear_external_tmdb_api_key ? '撤销清除' : '清除已保存 API Key'}</Button>}</div>
              <p className="text-xs text-[var(--fg-muted)]">这是插件自行配置的凭据，仅用于外部服务 /3/* 请求，不读取或导出宿主 TMDB 凭据。服务或代理自行注入凭据时可留空；留空保存保留现有值。</p>
            </div>
          </>}
        </Well>
        <SettingRow title="兼容监听端口" description="保留原插件 PORT 配置兼容（默认 8632，1024–65535）；原生本地模式使用 UDS，不开放此 TCP 端口。" control={<NumberInput value={draft.port} min={1024} max={65535} onValueChange={(value: number) => updateConfig({ port: value })} aria-label="兼容监听端口" />} />
      </Surface>
      <Surface padding="md" className="space-y-3">
        <SectionHeader title="分季参照源与上游 API" description="CureTMDb 固定优先，其后按所选顺序查询 TVDB、Bangumi；不确定或参考失败不会伪造成功修正。" />
        <Well padding="md" className="space-y-3">
          <div><Label htmlFor="ct-reference">分季参照源优先级</Label><Select id="ct-reference" value={draft.reference_priority} options={REFERENCE_OPTIONS} onValueChange={(value: string) => updateConfig({ reference_priority: value })} /></div>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div><Label htmlFor="ct-tvdb">TVDB API 地址</Label><Input id="ct-tvdb" value={draft.tvdb_api_url} onChange={(event: ChangeEvent<HTMLInputElement>) => updateConfig({ tvdb_api_url: event.target.value })} /></div>
            <div><Label htmlFor="ct-bangumi">Bangumi API 地址</Label><Input id="ct-bangumi" value={draft.bangumi_api_url} onChange={(event: ChangeEvent<HTMLInputElement>) => updateConfig({ bangumi_api_url: event.target.value })} /></div>
          </div>
          <div><Label htmlFor="ct-source">自定义分季 JSON 数据源</Label><Input id="ct-source" value={draft.source} onChange={(event: ChangeEvent<HTMLInputElement>) => updateConfig({ source: event.target.value })} placeholder={DEFAULT_CONFIG.source} /></div>
        </Well>
        <SettingRow title="Bangumi 使用代理" description="启用后通过宿主受控能力桥使用已配置代理；插件不读取宿主代理凭据。" control={<Switch checked={draft.bangumi_use_proxy} onCheckedChange={(value: boolean) => updateConfig({ bangumi_use_proxy: value })} />} />
      </Surface>
      <Surface padding="md" className="space-y-3">
        <SectionHeader title="季集修正规则与历史保留" description="保留原始季集、特别篇与明确季号；只有有依据的映射才会修改资源。" />
        <SettingRow title="启用元数据修正" description="在动画识别、搜索、订阅及整理环节按逻辑季集映射调整季集。" control={<Switch checked={draft.enable_correction} onCheckedChange={(value: boolean) => updateConfig({ enable_correction: value })} />} />
        <SettingRow title="按播出窗口推断季号" description="资源标题默认落入 S01 且有发布时间时，尝试匹配目标季播出窗口。默认关闭。" control={<Switch checked={draft.assume_season_by_window} onCheckedChange={(value: boolean) => updateConfig({ assume_season_by_window: value })} />} />
        <SettingRow title="制作周期切分间隔（天）" description="逐集播出间隔超过此值时划分为新制作周期。默认 70；范围 20–365。" control={<NumberInput value={draft.production_cycle_gap_days} min={20} max={365} onValueChange={(value: number) => updateConfig({ production_cycle_gap_days: value })} aria-label="制作周期切分间隔" />} />
        <SettingRow title="最新季越界宽限（集）" description="最新季边界的修正宽限。默认 2；范围 0–5，不制造不存在的剧集内容。" control={<NumberInput value={draft.grace_episodes} min={0} max={5} onValueChange={(value: number) => updateConfig({ grace_episodes: value })} aria-label="最新季越界宽限" />} />
        <SettingRow title="历史保留资源数" description="相同资源聚合累计调用次数；超过 21 天自动过期，超过上限清理较旧资源。默认 10000；范围 100–100000。" control={<NumberInput value={draft.history_max_records} min={100} max={100000} onValueChange={(value: number) => updateConfig({ history_max_records: value })} aria-label="历史保留资源数" />} />
      </Surface>
    </fieldset>)}

    {view === 'simulate' && <>
      <Surface padding="md" className="space-y-3">
        <SectionHeader title="季集修正推演" description="使用已保存配置推演指定资源范围；不会修改真实资源，也不会写入生产历史。" />
        {simError && <InlineNote tone="err">{simError}</InlineNote>}
        <Well padding="md" className="space-y-3">
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div><Label htmlFor="ct-sim-id">TMDB ID</Label><NumberInput id="ct-sim-id" value={simForm.tmdb_id} min={1} allowEmpty onEmpty={() => updateSim({ tmdb_id: null })} onValueChange={(value: number) => updateSim({ tmdb_id: value })} aria-label="推演 TMDB ID" /></div>
            <div><Label htmlFor="ct-sim-title">媒体标题</Label><Input id="ct-sim-title" value={simForm.title} onChange={(event: ChangeEvent<HTMLInputElement>) => updateSim({ title: event.target.value })} /></div>
            <div><Label htmlFor="ct-sim-subtitle">资源副标题（可选）</Label><Input id="ct-sim-subtitle" value={simForm.subtitle} onChange={(event: ChangeEvent<HTMLInputElement>) => updateSim({ subtitle: event.target.value })} /></div>
            <div><Label htmlFor="ct-sim-date">资源发布日期（可选）</Label><Input id="ct-sim-date" type="date" value={simForm.publish_date} onChange={(event: ChangeEvent<HTMLInputElement>) => updateSim({ publish_date: event.target.value })} /></div>
          </div>
          <div className="grid grid-cols-2 lg:grid-cols-4 gap-3">{([
            ['season', '起始季'], ['episode', '起始集'], ['season_end', '结束季（可选）'], ['episode_end', '结束集（可选）'],
          ] as const).map(([key, label]) => <div key={key}><Label htmlFor={`ct-sim-${key}`}>{label}</Label><NumberInput id={`ct-sim-${key}`} value={simForm[key]} min={key === 'season' || key === 'season_end' ? 0 : 1} allowEmpty onEmpty={() => updateSim({ [key]: null })} onValueChange={(value: number) => updateSim({ [key]: value })} aria-label={label} /></div>)}</div>
          <p className="text-xs text-[var(--fg-muted)]">结束季、集同时留空表示单集；填写时结束点不能早于起始点。特别篇不会被转换成正片季集。</p>
          <SettingRow title="明确指定季号" description="explicit_season：保留资源明确指定的季号，不将它当作默认 S01 推断。" control={<Switch checked={simForm.explicit_season} onCheckedChange={(value: boolean) => updateSim({ explicit_season: value })} />} />
          <div className="flex items-center gap-2"><Button size="sm" variant="primary" loading={simLoading} onClick={() => void simulate()}><FlaskConical className="h-3.5 w-3.5" />执行推演</Button><Button size="sm" variant="ghost" onClick={() => updateSim({ ...EMPTY_SIM })}>清空表单</Button></div>
        </Well>
        {simResult && <Well padding="md" className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2"><span className="text-xs font-medium">推演结果</span><Badge tone={resultInfo({ status: simResult.status, updated: simResult.updated }).tone}>{resultInfo({ status: simResult.status, updated: simResult.updated }).label}</Badge></div>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3"><div><Label>修正前（季 / 集）</Label><p className="text-sm font-mono">{rangeText(simResult.before)}</p></div><div><Label>修正后（季 / 集）</Label><p className="text-sm font-mono">{rangeText(simResult.after)}</p></div></div>
          <p className="text-xs break-words">原因：{simResult.reason || '—'}</p><p className="text-xs text-[var(--fg-muted)]">策略：{simResult.strategy || '—'}</p>
          {simResult.evidence?.length ? <div className="space-y-2"><Label>决策依据</Label>{simResult.evidence.map((evidence, index) => <p className="text-xs break-words" key={index}>{evidence}</p>)}</div> : null}
        </Well>}
      </Surface>
      <Surface padding="md" className="space-y-3">
        <SectionHeader title="季集映射查询" description="原始季集 → 修正季集。映射只来自服务返回的真实数据。" />
        <form className="flex flex-wrap items-center gap-2" onSubmit={(event: FormEvent<HTMLFormElement>) => { event.preventDefault(); void lookupMappings() }}><Input aria-label="映射 TMDB ID" inputMode="numeric" className="max-w-[420px]" value={mappingID} onChange={(event: ChangeEvent<HTMLInputElement>) => { ++mappingSeq.current; setMappingLoading(false); setMappingID(event.target.value); setMappingResult(null); setMappingError('') }} placeholder="TMDB ID" /><Button type="submit" size="sm" variant="secondary" loading={mappingLoading}><Search className="h-3.5 w-3.5" />查询映射</Button></form>
        {mappingError && <InlineNote tone="err">{mappingError}</InlineNote>}
        {mappingResult && <>
          <Well padding="md" className="space-y-2"><div className="flex flex-wrap items-center gap-2"><span className="text-sm font-medium">{mappingResult.show?.name || `TMDB ${mappingResult.tmdb_id}`}</span><Badge tone="neutral">TMDB {mappingResult.show?.tmdb_id || mappingResult.tmdb_id}</Badge>{typeof mappingResult.show?.anime === 'boolean' && <Badge tone="neutral">{mappingResult.show.anime ? '动画' : '非动画'}</Badge>}</div>{mappingResult.show?.source && <p className="text-xs text-[var(--fg-muted)]">分季来源：{mappingResult.show.source}</p>}
            {Array.isArray(mappingResult.show?.seasons) && <div className="flex flex-wrap gap-2">{mappingResult.show.seasons.map((season: ShowSeason) => <Badge tone="neutral" key={season.season_number}>S{String(season.season_number).padStart(2, '0')} · {season.episode_count ?? season.episodes?.length ?? '—'} 集</Badge>)}</div>}
          </Well>
          {mappingResult.pairs.length ? <div className="overflow-x-auto"><table className="w-full text-left border-collapse text-xs"><thead><tr className="bg-[var(--surface-recessed)] border-b border-[var(--border-subtle)] text-[var(--fg-muted)]"><th className="px-4 py-2 font-medium">原始季集</th><th className="px-4 py-2 font-medium">修正季集</th></tr></thead><tbody>{mappingResult.pairs.map(pair => <tr className="border-b border-[var(--border-subtle)]" key={pointText(pair.before)}><td className="px-4 py-2 font-mono">{pointText(pair.before)}</td><td className="px-4 py-2 font-mono">{pointText(pair.after)}</td></tr>)}</tbody></table></div> : <EmptyState title="服务返回空映射" description="没有可显示的季集映射；这不代表发生过成功修正。" />}
        </>}
      </Surface>
    </>}

    {view === 'history' && <Surface padding="none" className="overflow-hidden">
      <div className="p-4 space-y-3">
        <SectionHeader title="修正历史" description="按资源聚合的真实处理记录；默认保留最近 21 天，查询和筛选覆盖服务端分页。" actions={<div className="flex flex-wrap gap-2"><Button size="xs" variant="ghost" disabled={historyLoading || busy !== null} onClick={() => setCleanupConfirm('expired')}><Trash2 className="h-3.5 w-3.5" />清理过期</Button><Button size="xs" variant="ghost" disabled={historyLoading || busy !== null || !history?.total} onClick={() => setCleanupConfirm('filtered')}><Trash2 className="h-3.5 w-3.5" />删除筛选结果</Button><Button size="xs" variant="ghost" disabled={historyLoading || busy !== null || !history?.total} onClick={() => setDeleteIDs([...selected])}><Trash2 className="h-3.5 w-3.5" />{selected.length ? `删除选中 (${selected.length})` : '清空全部'}</Button></div>} />
        <form className="flex flex-wrap items-center gap-2" onSubmit={(event: FormEvent<HTMLFormElement>) => { event.preventDefault(); setHistoryPage(1); setQuery(queryInput.trim()); setHistoryReload(n => n + 1) }}><SearchInput size="sm" className="w-full max-w-[420px]" value={queryInput} onValueChange={setQueryInput} placeholder="搜索媒体名、原资源标题" aria-label="历史关键词" /><Button size="sm" type="submit" variant="secondary" disabled={historyLoading}>查询</Button><Select size="sm" className="w-40" value={historyStatus} options={RESULT_OPTIONS} onValueChange={(value: string) => { setHistoryPage(1); setHistoryStatus(value) }} aria-label="历史结果筛选" /><Select size="sm" className="w-32" value={String(pageSize)} options={[{ value: '20', label: '20 条 / 页' }, { value: '50', label: '50 条 / 页' }, { value: '100', label: '100 条 / 页' }]} onValueChange={(value: string) => { setHistoryPage(1); setPageSize(Number(value)) }} aria-label="历史每页条数" /></form>
        {historyError && <InlineNote tone="err">{historyError}</InlineNote>}
        {historyLoading && <p className="text-xs text-[var(--fg-muted)]">正在读取修正历史…</p>}
      </div>
      {history && !historyLoading && (history.items.length ? <div className="overflow-x-auto"><table className="w-full min-w-[540px] text-left border-collapse text-xs"><thead><tr className="bg-[var(--surface-recessed)] border-b border-[var(--border-subtle)] text-[var(--fg-muted)]"><th className="px-4 py-2"><Checkbox checked={pageIDs.length > 0 && pageIDs.every(id => selected.includes(id))} onCheckedChange={(checked: boolean | 'indeterminate') => setSelected(checked === true ? pageIDs : [])} aria-label="选择当前页全部记录" /></th><th className="px-4 py-2 font-medium">时间 / 媒体资源</th><th className="px-4 py-2 font-medium">修正前 → 后</th><th className="px-4 py-2 font-medium">结果 / 次数</th><th className="px-4 py-2 font-medium">原因 / 策略</th></tr></thead><tbody>{history.items.map(record => {
        const info = resultInfo(record), id = String(record.id)
        const filteredCount = historyStatus && typeof record.counts?.[historyStatus] === 'number' ? record.counts[historyStatus] : null
        return <tr className="border-b border-[var(--border-subtle)]" key={id}><td className="px-4 py-3 align-top"><Checkbox checked={selected.includes(id)} onCheckedChange={(checked: boolean | 'indeterminate') => setSelected(ids => checked === true ? [...ids.filter(value => value !== id), id] : ids.filter(value => value !== id))} aria-label={`选择 ${record.title || record.resource_title || id}`} /></td><td className="px-4 py-3 align-top"><div className="space-y-2"><p className="font-medium break-words">{record.title || '无媒体标题'}</p>{record.resource_title && <p className="text-[var(--fg-secondary)] break-words">{record.resource_title}</p>}<p className="text-[var(--fg-muted)]">{timeText(record.time)}{record.tmdb_id ? ` · TMDB ${record.tmdb_id}` : ''}</p>{record.stage && <Badge tone="neutral">{record.stage}</Badge>}</div></td><td className="px-4 py-3 align-top font-mono"><div className="space-y-2"><p>{rangeText(record.before)}</p><p>→ {rangeText(record.after)}</p></div></td><td className="px-4 py-3 align-top"><div className="space-y-2"><Badge tone={info.tone}>{info.label}</Badge><p className="tabular-nums">{filteredCount !== null ? `${filteredCount} 次（共 ${record.count} 次）` : `${record.count} 次`}</p></div></td><td className="px-4 py-3 align-top"><div className="space-y-2"><p className="break-words">{record.reason || '—'}</p>{record.strategy && <p className="text-[var(--fg-muted)] break-words">{record.strategy}</p>}</div></td></tr>
      })}</tbody></table></div> : <EmptyState title="暂无符合条件的修正历史" description="真实处理记录会在挂钩生效后产生，推演不会计入。" />)}
      {history && <div className="px-4 py-3 flex flex-wrap items-center justify-between gap-2"><span className="text-xs text-[var(--fg-muted)]">第 {history.page} / {totalPages} 页 · 共 {history.total} 条资源{history.retention_days ? ` · 保留 ${history.retention_days} 天` : ''}</span><div className="flex items-center gap-2"><Button size="sm" variant="ghost" disabled={historyPage <= 1 || historyLoading} onClick={() => setHistoryPage(page => page - 1)}>上一页</Button><Button size="sm" variant="ghost" disabled={historyPage >= totalPages || historyLoading} onClick={() => setHistoryPage(page => page + 1)}>下一页</Button></div></div>}
    </Surface>}

    {view === 'upstreams' && <>
      <InlineNote tone="info">自动监测每半小时采样，最多保留 48 个时段（24 小时）。刷新页面只读取历史；「立即检测」不补入自动样本，也不改变自动历史统计。</InlineNote>
      {probeError && <InlineNote tone="err">{probeError}</InlineNote>}
      {probe && <Surface padding="md" className="space-y-3"><SectionHeader title="最近手动检测" description="与下方自动历史独立，不计入自动统计。" />{probe.state !== undefined && probe.state !== null && <p className="text-xs">服务检测状态：{typeof probe.state === 'string' ? probe.state : JSON.stringify(probe.state)}</p>}{renderStatuses(probe.upstreams)}</Surface>}
      {upstreamError && <InlineNote tone="err">{upstreamError}</InlineNote>}
      {upstreamLoading && <Well padding="md"><p className="text-xs text-[var(--fg-muted)]">正在读取上游自动监测历史…</p></Well>}
      {upstreamHistory?.window_start != null && <p className="text-xs text-[var(--fg-muted)]">监测窗口：{timeText(upstreamHistory.window_start)} – {timeText(upstreamHistory.window_end)}</p>}
      {upstreamHistory?.series.map(series => {
        const info = upstreamInfo(series.latest), stats = series.stats
        return <Surface padding="md" className="space-y-3" key={series.name}>
          <SectionHeader title={`${series.name.toUpperCase()} 连通性监测`} description={series.latest ? `最新自动检测：${timeText(series.latest.checked_at)}` : '尚无自动采样记录'} actions={<Badge tone={info.tone}>{info.label}</Badge>} />
          <Well padding="md"><div className="grid grid-cols-2 lg:grid-cols-4 gap-3"><div><Label>连通率</Label><p className="text-sm tabular-nums">{typeof stats.reachability_percent === 'number' ? `${stats.reachability_percent.toFixed(2)}%` : '—'}</p></div><div><Label>P90 延迟</Label><p className="text-sm tabular-nums">{latencyText(stats.p90_latency_ms)}</p></div><div><Label>平均延迟</Label><p className="text-sm tabular-nums">{latencyText(stats.avg_latency_ms)}</p></div><div><Label>有效自动样本 / 延迟样本</Label><p className="text-sm tabular-nums">{stats.sample_count ?? '—'} / {stats.latency_sample_count ?? '—'}</p></div></div></Well>
          <p className="text-xs text-[var(--fg-muted)]">连通率按收到响应的有效自动探测计算；未采样和不可测不计入分母。以下 {series.samples.length} 个返回时段从旧到新排列。</p>
          <div className="grid gap-1" style={{ gridTemplateColumns: 'repeat(12, minmax(0, 1fr))' }} role="img" aria-label={`${series.name.toUpperCase()} 半小时自动检测历史`}>{series.samples.map((sample, index) => {
            const visual = upstreamInfo(sample)
            const tooltip = `${timeText(sample.checked_at ?? sample.slot_start)} · ${visual.label} · ${latencyText(sample.latency_ms)}${sample.status_code ? ` · HTTP ${sample.status_code}` : ''}${sample.message ? ` · ${sample.message}` : ''}`
            return <div key={index} className={`h-4 rounded-md ${visual.cell}`} title={tooltip} aria-label={tooltip} />
          })}</div>
          {series.latest?.message && <p className="text-xs text-[var(--fg-muted)] break-words">最新自动检测说明：{series.latest.message}</p>}
          <div className="flex flex-wrap gap-3 text-xs text-[var(--fg-muted)]"><span className="flex items-center gap-2"><span className="h-3 w-3 rounded-md bg-[var(--status-ok-soft)]" />响应正常</span><span className="flex items-center gap-2"><span className="h-3 w-3 rounded-md bg-[var(--status-warn-soft)]" />已响应但不可用</span><span className="flex items-center gap-2"><span className="h-3 w-3 rounded-md bg-[var(--status-err-soft)]" />连接失败</span><span className="flex items-center gap-2"><span className="h-3 w-3 rounded-md bg-[var(--tile-bg)]" />未采样 / 不可测</span></div>
        </Surface>
      })}
      {upstreamHistory && upstreamHistory.series.length === 0 && <Surface padding="none"><EmptyState title="暂无自动监测记录" description="启用服务后等待下一轮半小时采样；打开页面或手动检测不会补入历史。" /></Surface>}
    </>}

    <UnsavedChangesBar visible={isDirty} count={dirtyCount} saving={busy === 'save'} saveDisabled={validation.length > 0 || probing || busy !== null && busy !== 'save'} saveText="保存配置" discardText="放弃修改" onSave={saveConfig} onDiscard={() => unsavedGuard.confirmLeave(discard)} />
    {unsavedGuard.guardDialog}
    <ConfirmDialog open={resetOpen} onOpenChange={(open: boolean) => { if (busy !== 'reset') setResetOpen(open) }} title="恢复默认配置？" description="此操作会保存默认配置并覆盖当前配置及未保存修改。敏感字段的处理以服务返回结果为准。" confirmText="恢复默认配置" loading={busy === 'reset'} onConfirm={resetDefaults} />
    <ConfirmDialog open={controlConfirm !== null} onOpenChange={(open: boolean) => { if (!open && busy === null) setControlConfirm(null) }} title={controlConfirm === 'stop' ? '停止本地服务？' : '重启本地服务？'} description={controlConfirm === 'stop' ? '停止后生产挂钩不再生效，将恢复原始 TMDB 行为。' : '重启期间服务连接与生产挂钩可能暂时中断。'} confirmText={controlConfirm === 'stop' ? '停止服务' : '重启服务'} loading={busy === controlConfirm && busy !== null} onConfirm={async () => { if (controlConfirm) { await control(controlConfirm); if (mounted.current) setControlConfirm(null) } }} />
    <ConfirmDialog open={deleteIDs !== null} onOpenChange={(open: boolean) => { if (!open && busy !== 'delete') setDeleteIDs(null) }} title={deleteIDs?.length ? `删除选中的 ${deleteIDs.length} 条修正历史？` : '清空全部修正历史？'} description="删除后不可恢复，只移除处理历史，不改变当前映射、配置或真实媒体。" confirmText={deleteIDs?.length ? '删除选中记录' : '清空全部历史'} loading={busy === 'delete'} onConfirm={deleteHistory} />
    <ConfirmDialog open={cleanupConfirm !== null} onOpenChange={(open: boolean) => { if (!open && busy !== 'cleanup_expired' && busy !== 'cleanup_filtered') setCleanupConfirm(null) }} title={cleanupConfirm === 'expired' ? '清理超过 21 天的修正历史？' : '删除当前筛选结果？'} description={cleanupConfirm === 'expired' ? '将删除所有超过 21 天的资源处理记录；不会改变当前映射、配置或真实媒体。' : `将删除当前筛选结果：关键词「${query || '全部'}」、结果「${historyStatus || '全部'}」${historyStatus ? '（仅移除该结果分类，其他分类与调用次数保留）' : '（移除匹配资源的全部分类）'}。此操作不可恢复。`} confirmText={cleanupConfirm === 'expired' ? '清理过期' : '删除筛选结果'} loading={busy === 'cleanup_expired' || busy === 'cleanup_filtered'} onConfirm={() => { if (cleanupConfirm) void cleanupHistory(cleanupConfirm) }} />
    <Dialog open={cacheOpen} onOpenChange={(open: boolean) => { if (busy !== 'clear_cache') setCacheOpen(open) }}><DialogContent size="sm"><DialogHeader><DialogTitle>清理映射缓存</DialogTitle><DialogDescription>指定 TMDB ID 或留空清理全部缓存。下次读取会重新构建，不删除修正历史。</DialogDescription></DialogHeader><DialogBody className="space-y-3"><Label htmlFor="ct-cache-id">TMDB ID（可选）</Label><Input id="ct-cache-id" value={cacheID} inputMode="numeric" onChange={(event: ChangeEvent<HTMLInputElement>) => { setCacheID(event.target.value); setCacheError('') }} />{cacheError && <InlineNote tone="err">{cacheError}</InlineNote>}</DialogBody><DialogFooter><Button size="sm" variant="ghost" disabled={busy === 'clear_cache'} onClick={() => setCacheOpen(false)}>取消</Button><Button size="sm" variant="danger" loading={busy === 'clear_cache'} onClick={() => void clearCache()}>清理缓存</Button></DialogFooter></DialogContent></Dialog>
    <Dialog open={logsOpen} onOpenChange={setLogsOpen}><DialogContent size="lg"><DialogHeader><DialogTitle>服务日志</DialogTitle><DialogDescription>服务返回的运行记录与宿主插件日志分别查看，不读取未公开的宿主日志或凭据。</DialogDescription></DialogHeader><DialogBody className="space-y-3">
      {logsError && <InlineNote tone="err">{logsError}</InlineNote>}{logsLoading && <p className="text-xs text-[var(--fg-muted)]">正在读取服务日志…</p>}
      {logs && <p className="text-xs text-[var(--fg-muted)]">{typeof logs.total === 'number' ? `共 ${logs.total} 条记录` : `${logs.items.length} 条返回记录`}</p>}
      {logs?.items.length ? <div className="space-y-2">{logs.items.map((item, index) => <Well padding="sm" key={index}><div className="flex flex-wrap items-center gap-2"><span className="text-xs font-mono text-[var(--fg-muted)]">{timeText(item.time)}</span><Badge tone={['error', 'fatal'].includes(item.level?.toLowerCase()) ? 'err' : ['warn', 'warning'].includes(item.level?.toLowerCase()) ? 'warn' : 'neutral'}>{item.level || '—'}</Badge></div><p className="mt-1 text-xs font-mono whitespace-pre-wrap break-words">{item.message}</p></Well>)}</div> : logs && <EmptyState title="暂无服务日志" />}
    </DialogBody><DialogFooter>{typeof openLogModal === 'function' && <Button size="sm" variant="ghost" onClick={() => openLogModal({ scope: `plugin:${pluginId}` })}>宿主插件日志</Button>}<Button size="sm" variant="secondary" loading={logsLoading} onClick={() => void loadLogs()}><RefreshCw className="h-3.5 w-3.5" />刷新日志</Button><Button size="sm" variant="ghost" onClick={() => setLogsOpen(false)}>关闭</Button></DialogFooter></DialogContent></Dialog>
  </div>
}
