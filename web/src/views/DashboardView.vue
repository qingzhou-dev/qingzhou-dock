<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Refresh, Cpu, Monitor, Collection, Warning, Folder } from '@element-plus/icons-vue'
import {
  api,
  getToken,
  type MediaOverviewStats,
  type ScanTask,
  type SystemStats,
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
const sseConnected = ref(false)

let es: EventSource | null = null
let pollTimer: number | null = null

async function loadStats() {
  const res = await api.systemStats()
  system.value = res.system
  media.value = res.media
}

async function loadAll() {
  const [statsRes, tks] = await Promise.all([api.systemStats(), api.listTasks()])
  system.value = statsRes.system
  media.value = statsRes.media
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
