<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  Refresh,
  Plus,
  VideoPlay,
  VideoPause,
  Delete,
  Edit,
  Upload,
  Check,
  Connection,
  Download,
  UploadFilled,
  Tickets,
  Finished,
} from '@element-plus/icons-vue'
import {
  api,
  type DownloadJob,
  type DownloadStatus,
  type DownloadsOverview,
  type Library,
  type LiveTorrent,
  type RSSFeed,
} from '../api/client'

const activeTab = ref<'live' | 'seeding' | 'feeds' | 'jobs' | 'config'>('live')
const loading = ref(false)
const syncing = ref(false)
const autoRefresh = ref(true)
const seedingQuery = ref('')
let refreshTimer: number | undefined

const libraries = ref<Library[]>([])
const feeds = ref<RSSFeed[]>([])
const overview = ref<DownloadsOverview>({
  qb_configured: false,
  qb_error: '',
  torrents: [],
  jobs: [],
  total_jobs: 0,
})
const jobStatusFilter = ref<string>('')
const pollingFeedID = ref<number | null>(null)

// qBittorrent connection config (lives inside DownloadsView, separated from scraping settings)
const qbForm = ref({
  qb_enabled: false,
  qb_url: '',
  qb_auth_mode: 'api_key' as 'api_key' | 'password',
  qb_api_key: '',
  qb_username: '',
  qb_password: '',
  qb_default_save_path: '',
  qb_poll_interval_sec: '10',
})
const qbKeyConfigured = ref(false)
const qbKeyHint = ref('')
const editingQBKey = ref(true)
const qbPassConfigured = ref(false)
const qbPassHint = ref('')
const editingQBPass = ref(true)
const savingQB = ref(false)
const testingQB = ref(false)
const qbTestResult = ref<{ version: string; categories: string[] } | null>(null)

const libNameMap = computed(() => {
  const m = new Map<number, string>()
  for (const l of libraries.value) m.set(l.id, l.name)
  return m
})

const feedNameMap = computed(() => {
  const m = new Map<number, string>()
  for (const f of feeds.value) m.set(f.id, f.name)
  return m
})

const seedingStates = new Set([
  'uploading',
  'stalledUP',
  'queuedUP',
  'pausedUP',
  'stoppedUP',
  'forcedUP',
  'checkingUP',
])

function isSeedingTorrent(t: LiveTorrent): boolean {
  if (!seedingStates.has(t.state)) return false
  return (t.progress || 0) >= 0.9999 || t.amount_left === 0 || (t.completion_on || 0) > 0
}

const downloadingTorrents = computed(() => {
  return overview.value.torrents
    .filter((t) => !isSeedingTorrent(t))
    .sort((a, b) => (b.dlspeed || 0) - (a.dlspeed || 0) || (b.added_on || 0) - (a.added_on || 0))
})

const seedingTorrents = computed(() => {
  const q = seedingQuery.value.trim().toLowerCase()
  return overview.value.torrents
    .filter((t) => {
      if (!isSeedingTorrent(t)) return false
      if (!q) return true
      return (
        t.name.toLowerCase().includes(q) ||
        (t.category || '').toLowerCase().includes(q) ||
        (t.tags || '').toLowerCase().includes(q)
      )
    })
    .sort(
      (a, b) =>
        (b.upspeed || 0) - (a.upspeed || 0) ||
        (b.completion_on || b.added_on || 0) - (a.completion_on || a.added_on || 0),
    )
})

const totalSeedingCount = computed(() => overview.value.torrents.filter(isSeedingTorrent).length)

const dlStats = computed(() => {
  const torrents = overview.value.torrents
  let activeDl = 0
  let completed = 0
  let totalDlSpeed = 0
  let totalUpSpeed = 0
  for (const t of torrents) {
    totalDlSpeed += t.dlspeed || 0
    totalUpSpeed += t.upspeed || 0
    if (isSeedingTorrent(t)) {
      completed++
    } else if (t.state === 'downloading' || t.state === 'forcedDL' || t.state === 'metaDL' || t.state === 'moving') {
      activeDl++
    }
  }
  const enabledFeeds = feeds.value.filter((f) => f.enabled).length
  const scannedJobs = overview.value.jobs.filter((j) => j.status === 'scanned').length
  return {
    activeDl,
    queuedCount: downloadingTorrents.value.length,
    completed,
    totalDlSpeed,
    totalUpSpeed,
    enabledFeeds,
    totalFeeds: feeds.value.length,
    scannedJobs,
    totalJobs: overview.value.total_jobs,
  }
})

// Feed dialog
const feedDialogVisible = ref(false)
const savingFeed = ref(false)
const editingFeedID = ref<number | null>(null)
const feedForm = ref({
  name: '',
  url: '',
  enabled: true,
  library_id: undefined as number | undefined,
  qb_category: '',
  qb_save_path: '',
  qb_tags: 'qingzhou',
  qb_paused: false,
  include_keywords: '',
  exclude_keywords: '',
  proxy_url: '',
  user_agent: '',
  poll_interval_min: 5,
  skip_initial: false,
})

// Manual add dialog
const addDialogVisible = ref(false)
const addingManual = ref(false)
const manualFile = ref<File | null>(null)
const manualForm = ref({
  title: '',
  url: '',
  library_id: undefined as number | undefined,
  category: '',
  save_path: '',
  tags: 'qingzhou',
  paused: false,
})

function applyQBSettings(s: Record<string, string>) {
  qbKeyConfigured.value = s.qb_api_key_configured === 'true'
  qbKeyHint.value = s.qb_api_key_hint || ''
  editingQBKey.value = !qbKeyConfigured.value
  qbPassConfigured.value = s.qb_password_configured === 'true'
  qbPassHint.value = s.qb_password_hint || ''
  editingQBPass.value = !qbPassConfigured.value
  qbForm.value = {
    qb_enabled: s.qb_enabled === 'true',
    qb_url: s.qb_url || '',
    qb_auth_mode: s.qb_auth_mode === 'password' ? 'password' : 'api_key',
    qb_api_key: '',
    qb_username: s.qb_username || '',
    qb_password: '',
    qb_default_save_path: s.qb_default_save_path || '',
    qb_poll_interval_sec: s.qb_poll_interval_sec || '10',
  }
}

async function saveQBConfig() {
  savingQB.value = true
  try {
    const payload: Record<string, string> = {
      qb_enabled: qbForm.value.qb_enabled ? 'true' : 'false',
      qb_url: qbForm.value.qb_url.trim(),
      qb_auth_mode: qbForm.value.qb_auth_mode,
      qb_username: qbForm.value.qb_username.trim(),
      qb_default_save_path: qbForm.value.qb_default_save_path.trim(),
      qb_poll_interval_sec: String(qbForm.value.qb_poll_interval_sec || '10').trim(),
    }
    if (qbForm.value.qb_api_key.trim()) {
      payload.qb_api_key = qbForm.value.qb_api_key.trim()
    }
    if (qbForm.value.qb_password) {
      payload.qb_password = qbForm.value.qb_password
    }
    const res = await api.updateSettings(payload)
    applyQBSettings(res)
    ElMessage.success('qBittorrent 配置已保存并热加载')
    await loadAll(true)
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    savingQB.value = false
  }
}

async function clearQBAPIKey() {
  savingQB.value = true
  try {
    const res = await api.updateSettings({ clear_qb_api_key: 'true' })
    applyQBSettings(res)
    ElMessage.success('已清除保存的 qBittorrent API Key')
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    savingQB.value = false
  }
}

async function clearQBPassword() {
  savingQB.value = true
  try {
    const res = await api.updateSettings({ clear_qb_password: 'true' })
    applyQBSettings(res)
    ElMessage.success('已清除保存的 qBittorrent 密码')
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    savingQB.value = false
  }
}

async function testQBConnection() {
  testingQB.value = true
  qbTestResult.value = null
  try {
    const res = await api.testQB()
    qbTestResult.value = { version: res.version, categories: res.categories || [] }
    ElMessage.success(`qBittorrent 连通成功！版本 ${res.version}`)
  } catch (e: any) {
    ElMessage.error(`qBittorrent 测试失败：${e.message}`)
  } finally {
    testingQB.value = false
  }
}

async function loadAll(silent = false) {
  if (!silent) loading.value = true
  try {
    const [libs, feedList, ov] = await Promise.all([
      api.listLibraries(),
      api.listRSSFeeds(),
      api.getDownloadsOverview({ status: jobStatusFilter.value || undefined, limit: 100 }),
    ])
    libraries.value = libs
    feeds.value = feedList
    overview.value = ov
  } catch (e: any) {
    if (!silent) ElMessage.error(e.message)
  } finally {
    loading.value = false
  }
}

async function syncNow() {
  syncing.value = true
  try {
    overview.value = await api.syncDownloads()
    ElMessage.success('已同步 qBittorrent 最新状态')
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    syncing.value = false
  }
}

function startTimer() {
  stopTimer()
  refreshTimer = window.setInterval(() => {
    if (
      autoRefresh.value &&
      (activeTab.value === 'live' || activeTab.value === 'seeding' || activeTab.value === 'jobs')
    ) {
      void loadAll(true)
    }
  }, 5000)
}

function stopTimer() {
  if (refreshTimer !== undefined) {
    clearInterval(refreshTimer)
    refreshTimer = undefined
  }
}

onMounted(async () => {
  await Promise.all([
    loadAll(),
    api.getSettings().then(applyQBSettings).catch(() => undefined),
  ])
  startTimer()
})

onUnmounted(() => {
  stopTimer()
})

function openCreateFeed() {
  editingFeedID.value = null
  feedForm.value = {
    name: '',
    url: '',
    enabled: true,
    library_id: libraries.value[0]?.id,
    qb_category: '',
    qb_save_path: '',
    qb_tags: 'qingzhou',
    qb_paused: false,
    include_keywords: '',
    exclude_keywords: '',
    proxy_url: '',
    user_agent: '',
    poll_interval_min: 5,
    skip_initial: false,
  }
  feedDialogVisible.value = true
}

function openEditFeed(f: RSSFeed) {
  editingFeedID.value = f.id
  feedForm.value = {
    name: f.name,
    url: f.url,
    enabled: f.enabled,
    library_id: f.library_id,
    qb_category: f.qb_category,
    qb_save_path: f.qb_save_path,
    qb_tags: f.qb_tags,
    qb_paused: f.qb_paused,
    include_keywords: f.include_keywords,
    exclude_keywords: f.exclude_keywords,
    proxy_url: f.proxy_url,
    user_agent: f.user_agent,
    poll_interval_min: f.poll_interval_min || 5,
    skip_initial: f.skip_initial,
  }
  feedDialogVisible.value = true
}

async function saveFeed() {
  savingFeed.value = true
  try {
    if (editingFeedID.value) {
      await api.updateRSSFeed(editingFeedID.value, feedForm.value)
      ElMessage.success('RSS 订阅已更新')
    } else {
      await api.createRSSFeed(feedForm.value)
      ElMessage.success('RSS 订阅已创建，可点击「立即拉取」测试推种')
    }
    feedDialogVisible.value = false
    await loadAll(true)
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    savingFeed.value = false
  }
}

async function toggleFeedEnabled(f: RSSFeed, val: boolean) {
  try {
    await api.updateRSSFeed(f.id, { ...f, enabled: val })
    f.enabled = val
    ElMessage.success(val ? '已启用该 RSS 订阅' : '已暂停该 RSS 订阅')
  } catch (e: any) {
    ElMessage.error(e.message)
  }
}

async function pollFeedNow(f: RSSFeed) {
  pollingFeedID.value = f.id
  try {
    const res = await api.pollRSSFeed(f.id)
    ElMessage.success(
      `「${f.name}」同步完成：读取 ${res.fetched} 条，新增推送 ${res.queued}，跳过 ${res.skipped}，失败 ${res.failed}`,
    )
    await loadAll(true)
  } catch (e: any) {
    ElMessage.error(`拉取失败：${e.message}`)
    await loadAll(true)
  } finally {
    pollingFeedID.value = null
  }
}

async function removeFeed(f: RSSFeed) {
  await ElMessageBox.confirm(`确认删除 RSS 订阅「${f.name}」吗？（不会删除已推入 qBittorrent 的任务）`, '删除订阅', {
    type: 'warning',
  })
  await api.deleteRSSFeed(f.id)
  ElMessage.success('订阅已删除')
  await loadAll(true)
}

function openManualAdd() {
  manualFile.value = null
  manualForm.value = {
    title: '',
    url: '',
    library_id: libraries.value[0]?.id,
    category: '',
    save_path: '',
    tags: 'qingzhou',
    paused: false,
  }
  addDialogVisible.value = true
}

function onTorrentFileSelected(ev: Event) {
  const input = ev.target as HTMLInputElement
  manualFile.value = input.files?.[0] || null
  if (manualFile.value && !manualForm.value.title) {
    manualForm.value.title = manualFile.value.name.replace(/\.torrent$/i, '')
  }
}

async function submitManualDownload() {
  addingManual.value = true
  try {
    await api.addManualDownload({
      ...manualForm.value,
      file: manualFile.value,
    })
    ElMessage.success('已提交到 qBittorrent')
    addDialogVisible.value = false
    await loadAll(true)
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    addingManual.value = false
  }
}

async function pauseTorrent(t: LiveTorrent) {
  try {
    await api.pauseTorrents([t.hash])
    ElMessage.success('已暂停任务')
    await loadAll(true)
  } catch (e: any) {
    ElMessage.error(e.message)
  }
}

async function resumeTorrent(t: LiveTorrent) {
  try {
    await api.resumeTorrents([t.hash])
    ElMessage.success('已继续任务')
    await loadAll(true)
  } catch (e: any) {
    ElMessage.error(e.message)
  }
}

async function removeTorrent(t: LiveTorrent) {
  try {
    const res = await ElMessageBox.confirm(
      `确认从 qBittorrent 移除「${t.name}」吗？\n选择「同时删文件」将删除磁盘数据（PT 保种请谨慎）。`,
      '移除下载任务',
      {
        distinguishCancelAndClose: true,
        confirmButtonText: '仅移除记录（保留文件）',
        cancelButtonText: '同时删文件',
        type: 'warning',
      },
    )
    if (res === 'confirm') {
      await api.deleteTorrents([t.hash], false)
      ElMessage.success('已从 qBittorrent 移除（保留文件）')
      await loadAll(true)
    }
  } catch (action: any) {
    if (action === 'cancel') {
      await api.deleteTorrents([t.hash], true)
      ElMessage.success('已从 qBittorrent 移除并删除文件')
      await loadAll(true)
    }
  }
}

async function triggerJobScan(jobId: number) {
  try {
    const task = await api.scanDownloadJob(jobId)
    ElMessage.success(`已触发入库扫描任务 #${task.id}`)
    await loadAll(true)
  } catch (e: any) {
    ElMessage.error(e.message)
  }
}

async function removeJob(j: DownloadJob) {
  await api.deleteDownloadJob(j.id)
  ElMessage.success('已删除历史记录')
  await loadAll(true)
}

function formatBytes(n?: number): string {
  if (!n || n <= 0) return '-'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = n
  let idx = 0
  while (v >= 1024 && idx < units.length - 1) {
    v /= 1024
    idx++
  }
  return `${v.toFixed(v >= 100 || idx === 0 ? 0 : 2)} ${units[idx]}`
}

function formatSpeed(n?: number): string {
  if (!n || n <= 0) return '0 B/s'
  return `${formatBytes(n)}/s`
}

function formatETA(sec?: number): string {
  if (!sec || sec < 0 || sec >= 8640000) return '∞'
  const h = Math.floor(sec / 3600)
  const m = Math.floor((sec % 3600) / 60)
  const s = sec % 60
  if (h > 0) return `${h}h ${m}m`
  if (m > 0) return `${m}m ${s}s`
  return `${s}s`
}

function formatTime(raw?: string): string {
  if (!raw) return '-'
  const d = new Date(raw)
  return Number.isNaN(d.getTime()) ? raw : d.toLocaleString('zh-CN', { hour12: false })
}

function qbStateMeta(state: string): { label: string; type: 'success' | 'warning' | 'danger' | 'info' | 'primary' } {
  switch (state) {
    case 'downloading':
    case 'forcedDL':
      return { label: '下载中', type: 'primary' }
    case 'stalledDL':
    case 'queuedDL':
    case 'metaDL':
    case 'checkingDL':
    case 'allocating':
      return { label: state === 'metaDL' ? '解析元数据' : '等待/做种准备', type: 'info' }
    case 'pausedDL':
    case 'stoppedDL':
      return { label: '已暂停', type: 'warning' }
    case 'uploading':
    case 'stalledUP':
    case 'queuedUP':
    case 'forcedUP':
    case 'pausedUP':
    case 'stoppedUP':
    case 'checkingUP':
      return { label: '做种/已完成', type: 'success' }
    case 'moving':
      return { label: '移动文件中', type: 'info' }
    case 'error':
    case 'missingFiles':
      return { label: `异常(${state})`, type: 'danger' }
    default:
      return { label: state || '-', type: 'info' }
  }
}

function jobStatusMeta(status?: DownloadStatus): { label: string; type: 'success' | 'warning' | 'danger' | 'info' | 'primary' } {
  switch (status) {
    case 'queued':
      return { label: '已推种排队', type: 'info' }
    case 'downloading':
      return { label: '下载中', type: 'primary' }
    case 'completed':
      return { label: '下载完成待扫库', type: 'warning' }
    case 'scanned':
      return { label: '已触发入库', type: 'success' }
    case 'skipped':
      return { label: '已跳过', type: 'info' }
    case 'failed':
      return { label: '推送失败', type: 'danger' }
    default:
      return { label: status || '-', type: 'info' }
  }
}

function isPausedState(state: string): boolean {
  return state === 'pausedDL' || state === 'stoppedDL' || state === 'pausedUP' || state === 'stoppedUP'
}
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h2>PT RSS 订阅与 qBittorrent 联动</h2>
        <p>监听 PT 收藏夹 RSS 自动推送 qBittorrent 下载，实时监控进度并在完成后自动触发媒体库扫库</p>
      </div>
      <div class="page-head-actions">
        <span
          class="status-pill"
          :class="!overview.qb_configured ? 'status-pill--warn' : overview.qb_error ? 'status-pill--err' : 'status-pill--ok'"
          style="cursor: pointer;"
          @click="activeTab = 'config'"
        >
          <span class="status-dot" />
          {{ !overview.qb_configured ? '未配置 qBittorrent' : overview.qb_error ? 'qBittorrent 异常' : 'qBittorrent 已连接' }}
        </span>
        <el-switch v-model="autoRefresh" active-text="5s 自动刷新" />
        <el-button size="small" :loading="syncing" :icon="Refresh" @click="syncNow">同步状态</el-button>
        <el-button size="small" type="primary" :icon="Plus" @click="openManualAdd">推送磁力 / 种子</el-button>
      </div>
    </div>

    <!-- Top 4 KPI Cards (matching DashboardView) -->
    <el-row :gutter="16" style="margin-bottom: 18px;">
      <el-col :xs="24" :sm="12" :lg="6" style="margin-bottom: 12px;">
        <el-card class="kpi-card kpi-card--clickable" style="--kpi-accent: #0a84ff;" @click="activeTab = 'live'">
          <div style="display: flex; justify-content: space-between; align-items: center;">
            <span class="kpi-label">下载队列</span>
            <span class="kpi-icon-pill">
              <el-icon color="#0a84ff"><Download /></el-icon>
            </span>
          </div>
          <div class="kpi-value">
            {{ dlStats.queuedCount }}
            <span class="muted" style="font-size: 13px; font-weight: 400;">任务 · 活跃 {{ dlStats.activeDl }}</span>
          </div>
          <div class="muted tabular">下行速率：↓ {{ formatSpeed(dlStats.totalDlSpeed) }}</div>
        </el-card>
      </el-col>

      <el-col :xs="24" :sm="12" :lg="6" style="margin-bottom: 12px;">
        <el-card class="kpi-card kpi-card--clickable" style="--kpi-accent: #30d158;" @click="activeTab = 'seeding'">
          <div style="display: flex; justify-content: space-between; align-items: center;">
            <span class="kpi-label">PT 保种 / 已完成</span>
            <span class="kpi-icon-pill" style="background: rgba(48, 209, 88, 0.14); border-color: rgba(48, 209, 88, 0.25);">
              <el-icon color="#30d158"><UploadFilled /></el-icon>
            </span>
          </div>
          <div class="kpi-value">{{ dlStats.completed }}</div>
          <div class="muted tabular">上行速率：↑ {{ formatSpeed(dlStats.totalUpSpeed) }}</div>
        </el-card>
      </el-col>

      <el-col :xs="24" :sm="12" :lg="6" style="margin-bottom: 12px;">
        <el-card class="kpi-card kpi-card--clickable" style="--kpi-accent: #bf5af2;" @click="activeTab = 'feeds'">
          <div style="display: flex; justify-content: space-between; align-items: center;">
            <span class="kpi-label">PT RSS 订阅</span>
            <span class="kpi-icon-pill" style="background: rgba(191, 90, 242, 0.14); border-color: rgba(191, 90, 242, 0.25);">
              <el-icon color="#bf5af2"><Tickets /></el-icon>
            </span>
          </div>
          <div class="kpi-value">
            {{ dlStats.enabledFeeds }}
            <span class="muted" style="font-size: 13px; font-weight: 400;">/ {{ dlStats.totalFeeds }} 已启用</span>
          </div>
          <div class="muted">命中收藏自动推种下载</div>
        </el-card>
      </el-col>

      <el-col :xs="24" :sm="12" :lg="6" style="margin-bottom: 12px;">
        <el-card class="kpi-card kpi-card--clickable" style="--kpi-accent: #ff9f0a;" @click="activeTab = 'jobs'">
          <div style="display: flex; justify-content: space-between; align-items: center;">
            <span class="kpi-label">自动入库统计</span>
            <span class="kpi-icon-pill" style="background: rgba(255, 159, 10, 0.14); border-color: rgba(255, 159, 10, 0.28);">
              <el-icon color="#ff9f0a"><Finished /></el-icon>
            </span>
          </div>
          <div class="kpi-value">
            {{ dlStats.scannedJobs }}
            <span class="muted" style="font-size: 13px; font-weight: 400;">/ {{ dlStats.totalJobs }} 记录</span>
          </div>
          <div class="muted">下载完成后自动触发扫库</div>
        </el-card>
      </el-col>
    </el-row>

    <el-alert
      v-if="!overview.qb_configured"
      type="warning"
      show-icon
      :closable="false"
      style="margin-bottom: 16px; border-radius: 10px;"
    >
      <template #title>
        尚未启用或配置 qBittorrent 连接，请切换到
        <el-link type="primary" @click="activeTab = 'config'">下载器配置</el-link>
        标签页填写 WebUI 地址与 API Key（或账号密码）。
      </template>
    </el-alert>

    <el-alert
      v-else-if="overview.qb_error"
      type="error"
      show-icon
      :closable="false"
      style="margin-bottom: 16px; border-radius: 10px;"
      :title="`连接 qBittorrent 失败：${overview.qb_error}`"
    />

    <el-card class="section-card">
      <el-tabs v-model="activeTab" @tab-change="loadAll(true)">
      <!-- Tab 1: Downloading Queue Only -->
      <el-tab-pane name="live" :label="`实时下载队列 (${downloadingTorrents.length})`">
        <el-table v-loading="loading" :data="downloadingTorrents" empty-text="当前没有正在下载的任务">
          <el-table-column label="名称" min-width="240">
            <template #default="{ row }">
              <div style="font-weight: 600; word-break: break-word;">{{ row.name }}</div>
              <div class="muted mono" style="font-size: 12px;">
                {{ row.hash.slice(0, 12) }} · {{ row.save_path || '-' }}
              </div>
            </template>
          </el-table-column>

          <el-table-column label="大小" width="105">
            <template #default="{ row }">{{ formatBytes(row.size) }}</template>
          </el-table-column>

          <el-table-column label="进度" width="180">
            <template #default="{ row }">
              <el-progress
                :percentage="Math.min(100, Math.round((row.progress || 0) * 100))"
                :stroke-width="6"
                :status="row.progress >= 0.9999 ? 'success' : undefined"
              />
            </template>
          </el-table-column>

          <el-table-column label="速率 / 剩余" width="155">
            <template #default="{ row }">
              <div style="font-size: 12px;">↓ {{ formatSpeed(row.dlspeed) }}</div>
              <div class="muted" style="font-size: 12px;">↑ {{ formatSpeed(row.upspeed) }} · ETA {{ formatETA(row.eta) }}</div>
            </template>
          </el-table-column>

          <el-table-column label="状态 / 入库联动" width="175">
            <template #default="{ row }">
              <div style="display: flex; flex-direction: column; gap: 4px; align-items: flex-start;">
                <el-tag size="small" :type="qbStateMeta(row.state).type">{{ qbStateMeta(row.state).label }}</el-tag>
                <el-tag v-if="row.job_status" size="small" effect="plain" :type="jobStatusMeta(row.job_status).type">
                  {{ jobStatusMeta(row.job_status).label }}
                  <span v-if="row.library_id && libNameMap.get(row.library_id)"> · {{ libNameMap.get(row.library_id) }}</span>
                </el-tag>
              </div>
            </template>
          </el-table-column>

          <el-table-column label="分类 / 标签" width="140">
            <template #default="{ row }">
              <div v-if="row.category" style="font-size: 12px;">分类: {{ row.category }}</div>
              <div v-if="row.tags" class="muted" style="font-size: 12px;">标签: {{ row.tags }}</div>
            </template>
          </el-table-column>

          <el-table-column label="操作" width="185" align="right" fixed="right">
            <template #default="{ row }">
              <div class="table-actions">
                <el-button
                  v-if="isPausedState(row.state)"
                  size="small"
                  text
                  bg
                  :icon="VideoPlay"
                  title="继续"
                  @click="resumeTorrent(row)"
                />
                <el-button
                  v-else
                  size="small"
                  text
                  bg
                  :icon="VideoPause"
                  title="暂停"
                  @click="pauseTorrent(row)"
                />
                <el-button
                  v-if="row.job_id && row.library_id"
                  size="small"
                  type="success"
                  text
                  bg
                  @click="triggerJobScan(row.job_id)"
                >
                  扫库
                </el-button>
                <el-button size="small" type="danger" text bg :icon="Delete" title="移除" @click="removeTorrent(row)" />
              </div>
            </template>
          </el-table-column>
        </el-table>
      </el-tab-pane>

      <!-- Tab 2: PT Seeding / Completed Torrents -->
      <el-tab-pane name="seeding" :label="`PT 保种 / 已完成 (${totalSeedingCount})`">
        <div class="sub-box" style="display: flex; justify-content: space-between; align-items: center; padding-bottom: 16px; flex-wrap: wrap; gap: 10px;">
          <el-input
            v-model="seedingQuery"
            placeholder="搜索保种名称、qB 分类或标签..."
            clearable
            style="max-width: 340px;"
          />
          <span class="muted" style="font-size: 12px;">
            仅展示已下载完成/做种中的任务，避免 PT 保种刷屏下载队列
          </span>
        </div>

        <el-table v-loading="loading" :data="seedingTorrents" empty-text="暂无做种或已完成任务">
          <el-table-column label="名称" min-width="260">
            <template #default="{ row }">
              <div style="font-weight: 600; word-break: break-word;">{{ row.name }}</div>
              <div class="muted mono" style="font-size: 12px;">
                {{ row.hash.slice(0, 12) }} · {{ row.save_path || '-' }}
              </div>
            </template>
          </el-table-column>

          <el-table-column label="大小" width="105">
            <template #default="{ row }">{{ formatBytes(row.size) }}</template>
          </el-table-column>

          <el-table-column label="上传速率" width="125">
            <template #default="{ row }">
              <span>↑ {{ formatSpeed(row.upspeed) }}</span>
            </template>
          </el-table-column>

          <el-table-column label="状态 / 入库联动" width="180">
            <template #default="{ row }">
              <div style="display: flex; flex-direction: column; gap: 4px; align-items: flex-start;">
                <el-tag size="small" :type="qbStateMeta(row.state).type">{{ qbStateMeta(row.state).label }}</el-tag>
                <el-tag v-if="row.job_status" size="small" effect="plain" :type="jobStatusMeta(row.job_status).type">
                  {{ jobStatusMeta(row.job_status).label }}
                  <span v-if="row.library_id && libNameMap.get(row.library_id)"> · {{ libNameMap.get(row.library_id) }}</span>
                </el-tag>
              </div>
            </template>
          </el-table-column>

          <el-table-column label="分类 / 标签" width="145">
            <template #default="{ row }">
              <div v-if="row.category" style="font-size: 12px;">分类: {{ row.category }}</div>
              <div v-if="row.tags" class="muted" style="font-size: 12px;">标签: {{ row.tags }}</div>
            </template>
          </el-table-column>

          <el-table-column label="操作" width="185" align="right" fixed="right">
            <template #default="{ row }">
              <div class="table-actions">
                <el-button
                  v-if="isPausedState(row.state)"
                  size="small"
                  text
                  bg
                  :icon="VideoPlay"
                  title="继续做种"
                  @click="resumeTorrent(row)"
                />
                <el-button
                  v-else
                  size="small"
                  text
                  bg
                  :icon="VideoPause"
                  title="暂停做种"
                  @click="pauseTorrent(row)"
                />
                <el-button
                  v-if="row.job_id && row.library_id"
                  size="small"
                  type="success"
                  text
                  bg
                  @click="triggerJobScan(row.job_id)"
                >
                  扫库
                </el-button>
                <el-button size="small" type="danger" text bg :icon="Delete" title="移除" @click="removeTorrent(row)" />
              </div>
            </template>
          </el-table-column>
        </el-table>
      </el-tab-pane>

      <!-- Tab 3: PT RSS Subscriptions -->
      <el-tab-pane name="feeds" :label="`PT RSS 订阅 (${feeds.length})`">
        <div class="sub-box" style="display: flex; justify-content: space-between; align-items: center; padding-bottom: 16px; flex-wrap: wrap; gap: 10px;">
          <span class="muted" style="font-size: 13px;">
            填入 PT 站的「收藏夹 RSS」链接后，只要你在站点点击收藏，服务端就会定时抓取并推给 qBittorrent 下载，下载完成自动扫库。
          </span>
          <el-button type="primary" size="small" :icon="Plus" @click="openCreateFeed">新增 RSS 订阅</el-button>
        </div>

        <el-table :data="feeds" empty-text="暂无 RSS 订阅，点击上方「新增 RSS 订阅」">
          <el-table-column label="启用" width="76">
            <template #default="{ row }">
              <el-switch :model-value="row.enabled" @change="(val: boolean) => toggleFeedEnabled(row, val)" />
            </template>
          </el-table-column>
          <el-table-column label="订阅名称" min-width="180">
            <template #default="{ row }">
              <div style="font-weight: 600;">{{ row.name }}</div>
              <div class="muted" style="font-size: 12px;">
                每 {{ row.poll_interval_min }} 分钟检查 ·
                {{ row.include_keywords ? `包含: ${row.include_keywords}` : '全量匹配（适合收藏夹 RSS）' }}
              </div>
            </template>
          </el-table-column>
          <el-table-column label="联动目标" min-width="230">
            <template #default="{ row }">
              <div style="font-size: 13px;">
                媒体库：<strong>{{ row.library_id ? libNameMap.get(row.library_id) || `#${row.library_id}` : '仅下载不自动扫库' }}</strong>
              </div>
              <div class="muted" style="font-size: 12px;">
                qB 分类：{{ row.qb_category || '(默认)' }} · 标签：{{ row.qb_tags || 'qingzhou' }}
              </div>
              <div class="muted mono" style="font-size: 12px; word-break: break-all;">
                目录：{{ row.qb_save_path || qbForm.qb_default_save_path || '(qB 默认)' }}
              </div>
            </template>
          </el-table-column>
          <el-table-column label="最近轮询状态" min-width="210">
            <template #default="{ row }">
              <div style="font-size: 12px;">{{ formatTime(row.last_polled_at) }}</div>
              <el-tag v-if="row.last_error" size="small" type="danger" style="margin-top: 4px; max-width: 100%; overflow: hidden; text-overflow: ellipsis;">
                {{ row.last_error }}
              </el-tag>
              <el-tag v-else-if="row.last_polled_at" size="small" type="success" style="margin-top: 4px;">正常</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="215" align="right" fixed="right">
            <template #default="{ row }">
              <div class="table-actions">
                <el-button
                  size="small"
                  type="primary"
                  text
                  bg
                  :loading="pollingFeedID === row.id"
                  @click="pollFeedNow(row)"
                >
                  立即拉取
                </el-button>
                <el-button size="small" text bg :icon="Edit" @click="openEditFeed(row)">编辑</el-button>
                <el-button size="small" type="danger" text bg :icon="Delete" @click="removeFeed(row)" />
              </div>
            </template>
          </el-table-column>
        </el-table>
      </el-tab-pane>

      <!-- Tab 3: Push & Auto-scan History -->
      <el-tab-pane name="jobs" :label="`推送与入库记录 (${overview.total_jobs})`">
        <div class="sub-box" style="display: flex; gap: 10px; align-items: center; padding-bottom: 16px;">
          <el-select v-model="jobStatusFilter" placeholder="按状态筛选" clearable style="width: 180px;" @change="loadAll(true)">
            <el-option label="已推种排队" value="queued" />
            <el-option label="下载中" value="downloading" />
            <el-option label="下载完成待扫库" value="completed" />
            <el-option label="已触发入库" value="scanned" />
            <el-option label="已跳过" value="skipped" />
            <el-option label="推送失败" value="failed" />
          </el-select>
          <el-button :icon="Refresh" @click="loadAll(true)">刷新记录</el-button>
        </div>

        <el-table :data="overview.jobs" empty-text="暂无推送记录">
          <el-table-column label="种子名称" min-width="260">
            <template #default="{ row }">
              <div style="font-weight: 600; word-break: break-word;">{{ row.title }}</div>
              <div class="muted mono" style="font-size: 12px;">
                {{ row.torrent_hash ? row.torrent_hash.slice(0, 14) : row.item_guid }}
              </div>
              <div v-if="row.error_message" style="color: #ff453a; font-size: 12px; margin-top: 2px;">
                {{ row.error_message }}
              </div>
            </template>
          </el-table-column>
          <el-table-column label="来源 / 目标库" width="180">
            <template #default="{ row }">
              <div style="font-size: 12px;">{{ row.feed_id ? feedNameMap.get(row.feed_id) || `RSS #${row.feed_id}` : '手动推送' }}</div>
              <div class="muted" style="font-size: 12px;">
                {{ row.library_id ? libNameMap.get(row.library_id) || `库 #${row.library_id}` : '未绑定媒体库' }}
              </div>
            </template>
          </el-table-column>
          <el-table-column label="大小 / 进度" width="130">
            <template #default="{ row }">
              <div>{{ formatBytes(row.total_size) }}</div>
              <div class="muted" style="font-size: 12px;">{{ Math.round((row.progress || 0) * 100) }}%</div>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="150">
            <template #default="{ row }">
              <el-tag size="small" :type="jobStatusMeta(row.status).type">{{ jobStatusMeta(row.status).label }}</el-tag>
              <div v-if="row.scan_task_id" class="muted" style="font-size: 11px; margin-top: 2px;">扫库任务 #{{ row.scan_task_id }}</div>
            </template>
          </el-table-column>
          <el-table-column label="创建时间" width="170">
            <template #default="{ row }">{{ formatTime(row.created_at) }}</template>
          </el-table-column>
          <el-table-column label="操作" width="140" align="right" fixed="right">
            <template #default="{ row }">
              <div class="table-actions">
                <el-button
                  v-if="row.library_id && (row.status === 'completed' || row.status === 'scanned')"
                  size="small"
                  type="success"
                  text
                  bg
                  @click="triggerJobScan(row.id)"
                >
                  扫库
                </el-button>
                <el-button size="small" type="danger" text bg :icon="Delete" @click="removeJob(row)" />
              </div>
            </template>
          </el-table-column>
        </el-table>
      </el-tab-pane>

      <!-- Tab 4: qBittorrent Connection Config -->
      <el-tab-pane name="config" label="下载器配置">
        <div style="max-width: 760px;">
          <el-form label-position="top" @submit.prevent="saveQBConfig">
            <div class="sub-box">
              <el-form-item label="启用 qBittorrent 下载联动">
                <el-switch v-model="qbForm.qb_enabled" active-text="启用自动推种、下载进度监听与完成后自动扫库" />
              </el-form-item>

              <el-row :gutter="14">
                <el-col :xs="24" :md="16">
                  <el-form-item label="qBittorrent WebUI 地址">
                    <el-input v-model="qbForm.qb_url" placeholder="例如：http://127.0.0.1:8080 或 http://qbittorrent:8080" />
                  </el-form-item>
                </el-col>
                <el-col :xs="24" :md="8">
                  <el-form-item label="状态轮询间隔（秒，5 ~ 300）">
                    <el-input v-model="qbForm.qb_poll_interval_sec" />
                  </el-form-item>
                </el-col>
              </el-row>
            </div>

            <div class="sub-box">
              <el-form-item label="WebUI 认证方式">
                <el-radio-group v-model="qbForm.qb_auth_mode">
                  <el-radio-button value="api_key">API Key（推荐，qB v5.2+ 免账密）</el-radio-button>
                  <el-radio-button value="password">账号密码（兼容 qB v4.x ~ v5.1 / 白名单留空）</el-radio-button>
                </el-radio-group>
              </el-form-item>

            <el-form-item
              v-if="qbForm.qb_auth_mode === 'api_key'"
              label="qBittorrent API Key（在 qBittorrent 偏好设置 -> WebUI -> API Key 中生成，形如 qbt_...）"
            >
              <div v-if="qbKeyConfigured && !editingQBKey" style="display: flex; gap: 8px; width: 100%; align-items: center;">
                <el-input :model-value="qbKeyHint" readonly class="mono">
                  <template #prefix>
                    <el-tag type="success" size="small" effect="dark" style="margin-right: 6px;">已配置</el-tag>
                  </template>
                </el-input>
                <el-button :icon="Edit" @click="editingQBKey = true">更换密钥</el-button>
                <el-button type="danger" text bg :icon="Delete" @click="clearQBAPIKey">清除</el-button>
              </div>
              <div v-else style="display: flex; gap: 8px; width: 100%; align-items: center;">
                <el-input
                  v-model="qbForm.qb_api_key"
                  type="password"
                  show-password
                  :placeholder="qbKeyConfigured ? '输入新 API Key 后点击「保存配置」覆盖' : '粘贴 qBittorrent 生成的 qbt_... API Key'"
                />
                <el-button v-if="qbKeyConfigured" @click="editingQBKey = false; qbForm.qb_api_key = ''">取消</el-button>
              </div>
            </el-form-item>

            <el-row v-else :gutter="14">
              <el-col :xs="24" :md="10">
                <el-form-item label="WebUI 用户名（本地免密白名单可留空）">
                  <el-input v-model="qbForm.qb_username" placeholder="admin" />
                </el-form-item>
              </el-col>
              <el-col :xs="24" :md="14">
                <el-form-item label="WebUI 密码">
                  <div v-if="qbPassConfigured && !editingQBPass" style="display: flex; gap: 8px; width: 100%; align-items: center;">
                    <el-input :model-value="qbPassHint" readonly class="mono">
                      <template #prefix>
                        <el-tag type="success" size="small" effect="dark" style="margin-right: 6px;">已配置</el-tag>
                      </template>
                    </el-input>
                    <el-button :icon="Edit" @click="editingQBPass = true">更换密码</el-button>
                    <el-button type="danger" text bg :icon="Delete" @click="clearQBPassword">清除</el-button>
                  </div>
                  <div v-else style="display: flex; gap: 8px; width: 100%; align-items: center;">
                    <el-input
                      v-model="qbForm.qb_password"
                      type="password"
                      show-password
                      :placeholder="qbPassConfigured ? '输入新密码后点击「保存配置」覆盖' : 'WebUI 登录密码（免密网段可留空）'"
                    />
                    <el-button v-if="qbPassConfigured" @click="editingQBPass = false; qbForm.qb_password = ''">取消</el-button>
                  </div>
                </el-form-item>
              </el-col>
            </el-row>

            <el-form-item label="默认下载保存路径（可选，不填则使用 qBittorrent 分类默认路径）">
              <el-input v-model="qbForm.qb_default_save_path" placeholder="例如：/downloads（填 qBittorrent 容器/主机视角内的路径）" />
            </el-form-item>
            </div>

            <div v-if="qbTestResult" class="sub-box" style="margin-bottom: 14px; padding: 12px 16px;">
              <div style="font-size: 13px;">
                qBittorrent 版本：<strong class="mono">{{ qbTestResult.version }}</strong>，
                已有分类：<span class="mono">{{ qbTestResult.categories.length ? qbTestResult.categories.join(', ') : '(暂无分类)' }}</span>
              </div>
            </div>

            <div style="display: flex; gap: 10px; flex-wrap: wrap;">
              <el-button type="primary" native-type="submit" :loading="savingQB" :icon="Check">保存配置</el-button>
              <el-button :loading="testingQB" :icon="Connection" @click="testQBConnection">测试 qBittorrent 连通性</el-button>
            </div>
          </el-form>
        </div>
      </el-tab-pane>
      </el-tabs>
    </el-card>

    <!-- RSS Feed Create/Edit Dialog -->
    <el-dialog v-model="feedDialogVisible" :title="editingFeedID ? '编辑 PT RSS 订阅' : '新增 PT RSS 订阅'" width="620px">
      <el-form label-position="top" @submit.prevent="saveFeed">
        <el-row :gutter="12">
          <el-col :span="16">
            <el-form-item label="订阅名称" required>
              <el-input v-model="feedForm.name" placeholder="例如：M-Team 电影收藏" />
            </el-form-item>
          </el-col>
          <el-col :span="8">
            <el-form-item label="轮询间隔（分钟）">
              <el-input-number v-model="feedForm.poll_interval_min" :min="1" :max="1440" style="width: 100%;" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-form-item label="PT RSS 订阅地址（如收藏夹 RSS，含 passkey）" required>
          <el-input v-model="feedForm.url" placeholder="https://pt.example.com/torrentrss.php?rows=50&isize=1&passkey=..." />
        </el-form-item>

        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="下载完成后自动扫描媒体库">
              <el-select v-model="feedForm.library_id" clearable placeholder="选择目标媒体库" style="width: 100%;">
                <el-option v-for="l in libraries" :key="l.id" :label="`${l.name} (${l.media_type})`" :value="l.id" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="qBittorrent 分类 (Category)">
              <el-input v-model="feedForm.qb_category" placeholder="例如：movies（建议在 qB 里绑定该库目录）" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="qB 保存路径（填写后强制生效；留空走默认路径）">
              <el-input v-model="feedForm.qb_save_path" placeholder="例如：/downloads/movies" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="qB 标签（自动附带 qingzhou）">
              <el-input v-model="feedForm.qb_tags" placeholder="qingzhou,pt" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="包含关键词（可选，逗号/换行分隔或 /正则/；收藏夹留空即全下）">
              <el-input v-model="feedForm.include_keywords" type="textarea" :rows="2" placeholder="留空表示订阅里出现的所有种子都下载" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="排除关键词（可选）">
              <el-input v-model="feedForm.exclude_keywords" type="textarea" :rows="2" placeholder="例如：CAM,TS,TC" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="专用代理地址（可选，拉取 RSS 与种子用）">
              <el-input v-model="feedForm.proxy_url" placeholder="http://127.0.0.1:7890" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="自定义 User-Agent（可选）">
              <el-input v-model="feedForm.user_agent" placeholder="默认 qingzhou-dock/1.0" />
            </el-form-item>
          </el-col>
        </el-row>

        <div style="display: flex; gap: 18px; flex-wrap: wrap;">
          <el-checkbox v-model="feedForm.enabled">启用该订阅</el-checkbox>
          <el-checkbox v-model="feedForm.qb_paused">推入 qBittorrent 后保持暂停</el-checkbox>
          <el-checkbox v-if="!editingFeedID" v-model="feedForm.skip_initial">首次同步跳过已有条目（只下载之后新收藏）</el-checkbox>
        </div>
      </el-form>
      <template #footer>
        <el-button @click="feedDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="savingFeed" @click="saveFeed">保存订阅</el-button>
      </template>
    </el-dialog>

    <!-- Manual Add Torrent/Magnet Dialog -->
    <el-dialog v-model="addDialogVisible" title="推送下载任务到 qBittorrent" width="540px">
      <el-form label-position="top">
        <el-form-item label="磁力链接或 .torrent 下载地址">
          <el-input v-model="manualForm.url" type="textarea" :rows="3" placeholder="magnet:?xt=urn:btih:... 或 https://.../download.torrent" />
        </el-form-item>
        <el-form-item label="或直接上传本地 .torrent 文件">
          <label class="el-button el-button--default is-plain" style="cursor: pointer;">
            <el-icon style="margin-right: 4px;"><Upload /></el-icon>
            {{ manualFile ? manualFile.name : '选择 .torrent 文件' }}
            <input type="file" accept=".torrent" style="display: none;" @change="onTorrentFileSelected" />
          </label>
        </el-form-item>
        <el-form-item label="任务显示名称（可选）">
          <el-input v-model="manualForm.title" placeholder="留空自动从链接或文件名提取" />
        </el-form-item>
        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="完成后自动扫库目标媒体库">
              <el-select v-model="manualForm.library_id" clearable placeholder="选择媒体库" style="width: 100%;">
                <el-option v-for="l in libraries" :key="l.id" :label="l.name" :value="l.id" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="qBittorrent 分类">
              <el-input v-model="manualForm.category" placeholder="例如：movies" />
            </el-form-item>
          </el-col>
        </el-row>
        <el-row :gutter="12">
          <el-col :span="12">
            <el-form-item label="qB 保存路径（可选）">
              <el-input v-model="manualForm.save_path" placeholder="留空使用默认路径" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="标签">
              <el-input v-model="manualForm.tags" placeholder="qingzhou" />
            </el-form-item>
          </el-col>
        </el-row>
        <el-checkbox v-model="manualForm.paused">添加后先暂停</el-checkbox>
      </el-form>
      <template #footer>
        <el-button @click="addDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="addingManual" @click="submitManualDownload">推送下载</el-button>
      </template>
    </el-dialog>
  </div>
</template>
