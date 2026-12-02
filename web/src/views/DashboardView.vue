<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Refresh, Cpu, Monitor, Collection, Warning, Folder, VideoPlay, Download, Upload, Document } from '@element-plus/icons-vue'
import {
  api,
  getToken,
  type ActiveStream,
  type MediaOverviewStats,
  type ScanTask,
  type ScanTaskLog,
  type SystemStats,
  type TrafficStats,
} from '../api/client'

const router = useRouter()
const tasks = ref<ScanTask[]>([])
const system = ref<SystemStats | null>(null)
const media = ref<MediaOverviewStats>({
  library_count: 0,
  mount_count: 0,
  movie_count: 0,
  series_count: 0,
  episode_count: 0,
  unmatched_count: 0,
  source_count: 0,
  total_media_bytes: 0,
})
const traffic = ref<TrafficStats>({
  http_in_bytes: 0,
  http_out_bytes: 0,
  http_in_bps: 0,
  http_out_bps: 0,
  stream_out_bytes: 0,
  stream_out_bps: 0,
  active_stream_count: 0,
  active_connections: 0,
})
const activeStreams = ref<ActiveStream[]>([])
const sseConnected = ref(false)

const logDrawerVisible = ref(false)
const selectedTask = ref<ScanTask | null>(null)
const taskLogs = ref<ScanTaskLog[]>([])
const taskLogsTotal = ref(0)
const taskLogsSummary = ref<Record<string, number>>({})
const taskLogsLoading = ref(false)
const logFilterAction = ref('')
const logFilterQuery = ref('')

let es: EventSource | null = null
let pollTimer: number | null = null

async function loadStats() {
  const res = await api.systemStats()
  system.value = res.system
  media.value = res.media
  if (res.traffic) traffic.value = res.traffic
  activeStreams.value = res.active_streams || []
}

async function loadAll() {
  const [statsRes, tks] = await Promise.all([api.systemStats(), api.listTasks()])
  system.value = statsRes.system
  media.value = statsRes.media
  if (statsRes.traffic) traffic.value = statsRes.traffic
  activeStreams.value = statsRes.active_streams || []
  tasks.value = tks
}

function upsertTask(tk: ScanTask) {
  const idx = tasks.value.findIndex((t) => t.id === tk.id)
  if (idx >= 0) {
    tasks.value[idx] = tk
  } else {
    tasks.value.unshift(tk)
  }
  if (selectedTask.value?.id === tk.id) {
    selectedTask.value = tk
  }
}

async function openTaskLogs(tk: ScanTask) {
  selectedTask.value = tk
  logFilterAction.value = ''
  logFilterQuery.value = ''
  logDrawerVisible.value = true
  await loadTaskLogs()
}

async function loadTaskLogs() {
  if (!selectedTask.value) return
  taskLogsLoading.value = true
  try {
    const res = await api.listTaskLogs(selectedTask.value.id, {
      action: logFilterAction.value || undefined,
      q: logFilterQuery.value.trim() || undefined,
      limit: 300,
    })
    selectedTask.value = res.task
    taskLogs.value = res.items || []
    taskLogsTotal.value = res.total || 0
    taskLogsSummary.value = res.summary || {}
  } finally {
    taskLogsLoading.value = false
  }
}

function logActionLabel(action: string): string {
  switch (action) {
    case 'matched':
      return '已匹配'
    case 'unmatched':
      return '待确认'
    case 'skipped':
      return '跳过未变'
    case 'relocated':
      return '指纹重定位'
    case 'error':
      return '异常'
    case 'scan_start':
      return '开始扫描'
    case 'scan_end':
      return '扫描完成'
    default:
      return action
  }
}

function logActionTagType(action: string): 'success' | 'warning' | 'danger' | 'info' | 'primary' {
  switch (action) {
    case 'matched':
      return 'success'
    case 'relocated':
      return 'primary'
    case 'unmatched':
      return 'warning'
    case 'error':
      return 'danger'
    default:
      return 'info'
  }
}

function formatClock(isoStr?: string): string {
  if (!isoStr) return '-'
  const d = new Date(isoStr)
  return d.toLocaleTimeString('zh-CN', { hour12: false })
}

function progressPct(t: ScanTask): number {
  if (!t.total_files) return t.status === 'completed' ? 100 : 0
  return Math.min(100, Math.round((t.processed_files / t.total_files) * 100))
}

function statusTagType(status: string): 'success' | 'warning' | 'danger' | 'info' {
  if (status === 'completed') return 'success'
  if (status === 'failed') return 'danger'
  if (status === 'running' || status === 'pending') return 'warning'
  return 'info'
}

function taskStatusLabel(status: string): string {
  switch (status) {
    case 'pending':
      return '排队中'
    case 'running':
      return '扫描中'
    case 'completed':
      return '已完成'
    case 'failed':
      return '失败'
    default:
      return status
  }
}

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let val = bytes
  let idx = 0
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return `${val >= 100 || idx === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`
}

function formatDuration(sec: number): string {
  if (!sec || sec < 0) return '0 秒'
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  const s = Math.floor(sec % 60)
  if (d > 0) return `${d} 天 ${h} 小时`
  if (h > 0) return `${h} 小时 ${m} 分`
  if (m > 0) return `${m} 分 ${s} 秒`
  return `${s} 秒`
}

function usageColor(pct: number): string {
  if (pct >= 85) return '#ef4444'
  if (pct >= 70) return '#f59e0b'
  return '#0ea5e9'
}

function formatRate(bps: number): string {
  return `${formatBytes(bps)}/s`
}

function formatTimecode(sec: number): string {
  if (!sec || sec <= 0) return '00:00'
  const h = Math.floor(sec / 3600)
  const m = Math.floor((sec % 3600) / 60)
  const s = Math.floor(sec % 60)
  const mm = String(m).padStart(2, '0')
  const ss = String(s).padStart(2, '0')
  return h > 0 ? `${String(h).padStart(2, '0')}:${mm}:${ss}` : `${mm}:${ss}`
}

function playbackPct(s: ActiveStream): number {
  if (!s.duration_sec || s.duration_sec <= 0) return 0
  return Math.min(100, Math.round((s.position_sec / s.duration_sec) * 100))
}

function streamTitle(s: ActiveStream): string {
  if (s.season_number && s.episode_number) {
    const code = `S${String(s.season_number).padStart(2, '0')}E${String(s.episode_number).padStart(2, '0')}`
    return `${s.title || `媒体 #${s.media_item_id}`} · ${code}`
  }
  return s.title || s.rel_path || `媒体 #${s.media_item_id}`
}

function formatRelativeTime(isoStr: string): string {
  if (!isoStr) return '-'
  const diffSec = Math.max(0, Math.floor((Date.now() - new Date(isoStr).getTime()) / 1000))
  if (diffSec < 3) return '刚刚'
  if (diffSec < 60) return `${diffSec} 秒前`
  return `${Math.floor(diffSec / 60)} 分前`
}

const cpuPct = computed(() => Math.min(100, Math.round((system.value?.cpu_percent || 0) * 10) / 10))
const memPct = computed(() => Math.min(100, Math.round((system.value?.mem_percent || 0) * 10) / 10))

onMounted(async () => {
  await loadAll()
  pollTimer = window.setInterval(() => {
    loadStats().catch(() => {})
  }, 4000)

  const tok = getToken()
  if (tok) {
    es = new EventSource(`/api/v1/admin/tasks/events?access_token=${encodeURIComponent(tok)}`)
    es.addEventListener('connected', () => {
      sseConnected.value = true
    })
    for (const evName of ['task_created', 'task_started', 'task_progress', 'task_completed', 'task_failed']) {
      es.addEventListener(evName, (ev: MessageEvent) => {
        try {
          const payload = JSON.parse(ev.data)
          if (payload.task) upsertTask(payload.task)
          if (evName === 'task_completed') loadAll()
        } catch {
          // ignore
        }
      })
    }
    es.addEventListener('task_log', (ev: MessageEvent) => {
      try {
        const payload = JSON.parse(ev.data)
        const logEntry = payload.log as ScanTaskLog | undefined
        if (!logEntry) return
        if (logDrawerVisible.value && selectedTask.value?.id === logEntry.task_id) {
          taskLogsSummary.value = {
            ...taskLogsSummary.value,
            [logEntry.action]: (taskLogsSummary.value[logEntry.action] || 0) + 1,
          }
          const matchesAction = !logFilterAction.value || logFilterAction.value === logEntry.action
          const q = logFilterQuery.value.trim().toLowerCase()
          const matchesQuery =
            !q ||
            logEntry.rel_path.toLowerCase().includes(q) ||
            logEntry.title.toLowerCase().includes(q) ||
            logEntry.detail.toLowerCase().includes(q)
          if (matchesAction && matchesQuery) {
            taskLogs.value = [logEntry, ...taskLogs.value].slice(0, 300)
            taskLogsTotal.value += 1
          }
        }
      } catch {
        // ignore
      }
    })
  }
})

onUnmounted(() => {
  es?.close()
  if (pollTimer !== null) {
    clearInterval(pollTimer)
  }
})
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h2>平台概览</h2>
        <p>实时主机负载、存储空间、媒体库馆藏统计与扫库任务监控</p>
      </div>
      <div style="display: flex; align-items: center; gap: 10px;">
        <el-tag :type="sseConnected ? 'success' : 'info'" effect="dark" round>
          {{ sseConnected ? '● 实时任务流已连接' : '○ 连接中' }}
        </el-tag>
        <el-button size="small" :icon="Refresh" @click="loadAll">立即刷新</el-button>
      </div>
    </div>

    <!-- Top 4 KPI Cards -->
    <el-row :gutter="16" style="margin-bottom: 20px;">
      <el-col :xs="24" :sm="12" :lg="6" style="margin-bottom: 12px;">
        <el-card class="section-card" style="margin-bottom: 0; height: 100%;">
          <div style="display: flex; justify-content: space-between; align-items: center;">
            <span class="muted">CPU 占用率</span>
            <el-icon color="#38bdf8"><Cpu /></el-icon>
          </div>
          <div style="font-size: 28px; font-weight: 700; margin: 8px 0 10px;">
            {{ cpuPct.toFixed(1) }}%
          </div>
          <el-progress :percentage="cpuPct" :show-text="false" :color="usageColor(cpuPct)" :stroke-width="6" />
          <div class="muted" style="margin-top: 10px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis;">
            {{ system?.cpu_cores || 0 }} 核心 · {{ system?.cpu_model || '未知处理器' }}
          </div>
        </el-card>
      </el-col>

      <el-col :xs="24" :sm="12" :lg="6" style="margin-bottom: 12px;">
        <el-card class="section-card" style="margin-bottom: 0; height: 100%;">
          <div style="display: flex; justify-content: space-between; align-items: center;">
            <span class="muted">内存占用</span>
            <el-icon color="#818cf8"><Monitor /></el-icon>
          </div>
          <div style="font-size: 28px; font-weight: 700; margin: 8px 0 10px;">
            {{ memPct.toFixed(1) }}%
          </div>
          <el-progress :percentage="memPct" :show-text="false" :color="usageColor(memPct)" :stroke-width="6" />
          <div class="muted" style="margin-top: 10px;">
            {{ formatBytes(system?.mem_used || 0) }} / {{ formatBytes(system?.mem_total || 0) }}
          </div>
        </el-card>
      </el-col>

      <el-col :xs="24" :sm="12" :lg="6" style="margin-bottom: 12px;">
        <el-card class="section-card" style="margin-bottom: 0; height: 100%;">
          <div style="display: flex; justify-content: space-between; align-items: center;">
            <span class="muted">媒体库馆藏</span>
            <el-icon color="#22c55e"><Collection /></el-icon>
          </div>
          <div style="font-size: 28px; font-weight: 700; margin: 8px 0 10px;">
            {{ media.movie_count + media.series_count }}
            <span class="muted" style="font-weight: 400;">部作品</span>
          </div>
          <div class="muted" style="margin-top: 16px;">
            电影 {{ media.movie_count }} · 剧集 {{ media.series_count }} · 单集 {{ media.episode_count }}
          </div>
        </el-card>
      </el-col>

      <el-col :xs="24" :sm="12" :lg="6" style="margin-bottom: 12px;">
        <el-card class="section-card" style="margin-bottom: 0; height: 100%; cursor: pointer;" @click="router.push('/media')">
          <div style="display: flex; justify-content: space-between; align-items: center;">
            <span class="muted">待人工匹配条目</span>
            <el-icon :color="media.unmatched_count > 0 ? '#f59e0b' : '#22c55e'"><Warning /></el-icon>
          </div>
          <div
            style="font-size: 28px; font-weight: 700; margin: 8px 0 10px;"
            :style="{ color: media.unmatched_count > 0 ? '#fbbf24' : '#4ade80' }"
          >
            {{ media.unmatched_count }}
          </div>
          <div class="muted" style="margin-top: 16px;">
            {{ media.unmatched_count > 0 ? '点击前往「刮削与纠偏」处理 →' : '全部入库媒体已完成刮削' }}
          </div>
        </el-card>
      </el-col>
    </el-row>

    <!-- Traffic & Active Playback Section -->
    <el-row :gutter="16" style="margin-bottom: 20px;">
      <el-col :xs="24" :lg="12" style="margin-bottom: 12px;">
        <el-card class="section-card" style="margin-bottom: 0; height: 100%;">
          <template #header>
            <div style="display: flex; justify-content: space-between; align-items: center;">
              <span style="font-weight: 600;">主机网卡进出口流量</span>
              <span class="muted">非回环网卡汇总</span>
            </div>
          </template>
          <el-row :gutter="12">
            <el-col :span="12">
              <div class="sub-box" style="margin-bottom: 0; padding: 12px 14px;">
                <div style="display: flex; align-items: center; gap: 6px; margin-bottom: 6px;">
                  <el-icon color="#22c55e"><Download /></el-icon>
                  <span class="muted">主机入站 (RX)</span>
                </div>
                <div style="font-size: 22px; font-weight: 700; color: #4ade80;">
                  {{ formatRate(system?.net_rx_bps || 0) }}
                </div>
                <div class="muted" style="margin-top: 6px;">
                  累计接收 {{ formatBytes(system?.net_rx_bytes || 0) }}
                </div>
              </div>
            </el-col>
            <el-col :span="12">
              <div class="sub-box" style="margin-bottom: 0; padding: 12px 14px;">
                <div style="display: flex; align-items: center; gap: 6px; margin-bottom: 6px;">
                  <el-icon color="#38bdf8"><Upload /></el-icon>
                  <span class="muted">主机出站 (TX)</span>
                </div>
                <div style="font-size: 22px; font-weight: 700; color: #38bdf8;">
                  {{ formatRate(system?.net_tx_bps || 0) }}
                </div>
                <div class="muted" style="margin-top: 6px;">
                  累计发送 {{ formatBytes(system?.net_tx_bytes || 0) }}
                </div>
              </div>
            </el-col>
          </el-row>
        </el-card>
      </el-col>

      <el-col :xs="24" :lg="12" style="margin-bottom: 12px;">
        <el-card class="section-card" style="margin-bottom: 0; height: 100%;">
          <template #header>
            <div style="display: flex; justify-content: space-between; align-items: center;">
              <span style="font-weight: 600;">服务端口与串流分发流量</span>
              <span class="muted">自进程启动累计</span>
            </div>
          </template>
          <el-row :gutter="12">
            <el-col :span="8">
              <div class="sub-box" style="margin-bottom: 0; padding: 12px;">
                <div class="muted" style="margin-bottom: 6px;">请求入口</div>
                <div style="font-size: 18px; font-weight: 700;">
                  {{ formatRate(traffic.http_in_bps) }}
                </div>
                <div class="muted" style="margin-top: 6px;">
                  {{ formatBytes(traffic.http_in_bytes) }}
                </div>
              </div>
            </el-col>
            <el-col :span="8">
              <div class="sub-box" style="margin-bottom: 0; padding: 12px;">
                <div class="muted" style="margin-bottom: 6px;">总响应出口</div>
                <div style="font-size: 18px; font-weight: 700; color: #818cf8;">
                  {{ formatRate(traffic.http_out_bps) }}
                </div>
                <div class="muted" style="margin-top: 6px;">
                  {{ formatBytes(traffic.http_out_bytes) }}
                </div>
              </div>
            </el-col>
            <el-col :span="8">
              <div class="sub-box" style="margin-bottom: 0; padding: 12px;">
                <div class="muted" style="margin-bottom: 6px;">媒体串流出口</div>
                <div style="font-size: 18px; font-weight: 700; color: #f59e0b;">
                  {{ formatRate(traffic.stream_out_bps) }}
                </div>
                <div class="muted" style="margin-top: 6px;">
                  {{ formatBytes(traffic.stream_out_bytes) }}
                </div>
              </div>
            </el-col>
          </el-row>
        </el-card>
      </el-col>
    </el-row>

    <!-- Active Playback Sessions -->
    <el-card class="section-card">
      <template #header>
        <div style="display: flex; justify-content: space-between; align-items: center;">
          <div style="display: flex; align-items: center; gap: 8px;">
            <el-icon color="#22c55e"><VideoPlay /></el-icon>
            <span style="font-weight: 600;">正在播放实时监控</span>
          </div>
          <div style="display: flex; align-items: center; gap: 10px;">
            <el-tag size="small" :type="activeStreams.length > 0 ? 'success' : 'info'" effect="dark">
              {{ activeStreams.length }} 个活跃播放
            </el-tag>
            <span class="muted">并发流连接 {{ traffic.active_connections }}</span>
          </div>
        </div>
      </template>

      <el-table :data="activeStreams" empty-text="当前暂无正在播放的客户端会话（支持 Range 串流与播放进度上报自动追踪）">
        <el-table-column label="媒体内容" min-width="230">
          <template #default="{ row }">
            <div style="font-weight: 600;">{{ streamTitle(row) }}</div>
            <div class="muted mono" style="font-size: 12px; margin-top: 2px;">
              <span v-if="row.resolution">{{ row.resolution }}</span>
              <span v-if="row.video_codec"> · {{ row.video_codec }}</span>
              <span v-if="row.rel_path"> · {{ row.rel_path.split('/').pop() }}</span>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="用户 / 客户端" min-width="170">
          <template #default="{ row }">
            <div style="font-weight: 600;">{{ row.username || `用户 #${row.user_id}` }}</div>
            <div class="muted mono" style="font-size: 12px;">{{ row.client_ip || '-' }}</div>
          </template>
        </el-table-column>
        <el-table-column label="播放进度" min-width="190">
          <template #default="{ row }">
            <div v-if="row.duration_sec > 0" style="display: flex; align-items: center; gap: 8px;">
              <el-progress :percentage="playbackPct(row)" :show-text="false" style="width: 90px;" />
              <span class="muted mono" style="font-size: 12px;">
                {{ formatTimecode(row.position_sec) }} / {{ formatTimecode(row.duration_sec) }}
              </span>
            </div>
            <span v-else class="muted mono">{{ formatTimecode(row.position_sec) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="实时流量 / 已传输" min-width="165">
          <template #default="{ row }">
            <div style="font-weight: 600; color: #38bdf8;">{{ formatRate(row.current_bps) }}</div>
            <div class="muted" style="font-size: 12px;">已传 {{ formatBytes(row.bytes_sent) }}</div>
          </template>
        </el-table-column>
        <el-table-column label="状态" width="150">
          <template #default="{ row }">
            <el-tag :type="row.status === 'streaming' ? 'success' : 'primary'" size="small" effect="dark">
              {{ row.status === 'streaming' ? '串流传输中' : '正在播放' }}
            </el-tag>
            <div class="muted" style="font-size: 12px; margin-top: 4px;">
              {{ formatRelativeTime(row.last_active_at) }}
            </div>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <!-- Middle 2-Column Host & Storage + Media Summary -->
    <el-row :gutter="16" style="margin-bottom: 20px;">
      <el-col :xs="24" :lg="14" style="margin-bottom: 12px;">
        <el-card class="section-card" style="margin-bottom: 0; height: 100%;">
          <template #header>
            <div style="display: flex; justify-content: space-between; align-items: center;">
              <span style="font-weight: 600;">主机运行与磁盘空间</span>
              <span class="mono muted">{{ system?.hostname || '-' }} · {{ system?.os }}/{{ system?.arch }}</span>
            </div>
          </template>

          <el-descriptions :column="2" border size="small" style="margin-bottom: 16px;">
            <el-descriptions-item label="操作系统">{{ system?.platform || `${system?.os} ${system?.arch}` }}</el-descriptions-item>
            <el-descriptions-item label="主机运行时长">{{ formatDuration(system?.uptime_sec || 0) }}</el-descriptions-item>
            <el-descriptions-item label="服务运行时长">{{ formatDuration(system?.process_uptime_sec || 0) }}</el-descriptions-item>
            <el-descriptions-item label="服务内存 / 协程">
              {{ formatBytes(system?.go_alloc_bytes || 0) }} · {{ system?.goroutines || 0 }} 协程
            </el-descriptions-item>
          </el-descriptions>

          <div style="display: flex; flex-direction: column; gap: 12px;">
            <div v-for="d in (system?.disks || [])" :key="d.path" class="sub-box" style="margin-bottom: 0; padding: 10px 14px;">
              <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 6px;">
                <div style="display: flex; align-items: center; gap: 6px;">
                  <el-icon color="#38bdf8"><Folder /></el-icon>
                  <span style="font-weight: 600;">{{ d.name }}</span>
                  <span class="mono muted">{{ d.path }}</span>
                </div>
                <span class="muted">
                  可用 {{ formatBytes(d.free_bytes) }} / 共 {{ formatBytes(d.total_bytes) }}
                </span>
              </div>
              <el-progress :percentage="Math.round(d.used_percent * 10) / 10" :color="usageColor(d.used_percent)" :stroke-width="7" />
            </div>
          </div>
        </el-card>
      </el-col>

      <el-col :xs="24" :lg="10" style="margin-bottom: 12px;">
        <el-card class="section-card" style="margin-bottom: 0; height: 100%;">
          <template #header>
            <span style="font-weight: 600;">数据资产统计</span>
          </template>
          <el-descriptions :column="1" border>
            <el-descriptions-item label="存储挂载点">{{ media.mount_count }} 个</el-descriptions-item>
            <el-descriptions-item label="媒体库数量">{{ media.library_count }} 个</el-descriptions-item>
            <el-descriptions-item label="已索引电影">{{ media.movie_count }} 部</el-descriptions-item>
            <el-descriptions-item label="已索引剧集 / 番剧">{{ media.series_count }} 部</el-descriptions-item>
            <el-descriptions-item label="已索引分集">{{ media.episode_count }} 集</el-descriptions-item>
            <el-descriptions-item label="物理媒体源总数">{{ media.source_count }} 个</el-descriptions-item>
            <el-descriptions-item label="已索引媒体总容量">{{ formatBytes(media.total_media_bytes) }}</el-descriptions-item>
          </el-descriptions>
        </el-card>
      </el-col>
    </el-row>

    <!-- Bottom Tasks Table -->
    <el-card class="section-card">
      <template #header>
        <div style="display: flex; justify-content: space-between; align-items: center;">
          <span style="font-weight: 600;">扫库与刮削任务</span>
          <span class="muted">共 {{ tasks.length }} 条记录</span>
        </div>
      </template>

      <el-table :data="tasks" empty-text="暂无扫库任务记录，前往「挂载与媒体库」触发首次扫描" @row-click="openTaskLogs">
        <el-table-column label="任务" min-width="190">
          <template #default="{ row }">
            <span style="font-weight: 600;">#{{ row.id }}</span>
            <el-tag size="small" :type="row.task_type === 'rescrape_library' ? 'warning' : 'info'" style="margin-left: 6px;">
              {{ row.task_type === 'rescrape_library' ? '重新刮削' : '增量扫库' }}
            </el-tag>
            <span class="muted" style="margin-left: 6px;">媒体库 {{ row.library_id }}</span>
          </template>
        </el-table-column>
        <el-table-column label="状态" width="120">
          <template #default="{ row }">
            <el-tag :type="statusTagType(row.status)" size="small" effect="dark">{{ taskStatusLabel(row.status) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="扫描进度" min-width="240">
          <template #default="{ row }">
            <div style="display: flex; align-items: center; gap: 10px;">
              <el-progress :percentage="progressPct(row)" :show-text="false" style="width: 110px;" />
              <span class="muted">{{ row.processed_files }} / {{ row.total_files }}</span>
            </div>
            <div v-if="row.status === 'running' && row.current_file" class="muted mono" style="font-size: 11px; margin-top: 3px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 260px;">
              {{ row.current_file }}
            </div>
          </template>
        </el-table-column>
        <el-table-column label="匹配 / 待确认" width="140">
          <template #default="{ row }">{{ row.matched_count }} / {{ row.unmatched_count }}</template>
        </el-table-column>
        <el-table-column label="备注" min-width="160">
          <template #default="{ row }">
            <span class="muted">{{ row.error_message || '-' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="120" align="right">
          <template #default="{ row }">
            <el-button size="small" type="primary" text bg :icon="Document" @click.stop="openTaskLogs(row)">
              详细记录
            </el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <!-- Scan Task Detailed Logs Drawer -->
    <el-drawer
      v-model="logDrawerVisible"
      :title="`扫库任务 #${selectedTask?.id || ''} 详细记录`"
      size="min(92vw, 940px)"
      destroy-on-close
    >
      <div v-if="selectedTask" style="display: flex; flex-direction: column; gap: 14px; height: 100%;">
        <div class="sub-box" style="margin-bottom: 0; padding: 14px;">
          <div style="display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 8px; margin-bottom: 10px;">
            <div style="display: flex; align-items: center; gap: 8px;">
              <el-tag :type="statusTagType(selectedTask.status)" effect="dark">{{ taskStatusLabel(selectedTask.status) }}</el-tag>
              <span style="font-weight: 600;">
                {{ selectedTask.task_type === 'rescrape_library' ? '强制重新刮削' : '增量扫库' }} · 媒体库 {{ selectedTask.library_id }}
              </span>
            </div>
            <span class="muted mono" style="font-size: 12px;">
              {{ selectedTask.processed_files }} / {{ selectedTask.total_files }} 个文件
            </span>
          </div>
          <el-progress :percentage="progressPct(selectedTask)" :stroke-width="8" />
          <div v-if="selectedTask.status === 'running' && selectedTask.current_file" class="muted mono" style="font-size: 12px; margin-top: 8px;">
            正在处理：{{ selectedTask.current_file }}
          </div>
        </div>

        <div style="display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 10px;">
          <div style="display: flex; align-items: center; gap: 6px; flex-wrap: wrap;">
            <el-button
              size="small"
              :type="logFilterAction === '' ? 'primary' : 'default'"
              @click="logFilterAction = ''; loadTaskLogs()"
            >
              全部
            </el-button>
            <el-button
              size="small"
              :type="logFilterAction === 'matched' ? 'success' : 'default'"
              @click="logFilterAction = 'matched'; loadTaskLogs()"
            >
              已匹配 ({{ taskLogsSummary.matched || 0 }})
            </el-button>
            <el-button
              size="small"
              :type="logFilterAction === 'skipped' ? 'info' : 'default'"
              @click="logFilterAction = 'skipped'; loadTaskLogs()"
            >
              跳过未变 ({{ taskLogsSummary.skipped || 0 }})
            </el-button>
            <el-button
              size="small"
              :type="logFilterAction === 'relocated' ? 'primary' : 'default'"
              @click="logFilterAction = 'relocated'; loadTaskLogs()"
            >
              重定位 ({{ taskLogsSummary.relocated || 0 }})
            </el-button>
            <el-button
              size="small"
              :type="logFilterAction === 'unmatched' ? 'warning' : 'default'"
              @click="logFilterAction = 'unmatched'; loadTaskLogs()"
            >
              待确认 ({{ taskLogsSummary.unmatched || 0 }})
            </el-button>
            <el-button
              size="small"
              :type="logFilterAction === 'error' ? 'danger' : 'default'"
              @click="logFilterAction = 'error'; loadTaskLogs()"
            >
              异常 ({{ taskLogsSummary.error || 0 }})
            </el-button>
          </div>

          <div style="display: flex; align-items: center; gap: 8px;">
            <el-input
              v-model="logFilterQuery"
              size="small"
              placeholder="搜索文件路径或片名..."
              clearable
              style="width: 210px;"
              @keyup.enter="loadTaskLogs"
              @clear="loadTaskLogs"
            />
            <el-button size="small" :icon="Refresh" :loading="taskLogsLoading" @click="loadTaskLogs">刷新</el-button>
          </div>
        </div>

        <el-table
          v-loading="taskLogsLoading"
          :data="taskLogs"
          height="100%"
          style="flex: 1;"
          empty-text="暂无扫描详细记录"
        >
          <el-table-column label="时间" width="88">
            <template #default="{ row }">
              <span class="muted mono" style="font-size: 12px;">{{ formatClock(row.created_at) }}</span>
            </template>
          </el-table-column>
          <el-table-column label="结果" width="102">
            <template #default="{ row }">
              <el-tag size="small" :type="logActionTagType(row.action)">
                {{ logActionLabel(row.action) }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="文件 / 影片" min-width="240">
            <template #default="{ row }">
              <div v-if="row.title" style="font-weight: 600;">{{ row.title }}</div>
              <div v-if="row.rel_path" class="muted mono" style="font-size: 12px; word-break: break-all;">
                {{ row.rel_path }}
              </div>
            </template>
          </el-table-column>
          <el-table-column label="详细说明" min-width="220">
            <template #default="{ row }">
              <span style="font-size: 12px;">{{ row.detail || '-' }}</span>
            </template>
          </el-table-column>
          <el-table-column label="耗时" width="82" align="right">
            <template #default="{ row }">
              <span class="muted mono" style="font-size: 12px;">
                {{ row.duration_ms > 0 ? `${row.duration_ms}ms` : '-' }}
              </span>
            </template>
          </el-table-column>
        </el-table>

        <div class="muted" style="font-size: 12px; text-align: right;">
          当前显示 {{ taskLogs.length }} / 共 {{ taskLogsTotal }} 条记录（倒序实时更新）
        </div>
      </div>
    </el-drawer>
  </div>
</template>
