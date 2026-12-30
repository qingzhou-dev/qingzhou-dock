export interface Role {
  id: number
  name: string
  description: string
  is_system: boolean
  is_admin: boolean
  all_libraries: boolean
  library_ids: number[]
  user_count?: number
}

export interface User {
  id: number
  username: string
  role: 'admin' | 'user'
  is_admin?: boolean
  roles?: Role[]
  is_active: boolean
  library_ids?: number[]
}

export interface StorageMount {
  id: number
  name: string
  driver_type: 'local' | 'webdav' | 'alist'
  base_path: string
  config_json: string
  redirect_enabled: boolean
}

export interface Library {
  id: number
  name: string
  media_type: 'movie' | 'tv' | 'anime' | 'mixed'
  mount_id: number
  root_paths: string[]
  scan_cron: string
  watch_enabled: boolean
  last_scanned_at?: string
}

export interface MediaItem {
  id: number
  library_id: number
  item_type: 'movie' | 'series' | 'season' | 'episode'
  parent_id?: number
  season_number: number
  episode_number: number
  title: string
  original_title: string
  overview: string
  tagline: string
  release_date: string
  year: number
  runtime_sec: number
  rating: number
  tmdb_id?: number
  imdb_id: string
  poster_path: string
  backdrop_path: string
  locked_fields: string[]
  match_status: 'matched' | 'unmatched' | 'manual' | 'local'
}

export interface MediaStream {
  id: number
  stream_index: number
  stream_type: 'video' | 'audio' | 'subtitle'
  codec: string
  language: string
  title: string
  channels: number
  is_default: boolean
  is_external: boolean
  rel_path?: string
}

export interface MediaSource {
  id: number
  rel_path: string
  source_type: 'file' | 'bdmv' | 'iso'
  source_role: 'main' | 'extra' | 'sample' | 'trailer'
  edition: string
  file_size: number
  container: string
  duration_sec: number
  width: number
  height: number
  video_codec: string
  hdr_type: string
  is_missing: boolean
  streams?: MediaStream[]
}

export interface Person {
  id: number
  tmdb_person_id: number
  name: string
  original_name: string
  profile_path: string
  biography: string
  birthday: string
  place_of_birth: string
  media_count?: number
}

export interface MediaCredit {
  id: number
  person_id: number
  credit_type: 'actor' | 'director' | 'writer'
  character_name: string
  sort_order: number
  person?: Person
}

export interface Genre {
  id: number
  name: string
}

export interface Collection {
  id: number
  tmdb_collection_id: number
  name: string
  overview: string
  poster_path: string
  backdrop_path: string
}

export interface ItemDetail {
  item: MediaItem
  sources?: MediaSource[]
  children?: MediaItem[]
  genres?: Genre[]
  credits?: MediaCredit[]
  collection?: Collection
}

export interface TMDBSearchResult {
  tmdb_id: number
  media_type: string
  title: string
  original_title: string
  overview: string
  release_date: string
  year: number
  poster_path?: string
  rating?: number
}

export interface MetaTubeSearchResult {
  provider_id: string
  provider: string
  id: string
  number: string
  title: string
  release_date: string
  year: number
  cover_url?: string
  thumb_url?: string
  score?: number
  actors?: string[]
}

export interface ScanTask {
  id: number
  task_type: string
  library_id?: number
  status: 'pending' | 'running' | 'completed' | 'failed' | 'cancelled'
  total_files: number
  processed_files: number
  matched_count: number
  unmatched_count: number
  current_file?: string
  error_message: string
  started_at?: string
  created_at: string
  finished_at?: string
}

export interface ScanTaskLog {
  id: number
  task_id: number
  level: 'info' | 'warn' | 'error'
  action: 'scan_start' | 'matched' | 'unmatched' | 'skipped' | 'relocated' | 'error' | 'scan_end' | string
  rel_path: string
  media_item_id?: number
  title: string
  match_status: string
  detail: string
  duration_ms: number
  created_at: string
}

export interface ScanTaskLogsResponse {
  task: ScanTask
  items: ScanTaskLog[]
  total: number
  summary: Record<string, number>
}

export interface AuditLog {
  id: number
  user_id?: number
  username: string
  category: string
  action: string
  target_type: string
  target_id: string
  status: string
  detail: string
  ip: string
  created_at: string
}

const TOKEN_KEY = 'qz_access_token'

export function getToken(): string {
  return localStorage.getItem(TOKEN_KEY) || ''
}

export function setToken(token: string) {
  if (token) {
    localStorage.setItem(TOKEN_KEY, token)
  } else {
    localStorage.removeItem(TOKEN_KEY)
  }
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    ...(init.headers as Record<string, string> || {}),
  }
  const tok = getToken()
  if (tok) {
    headers['Authorization'] = `Bearer ${tok}`
  }

  const resp = await fetch(path, { ...init, headers })
  if (resp.status === 401) {
    setToken('')
    if (!location.pathname.startsWith('/login')) {
      location.href = '/login'
    }
  }
  const text = await resp.text()
  let data: any = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      if (!resp.ok) {
        if (resp.status === 502 || resp.status === 504) {
          throw new Error(`请求超时或网关异常（HTTP ${resp.status}），请稍后刷新查看或检查反向代理超时设置`)
        }
        throw new Error(`请求失败（HTTP ${resp.status}）：服务返回了非 JSON 响应`)
      }
      throw new Error(`服务返回了无效的 JSON 响应（HTTP ${resp.status}），请检查反向代理或接口路径配置`)
    }
  }
  if (!resp.ok) {
    throw new Error(data?.error || `请求失败（HTTP ${resp.status}）`)
  }
  return data as T
}

export interface DiskStat {
  name: string
  path: string
  total_bytes: number
  used_bytes: number
  free_bytes: number
  used_percent: number
}

export interface SystemStats {
  hostname: string
  os: string
  arch: string
  platform: string
  uptime_sec: number
  process_uptime_sec: number
  cpu_model: string
  cpu_cores: number
  cpu_percent: number
  mem_total: number
  mem_used: number
  mem_available: number
  mem_percent: number
  go_alloc_bytes: number
  goroutines: number
  net_rx_bytes: number
  net_tx_bytes: number
  net_rx_bps: number
  net_tx_bps: number
  disks: DiskStat[]
}

export interface TrafficStats {
  http_in_bytes: number
  http_out_bytes: number
  http_in_bps: number
  http_out_bps: number
  stream_out_bytes: number
  stream_out_bps: number
  active_stream_count: number
  active_connections: number
}

export interface ActiveStream {
  session_key: string
  user_id: number
  username: string
  client_ip: string
  user_agent: string
  media_item_id: number
  title: string
  original_title?: string
  item_type?: string
  season_number?: number
  episode_number?: number
  source_id: number
  rel_path: string
  resolution?: string
  video_codec?: string
  file_size?: number
  position_sec: number
  duration_sec: number
  bytes_sent: number
  current_bps: number
  active_connections: number
  status: string
  started_at: string
  last_active_at: string
}

export interface MediaOverviewStats {
  library_count: number
  mount_count: number
  movie_count: number
  series_count: number
  episode_count: number
  unmatched_count: number
  source_count: number
  total_media_bytes: number
}

export interface DirEntry {
  name: string
  path: string
}

export interface BrowseFSResponse {
  current_path: string
  parent_path: string
  quick_roots: DirEntry[]
  entries: DirEntry[]
}

export interface BrowseMountResponse {
  mount_id: number
  current_path: string
  parent_path: string
  has_parent: boolean
  entries: DirEntry[]
}

export interface RSSFeed {
  id: number
  name: string
  url: string
  enabled: boolean
  library_id?: number
  qb_category: string
  qb_save_path: string
  qb_tags: string
  qb_paused: boolean
  include_keywords: string
  exclude_keywords: string
  proxy_url: string
  user_agent: string
  poll_interval_min: number
  skip_initial: boolean
  initial_synced: boolean
  last_polled_at?: string
  last_error: string
  created_at: string
  updated_at: string
}

export type DownloadStatus = 'queued' | 'downloading' | 'completed' | 'scanned' | 'skipped' | 'failed'

export interface DownloadJob {
  id: number
  feed_id?: number
  library_id?: number
  item_guid: string
  title: string
  torrent_hash: string
  qb_category: string
  qb_tags: string
  save_path: string
  total_size: number
  progress: number
  dl_speed: number
  up_speed: number
  eta_sec: number
  qb_state: string
  status: DownloadStatus
  error_message: string
  scan_task_id?: number
  completed_at?: string
  scanned_at?: string
  created_at: string
  updated_at: string
}

export interface LiveTorrent {
  hash: string
  name: string
  size: number
  progress: number
  dlspeed: number
  upspeed: number
  eta: number
  state: string
  category: string
  tags: string
  save_path: string
  content_path?: string
  amount_left?: number
  added_on?: number
  completion_on?: number
  job_id?: number
  feed_id?: number
  library_id?: number
  job_status?: DownloadStatus
  scan_task_id?: number
}

export interface DownloadsOverview {
  qb_configured: boolean
  qb_error: string
  torrents: LiveTorrent[]
  jobs: DownloadJob[]
  total_jobs: number
}

export function imageUrl(path: string, size: 'thumb' | 'medium' | 'orig' = 'thumb'): string {
  if (!path) return ''
  return `/api/v1/images/${path}?size=${size}`
}

export function tmdbPreviewUrl(tmdbPath?: string): string {
  if (!tmdbPath) return ''
  const tok = getToken()
  return `/api/v1/admin/tmdb/preview-image?path=${encodeURIComponent(tmdbPath)}&access_token=${encodeURIComponent(tok)}`
}

export function metatubePreviewUrl(pid: string, rawUrl?: string): string {
  if (!rawUrl) return ''
  const tok = getToken()
  return `/api/v1/admin/metatube/preview-image?pid=${encodeURIComponent(pid)}&url=${encodeURIComponent(rawUrl)}&access_token=${encodeURIComponent(tok)}`
}

export const api = {
  authStatus: () => request<{ needs_setup: boolean }>('/api/v1/auth/status'),
  setup: (username: string, password: string) =>
    request<{ access_token: string; user: User }>('/api/v1/auth/setup', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  login: (username: string, password: string) =>
    request<{ access_token: string; user: User }>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  me: () => request<{ user: User; allowed_library_ids: number[] }>('/api/v1/auth/me'),

  browseFS: (path = '', showHidden = false) => {
    const params = new URLSearchParams()
    if (path) params.set('path', path)
    if (showHidden) params.set('show_hidden', '1')
    return request<BrowseFSResponse>(`/api/v1/admin/fs/browse?${params.toString()}`)
  },
  browseMount: (mountId: number, relPath = '', showHidden = false) => {
    const params = new URLSearchParams()
    if (relPath) params.set('rel_path', relPath)
    if (showHidden) params.set('show_hidden', '1')
    return request<BrowseMountResponse>(`/api/v1/admin/mounts/${mountId}/browse?${params.toString()}`)
  },

  listMounts: () => request<StorageMount[]>('/api/v1/admin/mounts'),
  createMount: (m: Partial<StorageMount>) =>
    request<StorageMount>('/api/v1/admin/mounts', { method: 'POST', body: JSON.stringify(m) }),
  deleteMount: (id: number) =>
    request<{ deleted: boolean }>(`/api/v1/admin/mounts/${id}`, { method: 'DELETE' }),

  listLibraries: () => request<Library[]>('/api/v1/admin/libraries'),
  createLibrary: (l: Partial<Library>) =>
    request<Library>('/api/v1/admin/libraries', { method: 'POST', body: JSON.stringify(l) }),
  updateLibrary: (id: number, l: Partial<Library>) =>
    request<Library>(`/api/v1/admin/libraries/${id}`, { method: 'PUT', body: JSON.stringify(l) }),
  deleteLibrary: (id: number) =>
    request<{ deleted: boolean }>(`/api/v1/admin/libraries/${id}`, { method: 'DELETE' }),
  scanLibrary: (id: number, force = false) =>
    request<ScanTask>(`/api/v1/admin/libraries/${id}/scan${force ? '?force=true' : ''}`, { method: 'POST' }),

  listUnmatched: (limit = 20, offset = 0) =>
    request<{ items: MediaItem[]; total: number }>(`/api/v1/admin/unmatched?limit=${limit}&offset=${offset}`),
  listItems: (q = '', libraryId = 0, limit = 20, offset = 0, matchStatus = '') => {
    const params = new URLSearchParams()
    if (q) params.set('q', q)
    if (libraryId > 0) params.set('library_id', String(libraryId))
    if (matchStatus) params.set('match_status', matchStatus)
    params.set('limit', String(limit))
    params.set('offset', String(offset))
    return request<{ items: MediaItem[]; total: number }>(`/api/v1/items?${params.toString()}`)
  },
  getItemDetail: (id: number) => request<ItemDetail>(`/api/v1/items/${id}`),
  listPersons: (q = '', limit = 24, offset = 0) => {
    const params = new URLSearchParams()
    if (q) params.set('q', q)
    params.set('limit', String(limit))
    params.set('offset', String(offset))
    return request<{ items: Person[]; total: number }>(`/api/v1/persons?${params.toString()}`)
  },
  getPersonDetail: (id: number) => request<{ person: Person; items: MediaItem[] }>(`/api/v1/persons/${id}`),
  refreshPerson: (id: number) => request<Person>(`/api/v1/admin/persons/${id}/refresh`, { method: 'POST' }),
  searchTMDB: (type: string, q: string, year = 0, includeAdult?: boolean) => {
    const params = new URLSearchParams({ type, q })
    if (year > 0) params.set('year', String(year))
    if (typeof includeAdult === 'boolean') params.set('include_adult', String(includeAdult))
    return request<TMDBSearchResult[]>(`/api/v1/admin/tmdb/search?${params.toString()}`)
  },
  searchMetaTube: (q: string) =>
    request<MetaTubeSearchResult[]>(`/api/v1/admin/metatube/search?q=${encodeURIComponent(q)}`),
  reidentifyItem: (id: number, target: number | { tmdb_id?: number; metatube_id?: string }) => {
    const payload = typeof target === 'number' ? { tmdb_id: target } : target
    return request<MediaItem>(`/api/v1/admin/items/${id}/reidentify`, {
      method: 'POST',
      body: JSON.stringify(payload),
    })
  },
  markItemLocal: (id: number) =>
    request<MediaItem>(`/api/v1/admin/items/${id}/mark-local`, {
      method: 'POST',
    }),
  uploadItemPoster: async (id: number, file: File): Promise<MediaItem> => {
    const fd = new FormData()
    fd.append('file', file)
    const tok = getToken()
    const resp = await fetch(`/api/v1/admin/items/${id}/poster`, {
      method: 'POST',
      headers: tok ? { Authorization: `Bearer ${tok}` } : {},
      body: fd,
    })
    const data = await resp.json()
    if (!resp.ok) throw new Error(data?.error || `请求失败（HTTP ${resp.status}）`)
    return data as MediaItem
  },
  updateItem: (id: number, payload: Partial<MediaItem>) =>
    request<MediaItem>(`/api/v1/admin/items/${id}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),

  listRoles: () => request<Role[]>('/api/v1/admin/roles'),
  createRole: (payload: { name: string; description: string; is_admin: boolean; all_libraries: boolean; library_ids: number[] }) =>
    request<Role>('/api/v1/admin/roles', { method: 'POST', body: JSON.stringify(payload) }),
  updateRole: (id: number, payload: { name: string; description: string; is_admin: boolean; all_libraries: boolean; library_ids: number[] }) =>
    request<Role>(`/api/v1/admin/roles/${id}`, { method: 'PUT', body: JSON.stringify(payload) }),
  deleteRole: (id: number) =>
    request<{ deleted: boolean }>(`/api/v1/admin/roles/${id}`, { method: 'DELETE' }),

  listUsers: () => request<User[]>('/api/v1/admin/users'),
  createUser: (payload: { username: string; password: string; role_ids: number[] }) =>
    request<User>('/api/v1/admin/users', { method: 'POST', body: JSON.stringify(payload) }),
  updateUser: (id: number, payload: { is_active: boolean; password?: string; role_ids?: number[]; has_roles?: boolean }) =>
    request<User>(`/api/v1/admin/users/${id}`, { method: 'PUT', body: JSON.stringify(payload) }),
  setUserRoles: (id: number, role_ids: number[]) =>
    request<User>(`/api/v1/admin/users/${id}/roles`, {
      method: 'PUT',
      body: JSON.stringify({ role_ids }),
    }),

  getSettings: () => request<Record<string, string>>('/api/v1/admin/settings'),
  updateSettings: (kv: Record<string, string>) =>
    request<Record<string, string>>('/api/v1/admin/settings', {
      method: 'PUT',
      body: JSON.stringify(kv),
    }),
  testTMDB: () => request<{ ok: boolean; results: number }>('/api/v1/admin/settings/test-tmdb', { method: 'POST' }),
  testMetaTube: (q = 'SONE-979') =>
    request<{
      ok: boolean
      query: string
      results: number
      providers_total: number
      hit_providers: number
      error_providers: number
      providers: Array<{ provider: string; status: string; hits: number; duration_ms: number; error?: string }>
    }>(`/api/v1/admin/settings/test-metatube?q=${encodeURIComponent(q)}`, { method: 'POST' }),

  listTasks: () => request<ScanTask[]>('/api/v1/admin/tasks'),
  listTaskLogs: (
    taskId: number,
    params: { action?: string; level?: string; q?: string; limit?: number; offset?: number } = {},
  ) => {
    const qs = new URLSearchParams()
    if (params.action) qs.set('action', params.action)
    if (params.level) qs.set('level', params.level)
    if (params.q) qs.set('q', params.q)
    if (params.limit) qs.set('limit', String(params.limit))
    if (params.offset) qs.set('offset', String(params.offset))
    return request<ScanTaskLogsResponse>(`/api/v1/admin/tasks/${taskId}/logs?${qs.toString()}`)
  },
  systemStats: () =>
    request<{
      system: SystemStats
      media: MediaOverviewStats
      traffic?: TrafficStats
      active_streams?: ActiveStream[]
    }>('/api/v1/admin/system/stats'),
  traffic: () => request<{ traffic: TrafficStats; active_streams: ActiveStream[] }>('/api/v1/admin/traffic'),
  listAuditLogs: (params: { category?: string; status?: string; q?: string; limit?: number; offset?: number } = {}) => {
    const qs = new URLSearchParams()
    if (params.category) qs.set('category', params.category)
    if (params.status) qs.set('status', params.status)
    if (params.q) qs.set('q', params.q)
    if (params.limit) qs.set('limit', String(params.limit))
    if (params.offset) qs.set('offset', String(params.offset))
    return request<{ items: AuditLog[]; total: number }>(`/api/v1/admin/audit-logs?${qs.toString()}`)
  },
  purgeAuditLogs: (retain_days = 30) =>
    request<{ deleted: number; retain_days: number }>(`/api/v1/admin/audit-logs?retain_days=${retain_days}`, {
      method: 'DELETE',
    }),
  listMetaTubeLogs: (params: { level?: string; limit?: number } = {}) => {
    const qs = new URLSearchParams()
    if (params.level) qs.set('level', params.level)
    if (params.limit) qs.set('limit', String(params.limit))
    return request<{
      enabled: boolean
      proxy: string
      providers: string[]
      items: Array<{
        id: number
        time: string
        level: 'info' | 'warn' | 'error'
        action: string
        target: string
        provider: string
        duration_ms: number
        message: string
      }>
    }>(`/api/v1/admin/metatube/logs?${qs.toString()}`)
  },
  clearMetaTubeLogs: () =>
    request<{ cleared: boolean }>('/api/v1/admin/metatube/logs', { method: 'DELETE' }),

  testQB: () => request<{ ok: boolean; version: string; categories: string[] }>('/api/v1/admin/settings/test-qb', { method: 'POST' }),
  listRSSFeeds: () => request<RSSFeed[]>('/api/v1/admin/rss/feeds'),
  createRSSFeed: (payload: Partial<RSSFeed>) =>
    request<RSSFeed>('/api/v1/admin/rss/feeds', { method: 'POST', body: JSON.stringify(payload) }),
  updateRSSFeed: (id: number, payload: Partial<RSSFeed>) =>
    request<RSSFeed>(`/api/v1/admin/rss/feeds/${id}`, { method: 'PUT', body: JSON.stringify(payload) }),
  deleteRSSFeed: (id: number) =>
    request<{ deleted: boolean }>(`/api/v1/admin/rss/feeds/${id}`, { method: 'DELETE' }),
  pollRSSFeed: (id: number) =>
    request<{ feed_id: number; fetched: number; queued: number; skipped: number; failed: number }>(
      `/api/v1/admin/rss/feeds/${id}/poll`,
      { method: 'POST' },
    ),

  getDownloadsOverview: (params: { feed_id?: number; status?: string; limit?: number; offset?: number } = {}) => {
    const qs = new URLSearchParams()
    if (params.feed_id) qs.set('feed_id', String(params.feed_id))
    if (params.status) qs.set('status', params.status)
    if (params.limit) qs.set('limit', String(params.limit))
    if (params.offset) qs.set('offset', String(params.offset))
    const q = qs.toString()
    return request<DownloadsOverview>(`/api/v1/admin/downloads/overview${q ? `?${q}` : ''}`)
  },
  syncDownloads: () => request<DownloadsOverview>('/api/v1/admin/downloads/sync', { method: 'POST' }),
  addManualDownload: async (payload: {
    url?: string
    title?: string
    file?: File | null
    library_id?: number
    category?: string
    save_path?: string
    tags?: string
    paused?: boolean
  }): Promise<DownloadJob> => {
    if (payload.file) {
      const fd = new FormData()
      fd.append('file', payload.file)
      if (payload.title) fd.append('title', payload.title)
      if (payload.library_id) fd.append('library_id', String(payload.library_id))
      if (payload.category) fd.append('category', payload.category)
      if (payload.save_path) fd.append('save_path', payload.save_path)
      if (payload.tags) fd.append('tags', payload.tags)
      if (payload.paused) fd.append('paused', 'true')
      const tok = getToken()
      const resp = await fetch('/api/v1/admin/downloads/add', {
        method: 'POST',
        headers: tok ? { Authorization: `Bearer ${tok}` } : {},
        body: fd,
      })
      const data = await resp.json()
      if (!resp.ok) throw new Error(data?.error || `请求失败（HTTP ${resp.status}）`)
      return data as DownloadJob
    }
    return request<DownloadJob>('/api/v1/admin/downloads/add', {
      method: 'POST',
      body: JSON.stringify({
        url: payload.url || '',
        title: payload.title || '',
        library_id: payload.library_id,
        category: payload.category || '',
        save_path: payload.save_path || '',
        tags: payload.tags || '',
        paused: Boolean(payload.paused),
      }),
    })
  },
  pauseTorrents: (hashes: string[]) =>
    request<{ ok: boolean }>('/api/v1/admin/downloads/torrents/pause', { method: 'POST', body: JSON.stringify({ hashes }) }),
  resumeTorrents: (hashes: string[]) =>
    request<{ ok: boolean }>('/api/v1/admin/downloads/torrents/resume', { method: 'POST', body: JSON.stringify({ hashes }) }),
  deleteTorrents: (hashes: string[], deleteFiles = false) =>
    request<{ ok: boolean }>('/api/v1/admin/downloads/torrents/delete', {
      method: 'POST',
      body: JSON.stringify({ hashes, delete_files: deleteFiles }),
    }),
  scanDownloadJob: (id: number) => request<ScanTask>(`/api/v1/admin/downloads/jobs/${id}/scan`, { method: 'POST' }),
  deleteDownloadJob: (id: number) => request<{ deleted: boolean }>(`/api/v1/admin/downloads/jobs/${id}`, { method: 'DELETE' }),
}
