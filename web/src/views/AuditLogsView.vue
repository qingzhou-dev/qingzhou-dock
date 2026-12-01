<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Delete, Refresh, Search } from '@element-plus/icons-vue'
import { api, type AuditLog } from '../api/client'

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

const categoryOptions = [
  { value: '', label: '全部类别' },
  { value: 'auth', label: '登录认证' },
  { value: 'storage', label: '存储挂载' },
  { value: 'library', label: '媒体库' },
  { value: 'media', label: '媒体刮削' },
  { value: 'rbac', label: '角色与用户' },
  { value: 'settings', label: '系统设置' },
  { value: 'stream', label: '播放授权' },
]

const categoryLabelMap: Record<string, string> = {
  auth: '登录认证',
  storage: '存储挂载',
  library: '媒体库',
  media: '媒体刮削',
  rbac: '角色与用户',
  settings: '系统设置',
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
  'media.reidentify': '手动匹配 TMDB',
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
  'audit.purge': '清理历史审计日志',
}

function formatCategory(cat: string): string {
  return categoryLabelMap[cat] || cat
}

function formatAction(action: string): string {
  return actionLabelMap[action] || action
}

function formatTime(iso: string): string {
  if (!iso) return '-'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString('zh-CN', { hour12: false })
}

async function load() {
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

function handleSearch() {
  page.value = 1
  load()
}

function handleReset() {
  filters.value = { category: '', status: '', q: '' }
  page.value = 1
  load()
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
    await load()
  } catch (e: any) {
    if (e !== 'cancel') ElMessage.error(e.message || '清理失败')
  }
}

onMounted(load)
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h2>操作审计</h2>
        <p>记录后台关键配置变更、权限调整、媒体识别及登录与播放授权行为</p>
      </div>
      <div style="display: flex; gap: 10px;">
        <el-button :icon="Refresh" @click="load" :loading="loading">刷新</el-button>
        <el-button type="danger" text bg :icon="Delete" @click="handlePurge">清理 30 天前日志</el-button>
      </div>
    </div>

    <el-card class="section-card">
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
              {{ row.target_type }}<template v-if="row.target_id">#{{ row.target_id }}</template>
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

      <div style="margin-top: 16px; display: flex; justify-content: flex-end;">
        <el-pagination
          v-model:current-page="page"
          v-model:page-size="pageSize"
          :total="total"
          :page-sizes="[20, 50, 100]"
          layout="total, sizes, prev, pager, next"
          @current-change="load"
          @size-change="handleSearch"
        />
      </div>
    </el-card>
  </div>
</template>
