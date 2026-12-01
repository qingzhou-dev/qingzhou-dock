<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Refresh, Cpu, Monitor, Collection, Warning, Folder, VideoPlay, Download, Upload } from '@element-plus/icons-vue'
import {
  api,
  getToken,
  type ActiveStream,
  type MediaOverviewStats,
  type ScanTask,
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

      <el-table :data="tasks" empty-text="暂无扫库任务记录，前往「挂载与媒体库」触发首次扫描">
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
            <el-tag :type="statusTagType(row.status)" size="small" effect="dark">{{ row.status }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="扫描进度" min-width="200">
          <template #default="{ row }">
            <div style="display: flex; align-items: center; gap: 10px;">
              <el-progress :percentage="progressPct(row)" :show-text="false" style="width: 110px;" />
              <span class="muted">{{ row.processed_files }} / {{ row.total_files }}</span>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="匹配 / 待确认" width="140">
          <template #default="{ row }">{{ row.matched_count }} / {{ row.unmatched_count }}</template>
        </el-table-column>
        <el-table-column label="备注" min-width="180">
          <template #default="{ row }">
            <span class="muted">{{ row.error_message || '-' }}</span>
          </template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>
