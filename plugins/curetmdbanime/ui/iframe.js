const PLUGIN_ID = 'CureTMDbAnime'
const TABS = [
  { value: 'overview', label: '服务概览' },
  { value: 'config', label: '配置' },
  { value: 'simulate', label: '推演与映射' },
  { value: 'history', label: '修正历史' },
  { value: 'upstreams', label: '上游监测' },
]
const DEFAULT_CONFIG = {
  enabled: false,
  service_mode: 'local',
  external_url: 'http://127.0.0.1:8632',
  management_token: '',
  management_token_set: false,
  clear_management_token: false,
  external_tmdb_api_key: '',
  external_tmdb_api_key_set: false,
  clear_external_tmdb_api_key: false,
  bangumi_api_url: 'https://api.bgm.tv',
  tvdb_api_url: 'https://api4.thetvdb.com/v4',
  reference_priority: 'tvdb,bangumi',
  bangumi_use_proxy: true,
  enable_correction: true,
  assume_season_by_window: false,
  production_cycle_gap_days: 70,
  grace_episodes: 2,
  source: 'https://raw.githubusercontent.com/wikrin/CureTMDb/main/tv.json',
  port: 8632,
  history_max_records: 10000,
}
const EMPTY_SIM = {
  tmdb_id: '', title: '', subtitle: '', publish_date: '', season: '1', episode: '1',
  season_end: '', episode_end: '', explicit_season: false,
}
const LIMITS = [
  ['production_cycle_gap_days', '制作周期切分间隔', 20, 365],
  ['grace_episodes', '最新季越界宽限', 0, 5],
  ['port', '兼容监听端口', 1024, 65535],
  ['history_max_records', '历史保留资源数', 100, 100000],
]

const state = {
  view: 'overview',
  overview: null,
  overviewLoading: false,
  overviewError: '',
  saved: null,
  draft: null,
  busy: '',
  actionError: '',
  configError: '',
  probe: null,
  probing: false,
  probeError: '',
  simForm: { ...EMPTY_SIM },
  simResult: null,
  simLoading: false,
  simError: '',
  mappingId: '',
  mappingResult: null,
  mappingLoading: false,
  mappingError: '',
  history: null,
  historyLoading: false,
  historyError: '',
  historyQueryInput: '',
  historyQuery: '',
  historyStatus: '',
  historyPage: 1,
  historyPageSize: 20,
  selected: new Set(),
  upstream: null,
  upstreamLoading: false,
  upstreamError: '',
  logsOpen: false,
  logs: null,
  logsLoading: false,
  logsError: '',
  confirm: null,
  toast: '',
}

let toastTimer = null
const app = document.getElementById('app')
const bridge = window.mpPluginBridge

const ICON_PATHS = {
  refresh: '<path d="M21 12a9 9 0 0 1-15.5 6.4L3 16"/><path d="M3 21v-5h5"/><path d="M3 12a9 9 0 0 1 15.5-6.4L21 8"/><path d="M21 3v5h-5"/>',
  activity: '<path d="M22 12h-4l-3 9L9 3l-3 9H2"/>',
  scroll: '<path d="M8 21h12a2 2 0 0 0 2-2v-2H10v2a2 2 0 1 1-4 0V5a2 2 0 1 0-4 0v3h4"/><path d="M19 17V5a2 2 0 0 0-2-2H4"/><path d="M15 8h-5"/><path d="M15 12h-5"/>',
  play: '<polygon points="6 3 20 12 6 21 6 3"/>',
  pause: '<rect x="14" y="4" width="4" height="16" rx="1"/><rect x="6" y="4" width="4" height="16" rx="1"/>',
  rotate: '<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/>',
  trash: '<path d="M3 6h18"/><path d="M8 6V4h8v2"/><path d="M19 6l-1 14H6L5 6"/><path d="M10 11v6"/><path d="M14 11v6"/>',
  check: '<path d="M20 6 9 17l-5-5"/>',
  alert: '<path d="m21.73 18-8-14a2 2 0 0 0-3.46 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3Z"/><path d="M12 9v4"/><path d="M12 17h.01"/>',
  info: '<circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/>',
  search: '<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>',
  chevronLeft: '<path d="m15 18-6-6 6-6"/>',
  chevronRight: '<path d="m9 18 6-6-6-6"/>',
  x: '<path d="M18 6 6 18"/><path d="m6 6 12 12"/>',
}

function icon(name) {
  const paths = ICON_PATHS[name] || ICON_PATHS.info
  return `<svg class="ct-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">${paths}</svg>`
}

function esc(value) {
  return String(value == null ? '' : value).replace(/[&<>"']/g, ch => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
  }[ch]))
}

function isRecord(value) {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value)
}

function str(value, fallback = '') {
  return typeof value === 'string' ? value : fallback
}

function bool(value, fallback = false) {
  return typeof value === 'boolean' ? value : fallback
}

function num(value, fallback) {
  return typeof value === 'number' && Number.isFinite(value) ? value : fallback
}

function errorText(error, fallback) {
  if (error instanceof Error && error.message.trim()) return error.message
  if (isRecord(error) && typeof error.message === 'string' && error.message.trim()) return error.message
  return fallback
}

function queryString(params) {
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(params || {})) {
    if (value === undefined || value === null || value === '') continue
    query.set(key, String(value))
  }
  const raw = query.toString()
  return raw ? `?${raw}` : ''
}

async function api(action, options = {}) {
  if (!bridge || typeof bridge.fetch !== 'function') {
    throw new Error('宿主沙箱桥尚未就绪。')
  }
  const method = (options.method || 'GET').toUpperCase()
  const init = { method }
  if (options.body !== undefined) {
    init.headers = { 'Content-Type': 'application/json' }
    init.body = JSON.stringify(options.body)
  }
  const res = await bridge.fetch(`/${String(action).replace(/^\/+/, '')}${queryString(options.query)}`, init)
  const raw = await res.text()
  let payload = {}
  if (raw) {
    try {
      payload = JSON.parse(raw)
    } catch {
      if (res.ok) throw new Error('服务响应不是有效的 JSON。')
      throw new Error(raw || `HTTP ${res.status}`)
    }
  }
  if (payload && typeof payload.success === 'boolean') {
    if (!payload.success) throw new Error(payload.message || '请求失败')
    return payload
  }
  if (!res.ok) throw new Error((payload && (payload.message || payload.detail)) || `HTTP ${res.status}`)
  return { success: true, data: payload, message: '' }
}

function isValidHttpURL(raw) {
  try {
    const url = new URL(raw)
    return ['http:', 'https:'].includes(url.protocol) && Boolean(url.hostname)
      && !url.username && !url.password && !url.search && !url.hash
  } catch { return false }
}

function normalizeConfig(raw) {
  const input = isRecord(raw) ? raw : {}
  return {
    enabled: bool(input.enabled, false),
    service_mode: input.service_mode === 'external' ? 'external' : 'local',
    external_url: str(input.external_url, DEFAULT_CONFIG.external_url),
    management_token: '',
    management_token_set: bool(input.management_token_set, Boolean(input.management_token)),
    clear_management_token: false,
    external_tmdb_api_key: '',
    external_tmdb_api_key_set: bool(input.external_tmdb_api_key_set, Boolean(input.external_tmdb_api_key)),
    clear_external_tmdb_api_key: false,
    bangumi_api_url: str(input.bangumi_api_url, DEFAULT_CONFIG.bangumi_api_url),
    tvdb_api_url: str(input.tvdb_api_url, DEFAULT_CONFIG.tvdb_api_url),
    reference_priority: str(input.reference_priority, DEFAULT_CONFIG.reference_priority),
    bangumi_use_proxy: bool(input.bangumi_use_proxy, true),
    enable_correction: bool(input.enable_correction, true),
    assume_season_by_window: bool(input.assume_season_by_window, false),
    production_cycle_gap_days: num(input.production_cycle_gap_days, DEFAULT_CONFIG.production_cycle_gap_days),
    grace_episodes: num(input.grace_episodes, DEFAULT_CONFIG.grace_episodes),
    source: input.source === null ? '' : str(input.source, DEFAULT_CONFIG.source),
    port: num(input.port, DEFAULT_CONFIG.port),
    history_max_records: num(input.history_max_records, DEFAULT_CONFIG.history_max_records),
  }
}

function validateConfig(cfg) {
  const errors = []
  const externalURL = String(cfg.external_url || '').trim()
  if (cfg.service_mode === 'external') {
    if (!externalURL || !isValidHttpURL(externalURL)) errors.push('外部服务地址必须为不含账号、查询参数或片段的 HTTP(S) 基础地址。')
  } else if (externalURL && !isValidHttpURL(externalURL)) {
    errors.push('外部服务地址格式无效，请切换到「外部服务」模式修正或清空。')
  }
  const tvdbURL = String(cfg.tvdb_api_url || '').trim()
  if (!tvdbURL || !isValidHttpURL(tvdbURL)) errors.push('TVDB API 地址必须为不含账号、查询参数或片段的 HTTP(S) 地址。')
  const bangumiURL = String(cfg.bangumi_api_url || '').trim().replace(/\/+$/, '')
  if (!bangumiURL || !isValidHttpURL(bangumiURL)) {
    errors.push('Bangumi API 地址必须为不含账号、查询参数或片段的 HTTP(S) 地址。')
  } else if (cfg.bangumi_use_proxy && bangumiURL !== 'https://api.bgm.tv') {
    errors.push('启用 Bangumi 代理时必须使用默认地址 https://api.bgm.tv；自定义地址请先关闭代理。')
  }
  const sourceURL = String(cfg.source || '').trim()
  if (sourceURL && !isValidHttpURL(sourceURL)) errors.push('自定义分季 JSON 数据源必须为不含账号、查询参数或片段的 HTTP(S) 地址。')
  const references = String(cfg.reference_priority || '').split(',').map(v => v.trim().toLowerCase())
  if (references.some(v => !['tvdb', 'bangumi'].includes(v)) || new Set(references).size !== references.length) {
    errors.push('分季参照源仅支持 tvdb、bangumi，且不能重复或包含空项。')
  }
  for (const [key, label, min, max] of LIMITS) {
    if (!Number.isInteger(cfg[key]) || cfg[key] < min || cfg[key] > max) errors.push(`${label}须为 ${min}–${max} 的整数。`)
  }
  return errors
}

function pad2(value) {
  return String(value).padStart(2, '0')
}

function pointText(point) {
  return `S${pad2(point.season)}E${pad2(point.episode)}`
}

function rangeText(range) {
  if (!range) return '—'
  if (typeof range === 'string') return range || '—'
  const begin = pointText(range.begin || {})
  const end = pointText(range.end || {})
  return begin === end ? begin : `${begin} – ${end}`
}

function timeText(value) {
  if (typeof value !== 'string' && typeof value !== 'number' || value === '') return '—'
  const date = new Date(typeof value === 'number' ? (value < 1e12 ? value * 1000 : value) : value)
  return Number.isNaN(date.getTime()) ? String(value) : date.toLocaleString('zh-CN', { hour12: false })
}

function statusInfo(status) {
  switch (String(status || '').toLowerCase()) {
    case 'running': case 'active': case 'ready': return { label: '运行中', tone: 'ok' }
    case 'stopped': return { label: '已停止', tone: 'neutral' }
    case 'disabled': return { label: '未启用', tone: 'neutral' }
    case 'degraded': return { label: '部分上游异常', tone: 'warn' }
    case 'incompatible': return { label: '宿主不兼容', tone: 'err' }
    case 'starting': case 'connecting': return { label: '连接中', tone: 'info' }
    case 'error': case 'failed': case 'unhealthy': return { label: '异常', tone: 'err' }
    default: return { label: status ? String(status) : '—', tone: 'neutral' }
  }
}

function resultInfo(record) {
  const status = record.status || record.result || (record.updated === true ? 'changed' : record.updated === false ? 'unchanged' : '')
  switch (status) {
    case 'changed': return { label: '已修正', tone: 'ok' }
    case 'unchanged': return { label: '未改动', tone: 'neutral' }
    case 'skipped': return { label: '已跳过', tone: 'warn' }
    case 'failed': return { label: '失败', tone: 'err' }
    default: return { label: status || '未知', tone: 'neutral' }
  }
}

function upstreamInfo(sample) {
  if (!sample) return { label: '尚无记录', tone: 'neutral' }
  if (sample.state === 'unknown') return { label: '未采样', tone: 'neutral' }
  if (sample.reachable === false || sample.state === 'failed' || sample.state === 'unavailable') {
    return { label: '连接失败', tone: 'err' }
  }
  if ((sample.available === false && sample.reachable === true) || sample.state === 'degraded') {
    return { label: '已响应但不可用', tone: 'warn' }
  }
  if (sample.reachable === true || sample.available === true || sample.state === 'available') {
    return { label: '响应正常', tone: 'ok' }
  }
  return { label: sample.checked_at == null ? '未采样' : '无法探测', tone: 'neutral' }
}

function latencyText(value) {
  return typeof value === 'number' && Number.isFinite(value) ? `${value.toFixed(1)} ms` : '—'
}

function parseSample(value, fallbackName = '') {
  if (!isRecord(value)) return null
  const sampleState = typeof value.state === 'string' ? value.state.toLowerCase() : ''
  return {
    name: str(value.name, fallbackName),
    state: sampleState,
    reachable: sampleState !== 'unknown' && typeof value.reachable === 'boolean' ? value.reachable : null,
    available: sampleState !== 'unknown' && typeof value.available === 'boolean' ? value.available : null,
    latency_ms: sampleState !== 'unknown' && typeof value.latency_ms === 'number' ? value.latency_ms : null,
    status_code: typeof value.status_code === 'number' ? value.status_code : null,
    message: str(value.message),
    checked_at: typeof value.checked_at === 'string' || typeof value.checked_at === 'number'
      ? value.checked_at : (typeof value.time === 'string' || typeof value.time === 'number' ? value.time : null),
  }
}

function sampleStats(samples) {
  let observed = 0
  let reachable = 0
  const latencies = []
  for (const sample of samples) {
    if (typeof sample.reachable !== 'boolean') continue
    observed++
    if (!sample.reachable) continue
    reachable++
    if (typeof sample.latency_ms === 'number' && Number.isFinite(sample.latency_ms)) latencies.push(sample.latency_ms)
  }
  latencies.sort((a, b) => a - b)
  return {
    sample_count: observed,
    reachable_count: reachable,
    reachability_percent: observed ? (reachable * 100) / observed : null,
    latency_sample_count: latencies.length,
    avg_latency_ms: latencies.length ? latencies.reduce((a, b) => a + b, 0) / latencies.length : null,
    p90_latency_ms: latencies.length ? latencies[Math.ceil(latencies.length * 0.9) - 1] : null,
  }
}

function parseUpstreamHistory(data) {
  const rawItems = isRecord(data) && Array.isArray(data.items) ? data.items : []
  const grouped = new Map()
  const addSample = (name, sample) => {
    if (!name || !sample) return
    const list = grouped.get(name) || []
    list.push({ ...sample, name })
    grouped.set(name, list)
  }
  for (const slot of rawItems) {
    if (!isRecord(slot)) continue
    if (Array.isArray(slot.items)) {
      for (const item of slot.items) {
        const sample = parseSample(item)
        if (!sample || !sample.name) continue
        if (sample.checked_at == null) {
          const stamp = slot.checked_at ?? slot.time ?? slot.slot
          if (typeof stamp === 'string' || typeof stamp === 'number') sample.checked_at = stamp
        }
        addSample(sample.name, sample)
      }
    } else if (typeof slot.name === 'string' && Array.isArray(slot.samples)) {
      for (const item of slot.samples) addSample(slot.name, parseSample(item))
    } else if (typeof slot.name === 'string') {
      addSample(slot.name, parseSample(slot))
    }
  }
  const series = []
  for (const [name, samples] of grouped) {
    series.push({
      name,
      samples,
      latest: samples.length ? samples[samples.length - 1] : null,
      stats: sampleStats(samples),
    })
  }
  const windowStart = isRecord(data) ? data.window_start : null
  const windowEnd = isRecord(data) ? data.window_end : null
  return { series, window_start: windowStart, window_end: windowEnd }
}

function parseHistoryPage(data) {
  if (!isRecord(data) || !Array.isArray(data.items) || typeof data.total !== 'number') {
    throw new Error('修正历史响应格式无效。')
  }
  return {
    items: data.items.filter(isRecord),
    total: data.total,
    page: num(data.page, state.historyPage),
    page_size: num(data.page_size, state.historyPageSize),
    retention_days: num(data.retention_days, null),
  }
}

function parseMappingResult(data, tmdbId) {
  if (!isRecord(data) || !isRecord(data.mapping)) throw new Error('映射响应格式无效：缺少 mapping 对象。')
  const pairs = []
  for (const [seasonKey, episodes] of Object.entries(data.mapping)) {
    if (!isRecord(episodes)) continue
    for (const [episodeKey, target] of Object.entries(episodes)) {
      if (!isRecord(target)) continue
      pairs.push({
        before: { season: Number(seasonKey), episode: Number(episodeKey) },
        after: { season: num(target.season, 0), episode: num(target.episode, 0) },
      })
    }
  }
  pairs.sort((a, b) => a.before.season - b.before.season || a.before.episode - b.before.episode)
  const show = isRecord(data.show) ? data.show : null
  return { tmdb_id: tmdbId, pairs, show }
}

function showToast(message, hostKind = 'success') {
  state.toast = message
  if (bridge && bridge.toast && typeof bridge.toast[hostKind] === 'function') {
    try {
      Promise.resolve(bridge.toast[hostKind](message)).catch(() => {})
    } catch { /* 宿主 toast 失败不影响面板 */ }
  }
  if (toastEl) {
    toastEl.textContent = message
    toastEl.hidden = false
  }
  clearTimeout(toastTimer)
  toastTimer = setTimeout(() => {
    state.toast = ''
    if (toastEl) toastEl.hidden = true
  }, 3200)
}

let toastEl = null

function setOverviewFromData(data, syncConfig) {
  if (!isRecord(data) || !isRecord(data.config) || !isRecord(data.status)) {
    throw new Error('概览响应格式无效：缺少配置或服务状态。')
  }
  state.overview = data
  if (syncConfig) {
    const config = normalizeConfig(data.config)
    state.saved = config
    state.draft = { ...config }
    state.configError = ''
  }
}

async function loadOverview(syncConfig = false) {
  state.overviewLoading = true
  state.overviewError = ''
  render()
  try {
    const { data } = await api('overview')
    setOverviewFromData(data, syncConfig)
  } catch (error) {
    state.overviewError = errorText(error, '服务概览加载失败。')
  } finally {
    state.overviewLoading = false
    render()
  }
}

async function loadHistory() {
  state.historyLoading = true
  state.historyError = ''
  render()
  try {
    const { data } = await api('history', {
      query: {
        page: state.historyPage,
        page_size: state.historyPageSize,
        query: state.historyQuery,
        status: state.historyStatus,
      },
    })
    state.history = parseHistoryPage(data)
    state.selected.clear()
  } catch (error) {
    state.history = null
    state.historyError = errorText(error, '修正历史加载失败。')
  } finally {
    state.historyLoading = false
    render()
  }
}

async function loadUpstreams() {
  state.upstreamLoading = true
  state.upstreamError = ''
  render()
  try {
    const { data } = await api('upstreams/history')
    state.upstream = parseUpstreamHistory(data)
  } catch (error) {
    state.upstream = null
    state.upstreamError = errorText(error, '上游监测历史加载失败。')
  } finally {
    state.upstreamLoading = false
    render()
  }
}

async function loadLogs() {
  state.logsLoading = true
  state.logsError = ''
  render()
  try {
    const { data } = await api('logs')
    if (!isRecord(data) || !Array.isArray(data.items)) throw new Error('服务日志响应格式无效。')
    state.logs = {
      total: num(data.total, data.items.length),
      items: data.items.filter(isRecord).map(item => ({
        time: item.time ?? item.timestamp ?? '',
        level: str(item.level),
        message: str(item.message),
      })),
    }
  } catch (error) {
    state.logs = null
    state.logsError = errorText(error, '服务日志加载失败。')
  } finally {
    state.logsLoading = false
    render()
  }
}

async function runProbe() {
  if (state.probing) return
  state.probing = true
  state.probeError = ''
  state.actionError = ''
  render()
  try {
    const { data } = await api('probe', { method: 'POST', body: {} })
    state.probe = {
      state: isRecord(data) ? data.state : undefined,
      upstreams: isRecord(data) && Array.isArray(data.upstreams)
        ? data.upstreams.map(item => parseSample(item)).filter(Boolean)
        : [],
    }
    showToast('服务与上游检测完成')
    const { data: overview } = await api('overview')
    setOverviewFromData(overview, false)
  } catch (error) {
    state.probeError = errorText(error, '服务检测失败。')
  } finally {
    state.probing = false
    render()
  }
}

async function runControl(action, tmdbId) {
  if (state.busy) return false
  state.busy = `control:${action}`
  state.actionError = ''
  render()
  try {
    const body = { action }
    if (tmdbId) body.tmdb_id = tmdbId
    const result = await api('control', { method: 'POST', body })
    if (isRecord(result.data) && isRecord(result.data.config)) {
      setOverviewFromData(result.data, false)
    }
    showToast(result.message || '服务操作已完成')
    return true
  } catch (error) {
    state.actionError = errorText(error, '服务控制失败。')
    return false
  } finally {
    state.busy = ''
    render()
  }
}

async function saveConfig() {
  if (state.busy) return
  captureConfigForm()
  if (!state.draft) return
  const errors = validateConfig(state.draft)
  if (errors.length) {
    state.configError = errors.join(' ')
    render()
    return
  }
  state.busy = 'save'
  state.configError = ''
  render()
  try {
    const payload = { ...state.draft }
    payload.external_url = String(payload.external_url || '').trim().replace(/\/+$/, '')
    payload.bangumi_api_url = String(payload.bangumi_api_url || '').trim().replace(/\/+$/, '')
    payload.tvdb_api_url = String(payload.tvdb_api_url || '').trim().replace(/\/+$/, '')
    payload.source = String(payload.source || '').trim()
    payload.reference_priority = String(payload.reference_priority || '').trim().toLowerCase()
    const result = await api('save_config', { method: 'POST', body: { config: payload } })
    if (isRecord(result.data) && isRecord(result.data.config)) {
      setOverviewFromData(result.data, true)
    } else {
      const { data } = await api('overview')
      setOverviewFromData(data, true)
    }
    showToast(result.message || '配置已保存')
  } catch (error) {
    state.configError = errorText(error, '配置保存失败。')
  } finally {
    state.busy = ''
    render()
  }
}

async function resetDefaults() {
  if (state.busy) return
  const perform = async () => {
    state.busy = 'reset'
    state.configError = ''
    render()
    try {
      const result = await api('reset_defaults', { method: 'POST', body: {} })
      if (isRecord(result.data) && isRecord(result.data.config)) setOverviewFromData(result.data, true)
      else {
        const { data } = await api('overview')
        setOverviewFromData(data, true)
      }
      showToast(result.message || '已恢复默认配置')
    } catch (error) {
      state.configError = errorText(error, '恢复默认配置失败。')
    } finally {
      state.busy = ''
      render()
    }
  }
  openConfirm('恢复默认配置？', '此操作会保存默认配置并覆盖当前配置及未保存修改。敏感字段的处理以服务返回结果为准。', '恢复默认配置', perform)
}

function captureConfigForm() {
  const form = document.getElementById('config-form')
  if (!form || !state.draft) return
  const field = name => form.elements.namedItem(name)
  const value = name => {
    const el = field(name)
    return el ? String(el.value ?? '') : ''
  }
  const checked = name => {
    const el = field(name)
    return Boolean(el && el.checked)
  }
  const number = (name, fallback) => {
    const raw = value(name).trim()
    if (raw === '') return Number.NaN
    const parsed = Number(raw)
    return Number.isFinite(parsed) ? parsed : Number.NaN
  }
  const next = {
    enabled: checked('enabled'),
    service_mode: value('service_mode') === 'external' ? 'external' : 'local',
    external_url: value('external_url'),
    management_token: value('management_token'),
    management_token_set: state.draft.management_token_set,
    clear_management_token: checked('clear_management_token'),
    external_tmdb_api_key: value('external_tmdb_api_key'),
    external_tmdb_api_key_set: state.draft.external_tmdb_api_key_set,
    clear_external_tmdb_api_key: checked('clear_external_tmdb_api_key'),
    bangumi_api_url: value('bangumi_api_url'),
    tvdb_api_url: value('tvdb_api_url'),
    reference_priority: value('reference_priority'),
    bangumi_use_proxy: checked('bangumi_use_proxy'),
    enable_correction: checked('enable_correction'),
    assume_season_by_window: checked('assume_season_by_window'),
    production_cycle_gap_days: number('production_cycle_gap_days', state.draft.production_cycle_gap_days),
    grace_episodes: number('grace_episodes', state.draft.grace_episodes),
    source: value('source'),
    port: number('port', state.draft.port),
    history_max_records: number('history_max_records', state.draft.history_max_records),
  }
  state.draft = next
}

function captureSimForm() {
  const form = document.getElementById('simulate-form')
  if (!form) return
  const el = name => form.elements.namedItem(name)
  for (const key of ['tmdb_id', 'title', 'subtitle', 'publish_date', 'season', 'episode', 'season_end', 'episode_end']) {
    const field = el(key)
    if (field) state.simForm[key] = String(field.value ?? '')
  }
  const explicit = el('explicit_season')
  if (explicit) state.simForm.explicit_season = Boolean(explicit.checked)
}

async function runSimulate() {
  if (state.simLoading) return
  captureSimForm()
  const form = state.simForm
  const tmdbId = Number(form.tmdb_id)
  const season = Number(form.season)
  const episode = Number(form.episode)
  if (!Number.isSafeInteger(tmdbId) || tmdbId < 1
    || !Number.isSafeInteger(season) || season < 0
    || !Number.isSafeInteger(episode) || episode < 1
    || !String(form.title).trim()) {
    state.simError = '请填写正整数 TMDB ID、集号及媒体标题；季号须为非负整数（S00 为特别篇）。'
    render()
    return
  }
  const hasSeasonEnd = String(form.season_end ?? '').trim() !== ''
  const hasEpisodeEnd = String(form.episode_end ?? '').trim() !== ''
  if (hasSeasonEnd !== hasEpisodeEnd) {
    state.simError = '结束季和结束集须同时填写，且结束点不得早于起始点。'
    render()
    return
  }
  const payload = {
    tmdb_id: tmdbId,
    title: String(form.title).trim(),
    subtitle: String(form.subtitle || ''),
    publish_date: String(form.publish_date || ''),
    season,
    episode,
    explicit_season: Boolean(form.explicit_season),
  }
  if (hasSeasonEnd) {
    const seasonEnd = Number(form.season_end)
    const episodeEnd = Number(form.episode_end)
    if (!Number.isSafeInteger(seasonEnd) || seasonEnd < 0
      || !Number.isSafeInteger(episodeEnd) || episodeEnd < 1
      || seasonEnd < season || (seasonEnd === season && episodeEnd < episode)) {
      state.simError = '结束季和结束集须同时填写，且结束点不得早于起始点。'
      render()
      return
    }
    payload.season_end = seasonEnd
    payload.episode_end = episodeEnd
  }
  state.simLoading = true
  state.simError = ''
  state.simResult = null
  render()
  try {
    const { data } = await api('simulate', { method: 'POST', body: payload })
    if (!isRecord(data) || typeof data.updated !== 'boolean') throw new Error('推演响应缺少有效的修正决策。')
    state.simResult = data
  } catch (error) {
    state.simError = errorText(error, '季集推演失败。')
  } finally {
    state.simLoading = false
    render()
  }
}

async function lookupMappings() {
  if (state.mappingLoading) return
  const input = document.getElementById('mapping-id')
  if (input) state.mappingId = input.value.trim()
  const id = Number(state.mappingId)
  if (!/^\d+$/.test(state.mappingId) || !Number.isSafeInteger(id) || id < 1) {
    state.mappingError = '请输入正整数 TMDB ID。'
    state.mappingResult = null
    render()
    return
  }
  state.mappingLoading = true
  state.mappingError = ''
  state.mappingResult = null
  render()
  try {
    const { data } = await api('mappings', { query: { tmdb_id: id } })
    state.mappingResult = parseMappingResult(data, id)
  } catch (error) {
    state.mappingError = errorText(error, '映射查询失败。')
  } finally {
    state.mappingLoading = false
    render()
  }
}

async function deleteHistory(ids) {
  if (state.busy) return
  state.busy = 'delete'
  state.historyError = ''
  render()
  try {
    const { message } = await api('clear_history', { method: 'POST', body: ids && ids.length ? { ids } : {} })
    state.selected.clear()
    state.historyPage = 1
    showToast(message || '历史清理请求已完成')
    state.busy = ''
    await loadHistory()
  } catch (error) {
    state.historyError = errorText(error, '修正历史清理失败。')
    state.busy = ''
    render()
  }
}

async function cleanupHistory(scope) {
  if (state.busy) return
  state.busy = 'cleanup'
  state.historyError = ''
  render()
  try {
    const { data, message } = await api('cleanup_history', {
      method: 'POST',
      body: {
        scope,
        ...(scope === 'filtered' ? { query: state.historyQuery, result: state.historyStatus } : {}),
        confirmed: true,
      },
    })
    state.selected.clear()
    state.historyPage = 1
    const deleted = isRecord(data) && typeof data.deleted === 'number' ? data.deleted : 0
    showToast(message || `已清理 ${deleted} 个资源`)
    state.busy = ''
    await loadHistory()
  } catch (error) {
    state.historyError = errorText(error, '修正历史清理失败。')
    state.busy = ''
    render()
  }
}

function openConfirm(title, message, confirmLabel, onConfirm) {
  state.confirm = { title, message, confirmLabel, onConfirm }
  render()
}

function closeConfirm() {
  state.confirm = null
  render()
}

async function confirmYes() {
  const pending = state.confirm
  if (!pending) return
  state.confirm = null
  try {
    if (typeof pending.onConfirm === 'function') await pending.onConfirm()
  } finally {
    if (!state.busy) render()
  }
}

function switchView(view) {
  if (state.view === 'config') captureConfigForm()
  if (state.view === 'simulate') captureSimForm()
  state.view = view
  state.actionError = ''
  render()
  if (view === 'history' && !state.history && !state.historyLoading) void loadHistory()
  if (view === 'upstreams' && !state.upstream && !state.upstreamLoading) void loadUpstreams()
}

function renderBanner(text, tone) {
  const toneIcon = tone === 'err' || tone === 'warn' ? 'alert' : tone === 'ok' ? 'check' : 'info'
  return `<div class="ct-banner" data-tone="${esc(tone)}">${icon(toneIcon)}<div>${esc(text)}</div></div>`
}

function renderBanners() {
  const banners = []
  if (!bridge || typeof bridge.fetch !== 'function') {
    banners.push(renderBanner('未能加载宿主沙箱桥（/api/v1/plugin/bridge.js）。请确认宿主版本支持社区沙箱 iframe 并已重新授权 ui:esm。', 'err'))
  }
  if (state.overviewError) banners.push(renderBanner(state.overviewError, 'err'))
  if (state.actionError) banners.push(renderBanner(state.actionError, 'err'))
  const overview = state.overview
  if (overview) {
    const status = isRecord(overview.status) ? overview.status : {}
    if (status.core_compatible === false) {
      banners.push(renderBanner('当前宿主核心未提供 metadata.tmdb / media.correct 所需挂钩。修正不会在识别、搜索、订阅或整理流程生效，请升级宿主核心；推演结果不代表生产挂钩已生效。', 'err'))
    }
    if (overview.config && overview.config.enabled && status.active === false && status.core_compatible !== false) {
      banners.push(renderBanner('插件配置已启用，但修正挂钩当前未生效，请检查服务运行状态和错误信息。', 'warn'))
    }
    if (status.error) banners.push(renderBanner(String(status.error), 'err'))
  }
  return banners.join('')
}

function renderMetric(label, value, hint, tone) {
  const normalizedTone = ['ok', 'warn', 'err', 'info'].includes(tone) ? tone : ''
  return `<div class="ct-metric"${normalizedTone ? ` data-tone="${normalizedTone}"` : ''}>
    <p class="ct-metric-label"><span>${esc(label)}</span></p>
    <p class="ct-metric-value">${esc(value)}</p>
    ${hint ? `<p class="ct-metric-hint">${esc(hint)}</p>` : ''}
  </div>`
}

function renderStatusList(items) {
  if (!items || !items.length) return '<p class="ct-hint">尚无上游检测结果。</p>'
  return `<div class="ct-list">${items.map(item => {
    const info = upstreamInfo(item)
    return `<div class="ct-well">
      <div class="ct-row-between">
        <span class="ct-item-title">${esc(String(item.name || '').toUpperCase())}</span>
        <div class="ct-row">
          <span class="ct-badge" data-tone="${esc(info.tone)}">${esc(info.label)}</span>
          <span class="ct-text ct-mono">${esc(latencyText(item.latency_ms))}</span>
          ${typeof item.status_code === 'number' && item.status_code > 0 ? `<span class="ct-badge">HTTP ${esc(item.status_code)}</span>` : ''}
        </div>
      </div>
      ${item.message ? `<p class="ct-hint">${esc(item.message)}</p>` : ''}
    </div>`
  }).join('')}</div>`
}

function hasRealTime(value) {
  if (typeof value !== 'string' && typeof value !== 'number') return false
  if (value === '') return false
  if (typeof value === 'string' && value.startsWith('0001-01-01')) return false
  const date = new Date(typeof value === 'number' ? (value < 1e12 ? value * 1000 : value) : value)
  return !Number.isNaN(date.getTime()) && date.getFullYear() > 1
}

function formatReferencePriority(value) {
  const list = Array.isArray(value) ? value : typeof value === 'string' ? value.split(',') : []
  const names = list.map(item => String(item || '').trim()).filter(Boolean).map(name => {
    const lower = name.toLowerCase()
    return lower === 'tvdb' ? 'TVDB' : lower === 'bangumi' ? 'Bangumi' : name
  })
  return names.length ? names.join(' → ') : '—'
}

function renderCacheState(cache) {
  if (cache === null || cache === undefined) return ''
  if (!isRecord(cache)) {
    return `<div class="ct-cache-section"><div class="ct-kv"><div class="ct-kv-label">缓存状态</div><p class="ct-kv-value ct-mono">${esc(String(cache))}</p></div></div>`
  }
  const inner = isRecord(cache.cache) ? cache.cache : cache
  const source = isRecord(cache.source) ? cache.source : null
  const failures = isRecord(cache.failures) ? Object.keys(cache.failures).length : Array.isArray(cache.failures) ? cache.failures.length : 0
  const count = typeof inner.count === 'number' ? inner.count : null
  const building = typeof inner.building === 'number' ? inner.building : null
  const itemsCount = Array.isArray(inner.items) ? inner.items.length : null
  const stateInfo = typeof cache.state === 'string' ? statusInfo(cache.state) : null
  const sourceInfo = source && typeof source.state === 'string' ? statusInfo(source.state) : null
  const cells = []
  if (count !== null || itemsCount !== null) {
    const total = count ?? itemsCount ?? 0
    const hint = building ? `正在构建 ${building} 条` : '已缓存剧集映射'
    cells.push({ label: '映射缓存', value: `${total} 条`, hint })
  } else if (typeof cache.cached_shows === 'number') {
    cells.push({ label: '映射缓存', value: `${cache.cached_shows} 条`, hint: '外部服务缓存' })
  }
  if (typeof cache.bangumi_use_proxy === 'boolean') {
    cells.push({
      label: 'Bangumi 代理',
      value: cache.bangumi_use_proxy ? '已启用' : '未启用',
      hint: cache.bangumi_use_proxy ? '通过宿主受控能力桥访问' : '直接访问 Bangumi API',
    })
  }
  if (cache.reference_priority !== undefined && cache.reference_priority !== null) {
    cells.push({ label: '分季参照顺序', value: formatReferencePriority(cache.reference_priority), hint: 'CureTMDb 固定优先' })
  }
  if (isRecord(cache.failures) || Array.isArray(cache.failures)) {
    cells.push({ label: '缓存失败记录', value: `${failures} 项`, hint: failures ? '最近构建存在失败项' : '暂无失败项' })
  }
  if (!cells.length) {
    for (const [key, value] of Object.entries(inner)) {
      if (cells.length >= 4) break
      if (value === null || typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean') {
        const text = value === null || value === '' ? '—' : typeof value === 'boolean' ? (value ? '是' : '否') : String(value)
        cells.push({ label: key, value: text, hint: '' })
      }
    }
  }
  let sourceHTML = ''
  if (source) {
    const chips = []
    if (typeof source.configured === 'boolean') {
      chips.push(`<span class="ct-badge" data-tone="${source.configured ? 'ok' : 'neutral'}">${source.configured ? '已配置源' : '未配置源'}</span>`)
    }
    if (typeof source.loaded === 'boolean') {
      chips.push(`<span class="ct-badge" data-tone="${source.loaded ? 'ok' : 'neutral'}">${source.loaded ? '数据源已加载' : '数据源未加载'}</span>`)
    }
    if (source.stale === true) chips.push('<span class="ct-badge" data-tone="warn">数据源已过期</span>')
    if (typeof source.entries === 'number') chips.push(`<span class="ct-badge">${source.entries} 条目</span>`)
    if (sourceInfo && source.state) {
      chips.push(`<span class="ct-badge" data-tone="${esc(sourceInfo.tone)}">${esc(sourceInfo.label)}</span>`)
    }
    const meta = []
    if (typeof source.generation === 'number' && source.generation > 0) meta.push(`代次 ${source.generation}`)
    if (hasRealTime(source.last_success)) meta.push(`上次成功 ${timeText(source.last_success)}`)
    else if (source.loaded === false) meta.push('尚未成功加载')
    if (hasRealTime(source.last_attempt)) meta.push(`上次尝试 ${timeText(source.last_attempt)}`)
    sourceHTML = `<div class="ct-cache-source">
      <div class="ct-cache-source-head"><span class="ct-label">分季数据源</span>${chips.join('')}</div>
      ${meta.length ? `<p class="ct-hint">${esc(meta.join(' · '))}</p>` : ''}
      ${source.error ? `<p class="ct-inline-error">${esc(String(source.error))}</p>` : ''}
    </div>`
  }
  return `<div class="ct-cache-section">
    <div class="ct-row-between">
      <span class="ct-label">缓存状态</span>
      ${stateInfo ? `<span class="ct-badge" data-tone="${esc(stateInfo.tone)}">${esc(stateInfo.label)}</span>` : ''}
    </div>
    ${cache.error ? `<p class="ct-inline-error">${esc(String(cache.error))}</p>` : ''}
    ${cells.length ? `<div class="ct-cache-grid">${cells.map(cell => `<div class="ct-kv">
      <div class="ct-kv-label">${esc(cell.label)}</div>
      <p class="ct-kv-value">${esc(cell.value)}</p>
      ${cell.hint ? `<p class="ct-hint">${esc(cell.hint)}</p>` : ''}
    </div>`).join('')}</div>` : '<p class="ct-hint">缓存暂无摘要信息，展开下方详情查看原始数据。</p>'}
    ${sourceHTML}
    <details class="ct-disclosure">
      <summary>查看原始缓存数据</summary>
      <pre class="ct-code ct-mono">${esc(JSON.stringify(cache, null, 2))}</pre>
    </details>
  </div>`
}

function renderOverview() {
  if (!state.overview) {
    return `<div class="ct-card"><div class="ct-empty">${state.overviewLoading ? '正在读取服务状态…' : '服务状态尚未加载。'}<div><button class="ct-btn" data-action="refresh">${icon('refresh')}<span>${state.overviewLoading ? '加载中…' : '重试加载'}</span></button></div></div></div>`
  }
  const ov = state.overview
  const status = isRecord(ov.status) ? ov.status : {}
  const config = isRecord(ov.config) ? ov.config : {}
  const stats = isRecord(ov.stats) ? ov.stats : {}
  const active = typeof status.active === 'boolean' ? status.active : null
  const external = (status.mode || config.service_mode) === 'external'
  const stateInfo = statusInfo(status.state)
  const stateTone = stateInfo.tone
  const history = Array.isArray(ov.history) ? ov.history.filter(isRecord) : []
  const upstreams = Array.isArray(ov.upstreams) ? ov.upstreams.map(item => parseSample(item)).filter(Boolean) : []
  const probeItems = state.probe ? state.probe.upstreams : upstreams
  const busy = Boolean(state.busy)
  const version = status.version || status.installed_version || (isRecord(status.health) ? status.health.version : '')
  const compatibilityTone = status.core_compatible === true ? 'ok' : status.core_compatible === false ? 'err' : 'neutral'
  const compatibilityLabel = status.core_compatible === true ? '支持所需挂钩' : status.core_compatible === false ? '缺少所需挂钩' : '未知'
  return `
    <div class="ct-metrics">
      ${renderMetric('累计处理', typeof stats.total_calls === 'number' ? stats.total_calls : '—', '实际修正处理调用')}
      ${renderMetric('已修正', typeof stats.updated_calls === 'number' ? stats.updated_calls : '—', '实际发生季集改写的调用', 'ok')}
      ${renderMetric('最近命中', stats.last_hit_at ? timeText(stats.last_hit_at) : '尚无记录', '')}
      ${renderMetric('挂钩状态', status.core_compatible === false ? '不可用' : active === true ? '已生效' : active === false ? '未生效' : '未知', external ? '外部服务' : '本地内嵌 · 宿主 UDS', status.core_compatible === false ? 'err' : active === true ? 'ok' : 'neutral')}
    </div>
    <section class="ct-card">
      <div class="ct-card-head">
        <div><h2 class="ct-card-title">运行状态与服务控制</h2><p class="ct-card-desc">运行状态以服务返回的数据为准；启停本地引擎会改变生产挂钩状态。</p></div>
        <div class="ct-card-head-actions">
          <button class="ct-btn ct-btn-xs ct-btn-ghost" data-action="logs-open">${icon('scroll')}<span>服务日志</span></button>
        </div>
      </div>
      <div class="ct-well">
        <div class="ct-grid-2">
          <div class="ct-kv"><div class="ct-kv-label">运行状态</div><span class="ct-badge" data-tone="${esc(stateTone)}">${esc(stateInfo.label)}</span></div>
          <div class="ct-kv"><div class="ct-kv-label">部署模式</div><p class="ct-kv-value">${external ? '外部服务' : '插件进程内嵌 · 宿主 UDS 能力桥'}</p></div>
          <div class="ct-kv"><div class="ct-kv-label">连接方式 / 地址</div><p class="ct-kv-value ct-mono">${esc(external ? (status.address || config.external_url || '未配置') : '本地内嵌服务，不暴露独立 TCP 监听')}</p></div>
          <div class="ct-kv"><div class="ct-kv-label">核心兼容性</div><span class="ct-badge" data-tone="${compatibilityTone}">${compatibilityLabel}</span></div>
          ${version ? `<div class="ct-kv"><div class="ct-kv-label">服务版本</div><p class="ct-kv-value ct-mono">${esc(String(version))}</p></div>` : ''}
        </div>
        ${renderCacheState(status.cache)}
      </div>
      ${external ? renderBanner('外部服务的启动、停止及重启由部署工具管理。插件不读取或转发宿主 TMDB 凭据，外部连接使用插件自行配置的令牌与可选 TMDB API Key。', 'info') : ''}
      <div class="ct-actions">
        <button class="ct-btn ct-btn-primary" data-action="control" data-control="start" ${external || active === true || busy || state.probing || status.core_compatible === false ? 'disabled' : ''}>${icon('play')}<span>启动服务</span></button>
        <button class="ct-btn ct-btn-secondary" data-action="control" data-control="stop" ${external || active === false || busy || state.probing ? 'disabled' : ''}>${icon('pause')}<span>停止服务</span></button>
        <button class="ct-btn ct-btn-ghost" data-action="control" data-control="restart" ${external || busy || state.probing ? 'disabled' : ''}>${icon('rotate')}<span>重启服务</span></button>
        <button class="ct-btn ct-btn-ghost" data-action="control" data-control="refresh" ${busy || state.probing ? 'disabled' : ''}>${icon('refresh')}<span>刷新数据源</span></button>
        <button class="ct-btn ct-btn-ghost" data-action="clear-cache" ${busy || state.probing ? 'disabled' : ''}>${icon('trash')}<span>清理映射缓存</span></button>
      </div>
      <div class="ct-row">
        <input class="ct-input ct-input-narrow" id="cache-id" inputmode="numeric" placeholder="清理指定 TMDB ID（留空清理全部）" aria-label="清理指定 TMDB ID（留空清理全部）" />
        <span class="ct-hint">清理缓存不会删除修正历史。</span>
      </div>
    </section>
    <section class="ct-card">
      <div class="ct-card-head">
        <div><h2 class="ct-card-title">${state.probe ? '最近手动检测' : '最近上游状态'}</h2><p class="ct-card-desc">${state.probe ? '手动检测不计入自动监测历史。' : '查看返回的最新上游状态，页面读取不会补入自动样本。'}</p></div>
        <div class="ct-card-head-actions">
          <button class="ct-btn ct-btn-xs ct-btn-ghost" data-action="tab" data-view="upstreams">监测历史</button>
        </div>
      </div>
      ${state.probeError ? `<p class="ct-inline-error">${esc(state.probeError)}</p>` : ''}
      ${state.probing ? '<p class="ct-hint">正在检测服务与上游…</p>' : ''}
      ${state.probe && state.probe.state != null ? `<p class="ct-hint">服务检测状态：${esc(typeof state.probe.state === 'string' ? state.probe.state : JSON.stringify(state.probe.state))}</p>` : ''}
      ${renderStatusList(probeItems)}
    </section>
    <section class="ct-card">
      <div class="ct-card-head">
        <div><h2 class="ct-card-title">最近修正记录</h2><p class="ct-card-desc">聚合真实资源的处理记录；推演不会写入此历史。</p></div>
        <div class="ct-card-head-actions">
          <button class="ct-btn ct-btn-xs ct-btn-ghost" data-action="tab" data-view="history">查看全部</button>
        </div>
      </div>
      ${history.length ? `<div class="ct-list">${history.slice(0, 5).map(record => {
        const info = resultInfo(record)
        return `<div class="ct-well">
          <div class="ct-row-between"><span class="ct-item-title">${esc(record.title || record.resource_title || '无标题')}</span><span class="ct-badge" data-tone="${esc(info.tone)}">${esc(info.label)}</span></div>
          <p class="ct-text ct-mono">${esc(rangeText(record.before))} → ${esc(rangeText(record.after))}</p>
          <p class="ct-hint">${esc(timeText(record.time))} · ${esc(record.count ?? 0)} 次</p>
        </div>`
      }).join('')}</div>` : '<p class="ct-hint">暂无修正历史记录。</p>'}
    </section>`
}

function renderConfig() {
  if (!state.draft) {
    return `<div class="ct-card"><div class="ct-empty">${state.overviewLoading ? '正在加载已保存配置…' : '请先成功加载服务概览后编辑配置。'}<div><button class="ct-btn" data-action="refresh">${icon('refresh')}<span>加载概览</span></button></div></div></div>`
  }
  const d = state.draft
  const busy = Boolean(state.busy || state.probing)
  const errors = validateConfig(d)
  const option = (value, label, current) => `<option value="${esc(value)}" ${current === value ? 'selected' : ''}>${esc(label)}</option>`
  const checkbox = (name, label, checked, hint) => `<label class="ct-switch-row">
    <span class="ct-switch-text"><strong>${esc(label)}</strong>${hint ? `<span>${esc(hint)}</span>` : ''}</span>
    <span class="ct-switch">
      <input type="checkbox" name="${esc(name)}" ${checked ? 'checked' : ''} />
      <span class="ct-switch-track"></span>
    </span>
  </label>`
  return `<form id="config-form" class="ct-form" data-mode="${esc(d.service_mode)}">
    ${state.configError ? renderBanner(state.configError, 'err') : ''}
    ${errors.length ? renderBanner(errors.join(' '), 'err') : ''}
    <fieldset class="ct-fieldset" ${busy ? 'disabled' : ''}>
      <section class="ct-card">
        <div class="ct-card-head"><div><h2 class="ct-card-title">插件与部署</h2><p class="ct-card-desc">配置改动统一由底部保存；未保存的启停选项不会改变生产行为。</p></div></div>
        ${checkbox('enabled', '启用插件', d.enabled, '启用后连接服务并注册 TMDB 元数据与季集修正挂钩；停用后恢复原始行为。')}
        <div class="ct-field">
          <label class="ct-label" for="ct-service-mode">部署方式</label>
          <select class="ct-select" id="ct-service-mode" name="service_mode">
            ${option('local', '本地内嵌（UDS）', d.service_mode)}
            ${option('external', '外部服务', d.service_mode)}
          </select>
        </div>
        <div class="ct-stack" data-external-only ${d.service_mode === 'external' ? '' : 'hidden'}>
          ${renderBanner('原生分季引擎运行在插件进程内时使用宿主 UDS 能力桥；外部模式请填写可访问的基础地址与可选凭据。', 'info')}
          <div class="ct-field">
            <label class="ct-label" for="ct-external-url">外部服务基础地址</label>
            <input class="ct-input" id="ct-external-url" name="external_url" value="${esc(d.external_url)}" placeholder="填写后端可访问的 HTTP(S) 地址" />
          </div>
          <div class="ct-field">
            <label class="ct-label" for="ct-management-token">外部服务管理令牌</label>
            <input class="ct-input" id="ct-management-token" name="management_token" type="password" autocomplete="new-password" value="${esc(d.management_token)}" placeholder="${d.management_token_set ? '已设置；留空保持现有令牌' : '未设置（可选）'}" />
            <div class="ct-row">
              <span class="ct-badge" data-tone="${d.clear_management_token ? 'warn' : 'neutral'}">${d.clear_management_token ? '保存后清除令牌' : d.management_token_set ? '已保存令牌（不回显）' : '未设置令牌'}</span>
              <label class="ct-checkbox-row"><input type="checkbox" name="clear_management_token" ${d.clear_management_token ? 'checked' : ''} /> 清除已保存令牌</label>
            </div>
          </div>
          <div class="ct-field">
            <label class="ct-label" for="ct-tmdb-key">外部服务 TMDB API Key（可选）</label>
            <input class="ct-input" id="ct-tmdb-key" name="external_tmdb_api_key" type="password" autocomplete="new-password" value="${esc(d.external_tmdb_api_key)}" placeholder="${d.external_tmdb_api_key_set ? '已设置；留空保持现有 API Key' : '未设置（可选）'}" />
            <div class="ct-row">
              <span class="ct-badge" data-tone="${d.clear_external_tmdb_api_key ? 'warn' : 'neutral'}">${d.clear_external_tmdb_api_key ? '保存后清除 API Key' : d.external_tmdb_api_key_set ? '已保存 API Key（不回显）' : '未设置 API Key'}</span>
              <label class="ct-checkbox-row"><input type="checkbox" name="clear_external_tmdb_api_key" ${d.clear_external_tmdb_api_key ? 'checked' : ''} /> 清除已保存 API Key</label>
            </div>
          </div>
        </div>
        <div class="ct-field">
          <label class="ct-label" for="ct-port">兼容监听端口</label>
          <input class="ct-input" id="ct-port" name="port" type="number" min="1024" max="65535" value="${esc(d.port)}" />
          <p class="ct-hint">保留原插件 PORT 配置兼容（1024–65535）；原生本地模式使用 UDS，不开放此 TCP 端口。</p>
        </div>
      </section>
      <section class="ct-card">
        <div class="ct-card-head"><div><h2 class="ct-card-title">分季参照源与上游 API</h2><p class="ct-card-desc">CureTMDb 固定优先，其后按所选顺序查询 TVDB、Bangumi；不确定或参考失败不会伪造成功修正。</p></div></div>
        <div class="ct-field">
          <label class="ct-label" for="ct-reference">分季参照源优先级</label>
          <select class="ct-select" id="ct-reference" name="reference_priority">
            ${option('tvdb,bangumi', 'TVDB → Bangumi（默认）', d.reference_priority)}
            ${option('bangumi,tvdb', 'Bangumi → TVDB', d.reference_priority)}
            ${option('tvdb', '仅 TVDB', d.reference_priority)}
            ${option('bangumi', '仅 Bangumi', d.reference_priority)}
          </select>
        </div>
        <div class="ct-grid-2">
          <div class="ct-field"><label class="ct-label" for="ct-tvdb">TVDB API 地址</label><input class="ct-input" id="ct-tvdb" name="tvdb_api_url" value="${esc(d.tvdb_api_url)}" /></div>
          <div class="ct-field"><label class="ct-label" for="ct-bangumi">Bangumi API 地址</label><input class="ct-input" id="ct-bangumi" name="bangumi_api_url" value="${esc(d.bangumi_api_url)}" /></div>
        </div>
        <div class="ct-field"><label class="ct-label" for="ct-source">自定义分季 JSON 数据源</label><input class="ct-input" id="ct-source" name="source" value="${esc(d.source)}" placeholder="${esc(DEFAULT_CONFIG.source)}" /></div>
        ${checkbox('bangumi_use_proxy', 'Bangumi 使用代理', d.bangumi_use_proxy, '启用后通过宿主受控能力桥使用已配置代理；插件不读取宿主代理凭据。')}
      </section>
      <section class="ct-card">
        <div class="ct-card-head"><div><h2 class="ct-card-title">季集修正规则与历史保留</h2><p class="ct-card-desc">保留原始季集、特别篇与明确季号；只有有依据的映射才会修改资源。</p></div></div>
        ${checkbox('enable_correction', '启用元数据修正', d.enable_correction, '在动画识别、搜索、订阅及整理环节按逻辑季集映射调整季集。')}
        ${checkbox('assume_season_by_window', '按播出窗口推断季号', d.assume_season_by_window, '资源标题默认落入 S01 且有发布时间时，尝试匹配目标季播出窗口。默认关闭。')}
        <div class="ct-grid-2">
          <div class="ct-field"><label class="ct-label" for="ct-cycle-gap">制作周期切分间隔（天）</label><input class="ct-input" id="ct-cycle-gap" name="production_cycle_gap_days" type="number" min="20" max="365" value="${esc(d.production_cycle_gap_days)}" /><p class="ct-hint">默认 70；范围 20–365。</p></div>
          <div class="ct-field"><label class="ct-label" for="ct-grace">最新季越界宽限（集）</label><input class="ct-input" id="ct-grace" name="grace_episodes" type="number" min="0" max="5" value="${esc(d.grace_episodes)}" /><p class="ct-hint">默认 2；范围 0–5，不制造不存在的剧集内容。</p></div>
        </div>
        <div class="ct-field"><label class="ct-label" for="ct-history-max">历史保留资源数</label><input class="ct-input" id="ct-history-max" name="history_max_records" type="number" min="100" max="100000" value="${esc(d.history_max_records)}" /><p class="ct-hint">超过 21 天自动过期；默认 10000；范围 100–100000。</p></div>
      </section>
    </fieldset>
    <div class="ct-form-footer">
      <span class="ct-hint">保存后将立即按新配置重建服务连接；未保存的改动不会生效。</span>
      <div class="ct-row">
        <button type="button" class="ct-btn ct-btn-ghost" data-action="reset-defaults" ${busy ? 'disabled' : ''}>${icon('rotate')}<span>恢复默认</span></button>
        <button type="submit" class="ct-btn ct-btn-primary" ${busy ? 'disabled' : ''}>${icon('check')}<span>${state.busy === 'save' ? '保存中…' : '保存配置'}</span></button>
      </div>
    </div>
  </form>`
}

function renderSimulate() {
  const f = state.simForm
  const result = state.simResult
  const mapping = state.mappingResult
  const show = mapping && isRecord(mapping.show) ? mapping.show : null
  const seasons = show && Array.isArray(show.seasons) ? show.seasons.filter(isRecord) : []
  const info = result ? resultInfo(result) : null
  return `
    <section class="ct-card">
      <div class="ct-card-head"><div><h2 class="ct-card-title">季集修正推演</h2><p class="ct-card-desc">使用已保存配置推演指定资源范围；不会修改真实资源，也不会写入生产历史。</p></div></div>
      ${state.simError ? `<p class="ct-inline-error">${esc(state.simError)}</p>` : ''}
      <form id="simulate-form" class="ct-well">
        <div class="ct-grid-2">
          <div class="ct-field"><label class="ct-label" for="ct-sim-id">TMDB ID</label><input class="ct-input" id="ct-sim-id" name="tmdb_id" type="number" min="1" data-sim-field value="${esc(f.tmdb_id)}" /></div>
          <div class="ct-field"><label class="ct-label" for="ct-sim-title">媒体标题</label><input class="ct-input" id="ct-sim-title" name="title" data-sim-field value="${esc(f.title)}" /></div>
          <div class="ct-field"><label class="ct-label" for="ct-sim-subtitle">资源副标题（可选）</label><input class="ct-input" id="ct-sim-subtitle" name="subtitle" data-sim-field value="${esc(f.subtitle)}" /></div>
          <div class="ct-field"><label class="ct-label" for="ct-sim-date">资源发布日期（可选）</label><input class="ct-input" id="ct-sim-date" name="publish_date" type="date" data-sim-field value="${esc(f.publish_date)}" /></div>
        </div>
        <div class="ct-grid-4">
          <div class="ct-field"><label class="ct-label" for="ct-sim-season">起始季</label><input class="ct-input" id="ct-sim-season" name="season" type="number" min="0" data-sim-field value="${esc(f.season)}" /></div>
          <div class="ct-field"><label class="ct-label" for="ct-sim-episode">起始集</label><input class="ct-input" id="ct-sim-episode" name="episode" type="number" min="1" data-sim-field value="${esc(f.episode)}" /></div>
          <div class="ct-field"><label class="ct-label" for="ct-sim-season-end">结束季（可选）</label><input class="ct-input" id="ct-sim-season-end" name="season_end" type="number" min="0" data-sim-field value="${esc(f.season_end)}" /></div>
          <div class="ct-field"><label class="ct-label" for="ct-sim-episode-end">结束集（可选）</label><input class="ct-input" id="ct-sim-episode-end" name="episode_end" type="number" min="1" data-sim-field value="${esc(f.episode_end)}" /></div>
        </div>
        <p class="ct-hint">结束季、集同时留空表示单集；填写时结束点不能早于起始点。特别篇不会被转换成正片季集。</p>
        <label class="ct-check-row"><input type="checkbox" name="explicit_season" data-sim-field ${f.explicit_season ? 'checked' : ''} /><span>明确指定季号（explicit_season：保留资源明确指定的季号，不将它当作默认 S01 推断）</span></label>
        <div class="ct-row">
          <button type="submit" class="ct-btn ct-btn-primary" ${state.simLoading ? 'disabled' : ''}>${icon('play')}<span>${state.simLoading ? '推演中…' : '执行推演'}</span></button>
          <button type="button" class="ct-btn ct-btn-ghost" data-action="sim-clear">${icon('x')}<span>清空表单</span></button>
        </div>
      </form>
      ${result ? `<div class="ct-well">
        <div class="ct-row-between"><span class="ct-item-title">推演结果</span><span class="ct-badge" data-tone="${esc(info.tone)}">${esc(info.label)}</span></div>
        <div class="ct-grid-2">
          <div class="ct-kv"><div class="ct-kv-label">修正前（季 / 集）</div><p class="ct-kv-value ct-mono">${esc(rangeText(result.before))}</p></div>
          <div class="ct-kv"><div class="ct-kv-label">修正后（季 / 集）</div><p class="ct-kv-value ct-mono">${esc(rangeText(result.after))}</p></div>
        </div>
        <p class="ct-text">原因：${esc(result.reason || '—')}</p>
        <p class="ct-hint">策略：${esc(result.strategy || '—')}</p>
        ${Array.isArray(result.evidence) && result.evidence.length ? `<div class="ct-list"><div class="ct-label">决策依据</div>${result.evidence.map(item => `<p class="ct-hint">${esc(item)}</p>`).join('')}</div>` : ''}
      </div>` : ''}
    </section>
    <section class="ct-card">
      <div class="ct-card-head"><div><h2 class="ct-card-title">季集映射查询</h2><p class="ct-card-desc">原始季集 → 修正季集。映射只来自服务返回的真实数据。</p></div></div>
      <form id="mapping-form" class="ct-filter-row">
        <input class="ct-input ct-input-narrow" id="mapping-id" inputmode="numeric" placeholder="TMDB ID" aria-label="TMDB ID" value="${esc(state.mappingId)}" />
        <button type="submit" class="ct-btn ct-btn-secondary" ${state.mappingLoading ? 'disabled' : ''}>${icon('search')}<span>${state.mappingLoading ? '查询中…' : '查询映射'}</span></button>
      </form>
      ${state.mappingError ? `<p class="ct-inline-error">${esc(state.mappingError)}</p>` : ''}
      ${mapping ? `<div class="ct-well">
        <div class="ct-row">
          <span class="ct-item-title">${esc(show ? show.name || `TMDB ${mapping.tmdb_id}` : `TMDB ${mapping.tmdb_id}`)}</span>
          <span class="ct-badge">TMDB ${esc(show && show.tmdb_id ? show.tmdb_id : mapping.tmdb_id)}</span>
          ${show && typeof show.anime === 'boolean' ? `<span class="ct-badge">${show.anime ? '动画' : '非动画'}</span>` : ''}
        </div>
        ${show && show.source ? `<p class="ct-hint">分季来源：${esc(show.source)}</p>` : ''}
        ${seasons.length ? `<div class="ct-row">${seasons.map(season => `<span class="ct-badge">S${pad2(num(season.season_number, 0))} · ${esc(season.episode_count ?? (Array.isArray(season.episodes) ? season.episodes.length : '—'))} 集</span>`).join('')}</div>` : ''}
      </div>
      ${mapping.pairs.length ? `<div class="ct-table-wrap"><table class="ct-table ct-table-compact"><thead><tr><th>原始季集</th><th>修正季集</th></tr></thead><tbody>${mapping.pairs.map(pair => `<tr><td class="ct-mono">${esc(pointText(pair.before))}</td><td class="ct-mono">${esc(pointText(pair.after))}</td></tr>`).join('')}</tbody></table></div>` : `<div class="ct-empty">服务返回空映射：没有可显示的季集映射；这不代表发生过成功修正。</div>`}` : ''}
    </section>`
}

function renderHistory() {
  const history = state.history
  const totalPages = history ? Math.max(1, Math.ceil(history.total / Math.max(1, history.page_size))) : 1
  const pageIds = history ? history.items.map(item => String(item.id)) : []
  const allSelected = pageIds.length > 0 && pageIds.every(id => state.selected.has(id))
  const busy = Boolean(state.busy)
  return `<section class="ct-card">
    <div class="ct-card-head">
      <div><h2 class="ct-card-title">修正历史</h2><p class="ct-card-desc">按资源聚合的真实处理记录；默认保留最近 21 天，查询和筛选覆盖服务端分页。</p></div>
      <div class="ct-card-head-actions">
        <button class="ct-btn ct-btn-xs ct-btn-ghost" data-action="history-cleanup" data-scope="expired" ${state.historyLoading || busy ? 'disabled' : ''}>${icon('trash')}<span>清理过期</span></button>
        <button class="ct-btn ct-btn-xs ct-btn-ghost" data-action="history-cleanup" data-scope="filtered" ${state.historyLoading || busy || !history || !history.total ? 'disabled' : ''}>${icon('trash')}<span>删除筛选结果</span></button>
        <button class="ct-btn ct-btn-xs ct-btn-ghost" data-action="history-delete" data-all="1" ${state.historyLoading || busy || !history || !history.total ? 'disabled' : ''}>${icon('trash')}<span>清空全部</span></button>
        <button class="ct-btn ct-btn-xs ct-btn-danger" data-action="history-delete" ${state.historyLoading || busy || state.selected.size === 0 ? 'disabled' : ''}>${icon('trash')}<span>删除选中 (${state.selected.size})</span></button>
      </div>
    </div>
    <form id="history-filter-form" class="ct-filter-row">
      <input class="ct-input ct-filter-search" id="history-query" placeholder="搜索媒体名、原资源标题" aria-label="搜索媒体名、原资源标题" value="${esc(state.historyQueryInput)}" />
      <button type="submit" class="ct-btn ct-btn-secondary" ${state.historyLoading ? 'disabled' : ''}>${icon('search')}<span>查询</span></button>
      <select class="ct-select ct-filter-select" id="history-status" aria-label="结果筛选">
        <option value="" ${state.historyStatus === '' ? 'selected' : ''}>全部结果</option>
        <option value="changed" ${state.historyStatus === 'changed' ? 'selected' : ''}>已修正</option>
        <option value="unchanged" ${state.historyStatus === 'unchanged' ? 'selected' : ''}>未改动</option>
        <option value="skipped" ${state.historyStatus === 'skipped' ? 'selected' : ''}>已跳过</option>
        <option value="failed" ${state.historyStatus === 'failed' ? 'selected' : ''}>失败</option>
      </select>
      <select class="ct-select ct-filter-compact" id="history-page-size" aria-label="每页数量">
        <option value="20" ${state.historyPageSize === 20 ? 'selected' : ''}>20 条 / 页</option>
        <option value="50" ${state.historyPageSize === 50 ? 'selected' : ''}>50 条 / 页</option>
        <option value="100" ${state.historyPageSize === 100 ? 'selected' : ''}>100 条 / 页</option>
      </select>
    </form>
    ${state.historyError ? `<p class="ct-inline-error">${esc(state.historyError)}</p>` : ''}
    ${state.historyLoading ? '<p class="ct-hint">正在读取修正历史…</p>' : ''}
    ${history && !state.historyLoading ? (history.items.length ? `<div class="ct-table-wrap"><table class="ct-table ct-table-selectable">
      <thead><tr>
        <th><span class="ct-table-check"><input type="checkbox" id="history-select-all" ${allSelected ? 'checked' : ''} aria-label="选择当前页全部记录" /></span></th>
        <th>时间 / 媒体资源</th><th>修正前 → 后</th><th>结果 / 次数</th><th>原因 / 策略</th>
      </tr></thead>
      <tbody>${history.items.map(record => {
        const id = String(record.id)
        const info = resultInfo(record)
        const filteredCount = state.historyStatus && isRecord(record.counts) && typeof record.counts[state.historyStatus] === 'number'
          ? record.counts[state.historyStatus] : null
        return `<tr>
          <td><span class="ct-table-check"><input type="checkbox" data-history-check value="${esc(id)}" ${state.selected.has(id) ? 'checked' : ''} aria-label="选择记录" /></span></td>
          <td>
            <div class="ct-item-title">${esc(record.title || '无媒体标题')}</div>
            ${record.resource_title ? `<div class="ct-hint">${esc(record.resource_title)}</div>` : ''}
            <div class="ct-hint">${esc(timeText(record.time))}${record.tmdb_id ? ` · TMDB ${esc(record.tmdb_id)}` : ''}</div>
          </td>
          <td class="ct-mono">${esc(rangeText(record.before))}<br />→ ${esc(rangeText(record.after))}</td>
          <td>
            <span class="ct-badge" data-tone="${esc(info.tone)}">${esc(info.label)}</span>
            <div class="ct-hint">${filteredCount !== null ? `${esc(filteredCount)} 次（共 ${esc(record.count)} 次）` : `${esc(record.count ?? 0)} 次`}</div>
          </td>
          <td><div class="ct-text">${esc(record.reason || '—')}</div>${record.strategy ? `<div class="ct-hint">${esc(record.strategy)}</div>` : ''}</td>
        </tr>`
      }).join('')}</tbody></table></div>` : '<div class="ct-empty">暂无符合条件的修正历史。真实处理记录会在挂钩生效后产生，推演不会计入。</div>') : ''}
    ${history ? `<div class="ct-pagination">
      <span class="ct-hint">第 ${esc(history.page)} / ${esc(totalPages)} 页 · 共 ${esc(history.total)} 条资源${history.retention_days ? ` · 保留 ${esc(history.retention_days)} 天` : ''}</span>
      <div class="ct-row">
        <button class="ct-btn ct-btn-ghost ct-btn-xs" data-action="history-page" data-page="${history.page - 1}" ${history.page <= 1 || state.historyLoading ? 'disabled' : ''}>${icon('chevronLeft')}<span>上一页</span></button>
        <button class="ct-btn ct-btn-ghost ct-btn-xs" data-action="history-page" data-page="${history.page + 1}" ${history.page >= totalPages || state.historyLoading ? 'disabled' : ''}><span>下一页</span>${icon('chevronRight')}</button>
      </div>
    </div>` : ''}
  </section>`
}

function renderUpstreams() {
  const upstream = state.upstream
  const probing = state.probing
  return `
    ${renderBanner('自动监测每半小时采样，最多保留 48 个时段（24 小时）。刷新页面只读取历史；「立即检测」不补入自动样本，也不改变自动历史统计。', 'info')}
    ${state.probeError ? `<p class="ct-inline-error">${esc(state.probeError)}</p>` : ''}
    ${state.probe ? `<section class="ct-card">
      <div class="ct-card-head"><div><h2 class="ct-card-title">最近手动检测</h2><p class="ct-card-desc">与下方自动历史独立，不计入自动统计。</p></div></div>
      ${state.probe.state != null ? `<p class="ct-hint">服务检测状态：${esc(typeof state.probe.state === 'string' ? state.probe.state : JSON.stringify(state.probe.state))}</p>` : ''}
      ${renderStatusList(state.probe.upstreams)}
    </section>` : ''}
    ${state.upstreamError ? `<p class="ct-inline-error">${esc(state.upstreamError)}</p>` : ''}
    ${state.upstreamLoading ? '<div class="ct-well"><p class="ct-hint">正在读取上游自动监测历史…</p></div>' : ''}
    ${upstream && (upstream.window_start != null || upstream.window_end != null) ? `<p class="ct-hint">监测窗口：${esc(timeText(upstream.window_start))} – ${esc(timeText(upstream.window_end))}</p>` : ''}
    ${upstream && upstream.series.length ? upstream.series.map(series => {
      const info = upstreamInfo(series.latest)
      const stats = series.stats
      return `<section class="ct-card">
        <div class="ct-card-head">
          <div><h2 class="ct-card-title">${esc(String(series.name || '').toUpperCase())} 连通性监测</h2><p class="ct-card-desc">${series.latest ? `最新自动检测：${esc(timeText(series.latest.checked_at))}` : '尚无自动采样记录'}</p></div>
          <span class="ct-badge" data-tone="${esc(info.tone)}">${esc(info.label)}</span>
        </div>
        <div class="ct-well"><div class="ct-grid-4">
          <div class="ct-kv"><div class="ct-kv-label">连通率</div><p class="ct-kv-value ct-mono">${typeof stats.reachability_percent === 'number' ? `${stats.reachability_percent.toFixed(2)}%` : '—'}</p></div>
          <div class="ct-kv"><div class="ct-kv-label">P90 延迟</div><p class="ct-kv-value ct-mono">${esc(latencyText(stats.p90_latency_ms))}</p></div>
          <div class="ct-kv"><div class="ct-kv-label">平均延迟</div><p class="ct-kv-value ct-mono">${esc(latencyText(stats.avg_latency_ms))}</p></div>
          <div class="ct-kv"><div class="ct-kv-label">有效样本 / 延迟样本</div><p class="ct-kv-value ct-mono">${esc(stats.sample_count)} / ${esc(stats.latency_sample_count)}</p></div>
        </div></div>
        <p class="ct-hint">连通率按收到响应的有效自动探测计算；未采样和不可测不计入分母。以下 ${series.samples.length} 个返回时段从旧到新排列。</p>
        <div class="ct-heatmap" role="img" aria-label="${esc(String(series.name || '').toUpperCase())} 半小时自动检测历史">${series.samples.map(sample => {
          const visual = upstreamInfo(sample)
          const tooltip = `${timeText(sample.checked_at)} · ${visual.label} · ${latencyText(sample.latency_ms)}${sample.status_code ? ` · HTTP ${sample.status_code}` : ''}${sample.message ? ` · ${sample.message}` : ''}`
          return `<div class="ct-heat-cell" data-tone="${esc(visual.tone === 'neutral' ? '' : visual.tone)}" title="${esc(tooltip)}"></div>`
        }).join('')}</div>
        ${series.latest && series.latest.message ? `<p class="ct-hint">最新自动检测说明：${esc(series.latest.message)}</p>` : ''}
        <div class="ct-legend">
          <span class="ct-legend-item"><span class="ct-legend-dot" data-tone="ok"></span>响应正常</span>
          <span class="ct-legend-item"><span class="ct-legend-dot" data-tone="warn"></span>已响应但不可用</span>
          <span class="ct-legend-item"><span class="ct-legend-dot" data-tone="err"></span>连接失败</span>
          <span class="ct-legend-item"><span class="ct-legend-dot"></span>未采样 / 不可测</span>
        </div>
      </section>`
    }).join('') : (!state.upstreamLoading ? `<div class="ct-card"><div class="ct-empty">暂无自动监测记录。启用服务后等待下一轮半小时采样；打开页面或手动检测不会补入历史。</div></div>` : '')}`
}

function renderView() {
  switch (state.view) {
    case 'config': return renderConfig()
    case 'simulate': return renderSimulate()
    case 'history': return renderHistory()
    case 'upstreams': return renderUpstreams()
    default: return renderOverview()
  }
}

function renderTopActions() {
  const busy = Boolean(state.busy)
  const refreshBtn = `<button class="ct-btn ct-btn-secondary" data-action="refresh" ${busy || state.overviewLoading ? 'disabled' : ''}>${icon('refresh')}<span>${state.overviewLoading ? '刷新中…' : '刷新'}</span></button>`
  const probeBtn = `<button class="ct-btn ct-btn-secondary" data-action="probe" ${busy || state.probing || !state.overview ? 'disabled' : ''}>${icon('activity')}<span>${state.probing ? '检测中…' : '立即检测'}</span></button>`
  const logsBtn = `<button class="ct-btn ct-btn-ghost" data-action="logs-open">${icon('scroll')}<span>服务日志</span></button>`
  switch (state.view) {
    case 'overview': case 'upstreams':
      return `${refreshBtn}${probeBtn}`
    case 'history':
      return `${refreshBtn}${logsBtn}`
    default:
      return logsBtn
  }
}

function renderOverlays() {
  const parts = []
  if (state.confirm) {
    parts.push(`<div class="ct-overlay" role="dialog" aria-modal="true">
      <div class="ct-modal ct-modal-sm">
        <h3 class="ct-card-title">${esc(state.confirm.title)}</h3>
        <p class="ct-hint">${esc(state.confirm.message)}</p>
        <div class="ct-modal-footer">
          <button class="ct-btn ct-btn-ghost" data-action="confirm-no">取消</button>
          <button class="ct-btn ct-btn-primary" data-action="confirm-yes">${esc(state.confirm.confirmLabel || '确认')}</button>
        </div>
      </div>
    </div>`)
  }
  if (state.logsOpen) {
    const logs = state.logs
    const items = logs && Array.isArray(logs.items) ? logs.items : []
    parts.push(`<div class="ct-overlay" role="dialog" aria-modal="true">
      <div class="ct-modal ct-modal-lg">
        <div class="ct-row-between">
          <div><h3 class="ct-card-title">服务日志</h3><p class="ct-card-desc">服务返回的运行记录与宿主插件日志分别查看，不读取未公开的宿主日志或凭据。</p></div>
          <span class="ct-badge">${logs ? `共 ${esc(logs.total)} 条` : '未加载'}</span>
        </div>
        <div class="ct-modal-body ct-list">
          ${state.logsError ? `<p class="ct-inline-error">${esc(state.logsError)}</p>` : ''}
          ${state.logsLoading ? '<p class="ct-hint">正在读取服务日志…</p>' : ''}
          ${items.length ? items.map(item => {
            const level = String(item.level || '').toLowerCase()
            const tone = ['error', 'fatal'].includes(level) ? 'err' : ['warn', 'warning'].includes(level) ? 'warn' : 'neutral'
            return `<div class="ct-well">
              <div class="ct-row"><span class="ct-mono ct-hint">${esc(timeText(item.time))}</span><span class="ct-badge" data-tone="${tone}">${esc(item.level || '—')}</span></div>
              <p class="ct-mono ct-log-line">${esc(item.message)}</p>
            </div>`
          }).join('') : (!state.logsLoading ? '<div class="ct-empty">暂无服务日志</div>' : '')}
        </div>
        <div class="ct-modal-footer">
          ${bridge && typeof bridge.openLogModal === 'function' ? `<button class="ct-btn ct-btn-ghost" data-action="host-logs">${icon('scroll')}<span>宿主插件日志</span></button>` : ''}
          <button class="ct-btn ct-btn-secondary" data-action="logs-refresh" ${state.logsLoading ? 'disabled' : ''}>${icon('refresh')}<span>刷新日志</span></button>
          <button class="ct-btn ct-btn-ghost" data-action="logs-close">${icon('x')}<span>关闭</span></button>
        </div>
      </div>
    </div>`)
  }
  return parts.join('')
}

function render() {
  if (!app) return
  app.innerHTML = `
    <div class="ct-topbar">
      <div class="ct-tabs" role="tablist" aria-label="CTMDbA 视图切换">
        ${TABS.map(tab => `<button class="ct-tab" role="tab" aria-selected="${state.view === tab.value ? 'true' : 'false'}" data-action="tab" data-view="${esc(tab.value)}">${esc(tab.label)}</button>`).join('')}
      </div>
      <div class="ct-top-actions">${renderTopActions()}</div>
    </div>
    ${renderBanners()}
    ${renderView()}
    ${renderOverlays()}
    <div id="toast" class="ct-toast" ${state.toast ? '' : 'hidden'}>${esc(state.toast)}</div>
  `
  toastEl = document.getElementById('toast')
  if (typeof bridge?.reportHeight === 'function') {
    requestAnimationFrame(() => { try { bridge.reportHeight() } catch { /* ignore */ } })
  }
}

async function handleClick(event) {
  const target = event.target.closest('[data-action]')
  if (!target) return
  const action = target.dataset.action
  switch (action) {
    case 'tab':
      switchView(target.dataset.view)
      return
    case 'refresh':
      if (state.view === 'history') void loadHistory()
      else if (state.view === 'upstreams') { void loadOverview(false); void loadUpstreams() }
      else if (state.view === 'config') { await loadOverview(true) }
      else void loadOverview(false)
      return
    case 'probe':
      void runProbe()
      return
    case 'control':
      await handleControl(target.dataset.control)
      return
    case 'clear-cache':
      await handleClearCache()
      return
    case 'reset-defaults':
      void resetDefaults()
      return
    case 'sim-clear':
      state.simForm = { ...EMPTY_SIM }
      state.simResult = null
      state.simError = ''
      render()
      return
    case 'history-page':
      state.historyPage = Math.max(1, Number(target.dataset.page) || 1)
      void loadHistory()
      return
    case 'history-delete':
      handleHistoryDelete(target.dataset.all === '1')
      return
    case 'history-cleanup':
      handleHistoryCleanup(target.dataset.scope === 'filtered' ? 'filtered' : 'expired')
      return
    case 'logs-open':
      state.logsOpen = true
      state.logs = null
      state.logsError = ''
      render()
      void loadLogs()
      return
    case 'logs-close':
      state.logsOpen = false
      render()
      return
    case 'logs-refresh':
      void loadLogs()
      return
    case 'host-logs':
      if (bridge && typeof bridge.openLogModal === 'function') {
        try { await bridge.openLogModal({ scope: `plugin:${PLUGIN_ID}` }) } catch (error) { showToast(errorText(error, '打开宿主日志失败'), 'error') }
      }
      return
    case 'confirm-no':
      closeConfirm()
      return
    case 'confirm-yes':
      await confirmYes()
      return
    default:
      return
  }
}

async function handleControl(controlAction) {
  if (!controlAction || state.busy) return
  if (controlAction === 'stop' || controlAction === 'restart') {
    const isStop = controlAction === 'stop'
    openConfirm(
      isStop ? '停止本地服务？' : '重启本地服务？',
      isStop ? '停止后生产挂钩不再生效，将恢复原始 TMDB 行为。' : '重启期间服务连接与生产挂钩可能暂时中断。',
      isStop ? '停止服务' : '重启服务',
      async () => { await runControl(controlAction) },
    )
    return
  }
  await runControl(controlAction)
}

async function handleClearCache() {
  if (state.busy) return
  const input = document.getElementById('cache-id')
  const raw = input ? input.value.trim() : ''
  if (raw && (!/^\d+$/.test(raw) || !Number.isSafeInteger(Number(raw)) || Number(raw) < 1)) {
    state.actionError = 'TMDB ID 须为正整数，留空表示清理全部映射缓存。'
    render()
    return
  }
  const id = raw ? Number(raw) : 0
  openConfirm(
    id ? `清理 TMDB ${id} 的映射缓存？` : '清理全部映射缓存？',
    '下次读取会重新构建，不删除修正历史。',
    '清理缓存',
    async () => { await runControl('clear_cache', id) },
  )
}

function handleHistoryDelete(all) {
  if (state.busy) return
  const ids = all ? [] : [...state.selected]
  const title = all ? '清空全部修正历史？' : `删除选中的 ${ids.length} 条修正历史？`
  openConfirm(
    title,
    '删除后不可恢复，只移除处理历史，不改变当前映射、配置或真实媒体。',
    all ? '清空全部历史' : '删除选中记录',
    async () => { await deleteHistory(ids) },
  )
}

function handleHistoryCleanup(scope) {
  if (state.busy) return
  const expired = scope === 'expired'
  const filteredDescription = `将删除当前筛选结果：关键词「${state.historyQuery || '全部'}」、结果「${state.historyStatus || '全部'}」${state.historyStatus ? '（仅移除该结果分类，其他分类与调用次数保留）' : '（移除匹配资源的全部分类）'}。此操作不可恢复。`
  openConfirm(
    expired ? '清理超过 21 天的修正历史？' : '删除当前筛选结果？',
    expired ? '将删除所有超过 21 天的资源处理记录；不会改变当前映射、配置或真实媒体。' : filteredDescription,
    expired ? '清理过期' : '删除筛选结果',
    async () => { await cleanupHistory(scope) },
  )
}

function handleSubmit(event) {
  const form = event.target
  if (!(form instanceof HTMLFormElement)) return
  if (form.id === 'config-form') {
    event.preventDefault()
    void saveConfig()
  } else if (form.id === 'simulate-form') {
    event.preventDefault()
    void runSimulate()
  } else if (form.id === 'mapping-form') {
    event.preventDefault()
    void lookupMappings()
  } else if (form.id === 'history-filter-form') {
    event.preventDefault()
    const query = document.getElementById('history-query')
    if (query) state.historyQueryInput = query.value
    state.historyQuery = state.historyQueryInput.trim()
    state.historyPage = 1
    void loadHistory()
  }
}

function handleInput(event) {
  const target = event.target
  if (!(target instanceof HTMLElement)) return
  if (target.dataset.simField) {
    const key = target.dataset.simField
    if (target instanceof HTMLInputElement && target.type === 'checkbox') {
      state.simForm[key] = target.checked
    } else if (target instanceof HTMLInputElement || target instanceof HTMLSelectElement) {
      state.simForm[key] = target.value
    }
    return
  }
  if (target.id === 'mapping-id' && target instanceof HTMLInputElement) {
    state.mappingId = target.value
    return
  }
  if (target.id === 'history-query' && target instanceof HTMLInputElement) {
    state.historyQueryInput = target.value
    return
  }
  if (target.closest('#config-form')) {
    captureConfigForm()
    if (target instanceof HTMLSelectElement && target.id === 'ct-service-mode') {
      syncConfigVisibility()
    }
  }
}

function syncConfigVisibility() {
  const form = document.getElementById('config-form')
  if (!form) return
  const select = document.getElementById('ct-service-mode')
  const mode = select instanceof HTMLSelectElement ? select.value : 'local'
  form.dataset.mode = mode
  for (const el of form.querySelectorAll('[data-external-only]')) {
    if (el instanceof HTMLElement) el.hidden = mode !== 'external'
  }
}

function handleChange(event) {
  const target = event.target
  if (!(target instanceof HTMLElement)) return
  if (target.id === 'history-status' && target instanceof HTMLSelectElement) {
    state.historyStatus = target.value
    state.historyPage = 1
    void loadHistory()
    return
  }
  if (target.id === 'history-page-size' && target instanceof HTMLSelectElement) {
    state.historyPageSize = Number(target.value) || 20
    state.historyPage = 1
    void loadHistory()
    return
  }
  if (target.id === 'history-select-all' && target instanceof HTMLInputElement) {
    const pageIds = state.history ? state.history.items.map(item => String(item.id)) : []
    if (target.checked) pageIds.forEach(id => state.selected.add(id))
    else pageIds.forEach(id => state.selected.delete(id))
    render()
    return
  }
  if (target.matches('[data-history-check]') && target instanceof HTMLInputElement) {
    const id = target.value
    if (target.checked) state.selected.add(id)
    else state.selected.delete(id)
    render()
    return
  }
  if (target.id === 'ct-service-mode') {
    captureConfigForm()
    syncConfigVisibility()
  }
}

function bindEvents() {
  if (!app) return
  app.addEventListener('click', event => { void handleClick(event) })
  app.addEventListener('submit', handleSubmit)
  app.addEventListener('input', handleInput)
  app.addEventListener('change', handleChange)
}

function boot() {
  bindEvents()
  if (!bridge || typeof bridge.fetch !== 'function') {
    render()
    return
  }
  if (typeof bridge.getTheme === 'function') {
    Promise.resolve(bridge.getTheme()).then(theme => {
      if (theme === 'light' || theme === 'dark') document.documentElement.dataset.theme = theme
    }).catch(() => {})
  }
  if (typeof bridge.onThemeChange === 'function') {
    bridge.onThemeChange(theme => {
      if (theme === 'light' || theme === 'dark') document.documentElement.dataset.theme = theme
    })
  }
  render()
  void loadOverview(true)
}

boot()
