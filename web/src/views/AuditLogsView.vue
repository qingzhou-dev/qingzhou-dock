<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Connection, Delete, Refresh, Search } from '@element-plus/icons-vue'
import { api, type AuditLog } from '../api/client'

const route = useRoute()
const activeTab = ref<'audit' | 'metatube'>(route.query.tab === 'metatube' ? 'metatube' : 'audit')

// Audit Logs
const loading = ref(false)
const logs = ref<AuditLog[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)

const filters = ref({
  category: '',
  status: '',
  q: '',
})

// MetaTube Logs
const mtLoading = ref(false)
const mtTesting = ref(false)
const mtTestQuery = ref('SONE-979')
const mtLevel = ref('')
const mtEnabled = ref(true)
const mtProxy = ref('')
const mtProviders = ref<string[]>([])
const mtLogs = ref<Array<{
  id: number
  time: string
  level: 'info' | 'warn' | 'error'
  action: string
  target: string
  provider: string
  duration_ms: number
  message: string
}>>([])

const categoryOptions = [
  { value: '', label: '全部类别' },
  { value: 'auth', label: '登录认证' },
  { value: 'storage', label: '存储挂载' },
  { value: 'library', label: '媒体库' },
  { value: 'media', label: '媒体刮削' },
  { value: 'rbac', label: '角色与用户' },
  { value: 'settings', label: '系统设置' },
  { value: 'rss', label: 'PT RSS 订阅' },
  { value: 'download', label: '下载联动' },
  { value: 'stream', label: '播放授权' },
]

const categoryLabelMap: Record<string, string> = {
  auth: '登录认证',
  storage: '存储挂载',
  library: '媒体库',
  media: '媒体刮削',
  rbac: '角色与用户',
  settings: '系统设置',
  rss: 'PT RSS 订阅',
  download: '下载联动',
  stream: '播放授权',
}

const actionLabelMap: Record<string, string> = {
  'auth.setup': '初始化管理员',
  'auth.login': '账号登录',
  'stream.issue_token': '签发播放令牌',
  'mount.create': '新增存储挂载',
  'mount.update': '修改存储挂载',
  'mount.delete': '删除存储挂载',
  'library.create': '新建媒体库',
  'library.update': '更新媒体库',
  'library.delete': '删除媒体库',
  'library.scan': '触发媒体扫描',
  'library.rescrape': '强制重新刮削',
  'media.reidentify': '手动匹配元数据',
  'media.update': '编辑媒体信息',
  'media.mark_local': '标记本地片源',
  'media.upload_poster': '上传自定义封面',
  'person.refresh': '刷新影人资料',
  'role.create': '创建角色',
  'role.update': '修改角色权限',
  'role.delete': '删除角色',
  'user.create': '创建用户',
  'user.update': '修改用户账号',
  'user.set_roles': '分配用户角色',
  'user.set_permissions': '设置媒体库权限',
  'settings.update': '更新系统设置',
  'settings.test_tmdb': '测试 TMDB 连通性',
  'settings.test_metatube': '测试 MetaTube 连通性',
  'settings.test_qb': '测试 qBittorrent 连通性',
  'rss.create': '创建 RSS 订阅',
  'rss.update': '更新 RSS 订阅',
  'rss.delete': '删除 RSS 订阅',
  'rss.poll': '拉取 RSS 订阅',
  'download.add': '推送下载任务',
  'download.scan': '触发下载入库扫库',
  'download.delete_job': '删除下载记录',
  'torrent.pause': '暂停 qB 种子',
  'torrent.resume': '继续 qB 种子',
  'torrent.delete': '移除 qB 种子',
  'metatube.logs.clear': '清空 MetaTube 日志',
  'audit.purge': '清理历史审计日志',
}

const mtActionMap: Record<string, string> = {
  init: '引擎初始化',
  config: '配置加载',
  search: '番号检索',
  detail: '拉取详情',
  image: '封面/预览拉取',
  actor: '演员资料',
  test: '连通性测试',
}

const targetTypeMap: Record<string, string> = {
  user: '用户',
  library: '媒体库',
  mount: '存储挂载',
  media_item: '媒体条目',
  role: '角色',
  rss_feed: 'RSS 订阅',
  download_job: '下载任务',
  qb_torrent: 'qB 种子',
  settings: '系统设置',
  audit_logs: '审计日志',
  metatube_logs: 'MetaTube 日志',
  tmdb: 'TMDB',
  metatube: 'MetaTube',
  person: '演职员',
  source: '媒体文件',
}

function formatCategory(cat: string): string {
  return categoryLabelMap[cat] || cat
}

function formatAction(action: string): string {
  return actionLabelMap[action] || action
}

function formatTargetType(t: string): string {
  return targetTypeMap[t] || t
}

function formatTime(iso: string): string {
  if (!iso) return '-'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString('zh-CN', { hour12: false })
}

function levelTagType(level: string): 'info' | 'warning' | 'danger' {
  if (level === 'error') return 'danger'
  if (level === 'warn') return 'warning'
  return 'info'
}

async function loadAudit() {
  loading.value = true
  try {
    const res = await api.listAuditLogs({
      category: filters.value.category,
      status: filters.value.status,
      q: filters.value.q.trim(),
      limit: pageSize.value,
      offset: (page.value - 1) * pageSize.value,
    })
    logs.value = res.items || []
    total.value = res.total || 0
  } catch (e: any) {
    ElMessage.error(e.message || '加载审计日志失败')
  } finally {
    loading.value = false
  }
}

async function loadMetaTubeLogs() {
  mtLoading.value = true
  try {
    const res = await api.listMetaTubeLogs({ level: mtLevel.value, limit: 200 })
    mtEnabled.value = res.enabled
    mtProxy.value = res.proxy || '(直连)'
    mtProviders.value = res.providers || []
    mtLogs.value = res.items || []
  } catch (e: any) {
    ElMessage.error(e.message || '加载 MetaTube 日志失败')
  } finally {
    mtLoading.value = false
  }
}

function refreshCurrent() {
  if (activeTab.value === 'metatube') {
    loadMetaTubeLogs()
  } else {
    loadAudit()
  }
}

function onTabChange() {
  if (activeTab.value === 'metatube') {
    loadMetaTubeLogs()
  } else {
    loadAudit()
  }
}

function handleSearch() {
  page.value = 1
  loadAudit()
}

function handleReset() {
  filters.value = { category: '', status: '', q: '' }
  page.value = 1
  loadAudit()
}

async function handlePurge() {
  try {
    await ElMessageBox.confirm(
      '将永久删除 30 天之前的历史审计日志（保留最近 30 天记录），确认继续吗？',
      '清理确认',
      { type: 'warning' },
    )
    const res = await api.purgeAuditLogs(30)
    ElMessage.success(`已清理 ${res.deleted} 条历史日志`)
    page.value = 1
    await loadAudit()
  } catch (e: any) {
    if (e !== 'cancel') ElMessage.error(e.message || '清理失败')
  }
}

async function runMetaTubeTest() {
  mtTesting.value = true
  try {
    const res = await api.testMetaTube(mtTestQuery.value.trim() || 'SONE-979')
    if (res.results > 0) {
      ElMessage.success(`MetaTube 检索「${res.query}」返回 ${res.results} 条（${res.hit_providers} 个源命中，${res.error_providers} 个源异常）`)
    } else {
      ElMessage.warning(`MetaTube 检索「${res.query}」未命中结果（${res.error_providers} 个源异常，请查看下方错误详情）`)
    }
    await loadMetaTubeLogs()
  } catch (e: any) {
    ElMessage.error(`测试失败：${e.message}`)
    await loadMetaTubeLogs()
  } finally {
    mtTesting.value = false
  }
}

async function clearMTLogs() {
  try {
    await api.clearMetaTubeLogs()
    ElMessage.success('已清空 MetaTube 运行日志')
    await loadMetaTubeLogs()
  } catch (e: any) {
    ElMessage.error(e.message || '清空失败')
  }
}

onMounted(() => {
  if (activeTab.value === 'metatube') {
    loadMetaTubeLogs()
  } else {
    loadAudit()
  }
})
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h2>操作审计与刮削日志</h2>
        <p>查看后台配置与权限操作审计，以及内置 MetaTube 番号引擎各数据源实时请求与报错日志</p>
      </div>
      <div class="page-head-actions">
        <el-button :icon="Refresh" @click="refreshCurrent" :loading="activeTab === 'metatube' ? mtLoading : loading">刷新</el-button>
        <el-button v-if="activeTab === 'audit'" type="danger" text bg :icon="Delete" @click="handlePurge">清理 30 天前日志</el-button>
        <el-button v-else type="danger" text bg :icon="Delete" @click="clearMTLogs">清空 MetaTube 日志</el-button>
      </div>
    </div>

    <el-card class="section-card">
      <el-tabs v-model="activeTab" @tab-change="onTabChange">
        <el-tab-pane label="操作审计" name="audit">
          <div class="sub-box" style="margin-bottom: 16px;">
            <el-row :gutter="12" align="middle">
              <el-col :xs="24" :sm="6" :md="5">
                <el-select v-model="filters.category" placeholder="操作类别" style="width: 100%;" @change="handleSearch">
                  <el-option v-for="c in categoryOptions" :key="c.value" :label="c.label" :value="c.value" />
                </el-select>
              </el-col>
              <el-col :xs="24" :sm="6" :md="4">
                <el-select v-model="filters.status" placeholder="执行结果" clearable style="width: 100%;" @change="handleSearch">
                  <el-option label="全部结果" value="" />
                  <el-option label="成功" value="success" />
                  <el-option label="失败" value="failed" />
                </el-select>
              </el-col>
              <el-col :xs="24" :sm="12" :md="9">
                <el-input
                  v-model="filters.q"
                  placeholder="搜索操作人、动作、目标、详情或 IP..."
                  clearable
                  @keyup.enter="handleSearch"
                  @clear="handleSearch"
                />
              </el-col>
              <el-col :xs="24" :sm="24" :md="6" style="display: flex; gap: 8px; justify-content: flex-end;">
                <el-button type="primary" :icon="Search" @click="handleSearch">查询</el-button>
                <el-button @click="handleReset">重置</el-button>
              </el-col>
            </el-row>
          </div>

          <el-table :data="logs" v-loading="loading" empty-text="暂无审计日志">
            <el-table-column label="时间" width="180">
              <template #default="{ row }">
                <span class="muted">{{ formatTime(row.created_at) }}</span>
              </template>
            </el-table-column>
            <el-table-column label="操作人" width="130">
              <template #default="{ row }">
                <span>{{ row.username || '系统/匿名' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="类别" width="115">
              <template #default="{ row }">
                <el-tag size="small" effect="plain">{{ formatCategory(row.category) }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="动作" min-width="160">
              <template #default="{ row }">
                <div>{{ formatAction(row.action) }}</div>
                <div class="muted" style="font-size: 12px;">{{ row.action }}</div>
              </template>
            </el-table-column>
            <el-table-column label="目标对象" width="140">
              <template #default="{ row }">
                <span v-if="row.target_type || row.target_id" class="muted">
                  {{ formatTargetType(row.target_type) }}<template v-if="row.target_id"> #{{ row.target_id }}</template>
                </span>
                <span v-else class="muted">-</span>
              </template>
            </el-table-column>
            <el-table-column label="结果" width="90">
              <template #default="{ row }">
                <el-tag :type="row.status === 'success' ? 'success' : 'danger'" size="small">
                  {{ row.status === 'success' ? '成功' : '失败' }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column prop="detail" label="详情" min-width="220" show-overflow-tooltip>
              <template #default="{ row }">
                <span class="muted">{{ row.detail || '-' }}</span>
              </template>
            </el-table-column>
            <el-table-column prop="ip" label="来源 IP" width="135">
              <template #default="{ row }">
                <span class="muted">{{ row.ip || '-' }}</span>
              </template>
            </el-table-column>
          </el-table>

          <div class="table-footer">
            <span class="muted tabular">共 {{ total }} 条审计记录</span>
            <el-pagination
              v-model:current-page="page"
              v-model:page-size="pageSize"
              :total="total"
              :page-sizes="[20, 50, 100]"
              size="small"
              layout="sizes, prev, pager, next"
              @current-change="loadAudit"
              @size-change="handleSearch"
            />
          </div>
        </el-tab-pane>

        <el-tab-pane label="MetaTube 刮削日志" name="metatube">
          <div class="sub-box" style="margin-bottom: 16px; padding-bottom: 14px;">
            <div style="display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 12px;">
              <div style="display: flex; align-items: center; gap: 10px; flex-wrap: wrap;">
                <el-tag :type="mtEnabled ? 'success' : 'info'" size="small" effect="dark">
                  {{ mtEnabled ? 'MetaTube 已启用' : 'MetaTube 已停用' }}
                </el-tag>
                <span class="muted">代理：{{ mtProxy }}</span>
                <span v-if="mtProviders.length > 0" class="muted">· 已激活 {{ mtProviders.length }} 个数据源</span>
              </div>
              <div style="display: flex; align-items: center; gap: 8px; flex-wrap: wrap;">
                <el-select v-model="mtLevel" placeholder="日志级别" style="width: 140px;" @change="loadMetaTubeLogs">
                  <el-option label="全部级别" value="" />
                  <el-option label="警告与错误" value="warn_error" />
                  <el-option label="仅错误" value="error" />
                  <el-option label="仅警告" value="warn" />
                  <el-option label="仅正常" value="info" />
                </el-select>
                <el-input v-model="mtTestQuery" placeholder="测试番号，如 SONE-979" style="width: 170px;" @keyup.enter="runMetaTubeTest" />
                <el-button type="primary" :icon="Connection" :loading="mtTesting" @click="runMetaTubeTest">发起测试抓取</el-button>
              </div>
            </div>
          </div>

          <el-table :data="mtLogs" v-loading="mtLoading" empty-text="暂无 MetaTube 运行日志（触发扫库、番号检索或点击上方「发起测试抓取」后将实时记录各数据源请求结果）">
            <el-table-column label="时间" width="175">
              <template #default="{ row }">
                <span class="muted">{{ formatTime(row.time) }}</span>
              </template>
            </el-table-column>
            <el-table-column label="级别" width="85">
              <template #default="{ row }">
                <el-tag :type="levelTagType(row.level)" size="small">{{ row.level.toUpperCase() }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="动作" width="125">
              <template #default="{ row }">
                <span>{{ mtActionMap[row.action] || row.action }}</span>
              </template>
            </el-table-column>
            <el-table-column label="数据源" width="120">
              <template #default="{ row }">
                <el-tag v-if="row.provider" size="small" type="warning">{{ row.provider }}</el-tag>
                <span v-else class="muted">汇总</span>
              </template>
            </el-table-column>
            <el-table-column label="目标" width="150" show-overflow-tooltip>
              <template #default="{ row }">
                <span class="mono">{{ row.target || '-' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="耗时" width="90">
              <template #default="{ row }">
                <span class="muted">{{ row.duration_ms }} ms</span>
              </template>
            </el-table-column>
            <el-table-column prop="message" label="日志详情" min-width="260">
              <template #default="{ row }">
                <span :style="{ color: row.level === 'error' ? '#fca5a5' : row.level === 'warn' ? '#fcd34d' : '#cbd5e1' }">
                  {{ row.message }}
                </span>
              </template>
            </el-table-column>
          </el-table>
        </el-tab-pane>
      </el-tabs>
    </el-card>
  </div>
</template>
