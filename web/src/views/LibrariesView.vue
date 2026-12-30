<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { FolderOpened, Plus, VideoCamera } from '@element-plus/icons-vue'
import { api, type Library, type StorageMount } from '../api/client'
import DirPickerModal from '../components/DirPickerModal.vue'
import CronBuilder from '../components/CronBuilder.vue'

const mounts = ref<StorageMount[]>([])
const libraries = ref<Library[]>([])
const showMountForm = ref(false)
const showLibForm = ref(false)

const newMount = ref({
  name: '',
  driver_type: 'local' as 'local' | 'webdav' | 'alist',
  base_path: '',
  redirect_enabled: false,
})

const scanPresets = [
  { label: '不定时自动扫库', value: '' },
  { label: '每小时', value: '0 * * * *' },
  { label: '每 6 小时', value: '0 */6 * * *' },
  { label: '每 12 小时', value: '0 */12 * * *' },
  { label: '每天凌晨 3:00', value: '0 3 * * *' },
  { label: '每周日凌晨 4:00', value: '0 4 * * 0' },
]

const scanPreset = ref('0 */6 * * *')

function driverTypeLabel(driverType: string): string {
  switch (driverType) {
    case 'local':
      return '本地目录'
    case 'webdav':
      return 'WebDAV'
    case 'alist':
      return 'Alist'
    default:
      return driverType
  }
}

const newLib = ref({
  name: '',
  media_type: 'mixed' as 'movie' | 'tv' | 'anime' | 'mixed',
  mount_id: undefined as number | undefined,
  root_paths: [] as string[],
  scan_cron: '0 */6 * * *',
  watch_enabled: true,
})

const picker = ref({
  visible: false,
  mode: 'fs' as 'fs' | 'mount',
  mountId: 0,
  initialPath: '',
  multiSelect: false,
})

async function load() {
  const [m, l] = await Promise.all([api.listMounts(), api.listLibraries()])
  mounts.value = m
  libraries.value = l
  if (m.length === 0) {
    showMountForm.value = true
  }
  if (m.length > 0 && l.length === 0) {
    showLibForm.value = true
  }
  if (m.length > 0 && !newLib.value.mount_id) {
    newLib.value.mount_id = m[0].id
  }
}

onMounted(load)

function onPresetChange() {
  if (scanPreset.value !== '__custom__') {
    newLib.value.scan_cron = scanPreset.value
  }
}

function formatScanSchedule(cron: string): string {
  if (!cron) return '仅手动 / 监听'
  const hit = scanPresets.find((p) => p.value === cron)
  if (hit) return hit.label

  const parts = cron.trim().split(/\s+/)
  if (parts.length !== 5) return cron
  const [m, h, dom, , dow] = parts
  const mm = String(Number(m)).padStart(2, '0')
  const hh = String(Number(h)).padStart(2, '0')
  const weekdays = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']

  if (h === '*' && dom === '*' && dow === '*') return `每小时第 ${mm} 分`
  if (h.startsWith('*/') && dom === '*' && dow === '*') return `每隔 ${h.slice(2)} 小时`
  if (dow !== '*' && Number(dow) >= 0 && Number(dow) <= 6) return `每${weekdays[Number(dow)]} ${hh}:${mm}`
  if (dom !== '*') return `每月 ${dom} 日 ${hh}:${mm}`
  if (dom === '*' && dow === '*') return `每天 ${hh}:${mm}`
  return `自定义 (${cron})`
}

function mediaTypeLabel(t: string): string {
  if (t === 'movie') return '电影'
  if (t === 'tv') return '电视剧'
  if (t === 'anime') return '动漫 / 番剧'
  if (t === 'mixed') return '混合 (电影 + 剧集)'
  return t
}

function mountName(id: number): string {
  const m = mounts.value.find((item) => item.id === id)
  return m ? m.name : `#${id}`
}

function openMountDirPicker() {
  picker.value = {
    visible: true,
    mode: 'fs',
    mountId: 0,
    initialPath: newMount.value.base_path,
    multiSelect: false,
  }
}

function openLibDirPicker() {
  if (!newLib.value.mount_id) {
    ElMessage.warning('请先添加并选择一个存储挂载')
    return
  }
  picker.value = {
    visible: true,
    mode: 'mount',
    mountId: newLib.value.mount_id,
    initialPath: '',
    multiSelect: true,
  }
}

function onPickSingle(selectedPath: string) {
  newMount.value.base_path = selectedPath
  if (!newMount.value.name.trim()) {
    const seg = selectedPath.split('/').filter(Boolean).pop()
    if (seg) newMount.value.name = seg
  }
}

function onPickMultiple(paths: string[]) {
  newLib.value.root_paths = paths
}

function removeLibRootPath(idx: number) {
  newLib.value.root_paths.splice(idx, 1)
}

async function createMount() {
  if (!newMount.value.name.trim() || !newMount.value.base_path.trim()) {
    ElMessage.warning('请填写挂载名称并选择服务器目录')
    return
  }
  try {
    await api.createMount(newMount.value)
    newMount.value = { name: '', driver_type: 'local', base_path: '', redirect_enabled: false }
    ElMessage.success('存储挂载已添加')
    await load()
  } catch (e: any) {
    ElMessage.error(e.message)
  }
}

async function removeMount(id: number) {
  try {
    await ElMessageBox.confirm('确定删除该存储挂载吗？请确认没有媒体库正在引用它。', '删除确认', { type: 'warning' })
    await api.deleteMount(id)
    ElMessage.success('已删除存储挂载')
    await load()
  } catch (e: any) {
    if (e !== 'cancel') ElMessage.error(e.message || '删除失败')
  }
}

async function createLibrary() {
  if (!newLib.value.name.trim() || !newLib.value.mount_id) {
    ElMessage.warning('请填写媒体库名称并选择所属挂载')
    return
  }
  const rootPaths = newLib.value.root_paths.length > 0 ? newLib.value.root_paths : ['']
  try {
    await api.createLibrary({
      name: newLib.value.name,
      media_type: newLib.value.media_type,
      mount_id: newLib.value.mount_id,
      root_paths: rootPaths,
      scan_cron: newLib.value.scan_cron,
      watch_enabled: newLib.value.watch_enabled,
    })
    newLib.value.name = ''
    newLib.value.root_paths = []
    ElMessage.success('媒体库已创建')
    await load()
  } catch (e: any) {
    ElMessage.error(e.message)
  }
}

async function triggerScan(libId: number) {
  try {
    const tk = await api.scanLibrary(libId)
    ElMessage.success(`已提交扫库任务 #${tk.id}，可在「平台概览」查看进度`)
  } catch (e: any) {
    ElMessage.error(e.message)
  }
}

async function triggerRescrape(lib: Library) {
  try {
    await ElMessageBox.confirm(
      `将对媒体库「${lib.name}」执行强制重新刮削：自动截帧、未匹配及已匹配条目都会重新请求 TMDB 更新元数据（手动锁定的字段不会覆盖）。确认继续吗？`,
      '重新刮削确认',
      { type: 'warning' },
    )
    const tk = await api.scanLibrary(lib.id, true)
    ElMessage.success(`已提交重新刮削任务 #${tk.id}，可在「平台概览」查看进度`)
  } catch (e: any) {
    if (e !== 'cancel') ElMessage.error(e.message || '提交失败')
  }
}

async function removeLibrary(id: number) {
  try {
    await ElMessageBox.confirm('确定删除该媒体库及其扫描索引记录吗？（不会删除磁盘上的原始视频文件）', '删除确认', { type: 'warning' })
    await api.deleteLibrary(id)
    ElMessage.success('已删除媒体库')
    await load()
  } catch (e: any) {
    if (e !== 'cancel') ElMessage.error(e.message || '删除失败')
  }
}
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h2>存储挂载与媒体库</h2>
        <p>先添加媒体文件所在的磁盘挂载点，再创建媒体库（支持单一或电影/剧集混合类型）</p>
      </div>
    </div>

    <!-- Storage Mounts -->
    <el-card class="section-card">
      <template #header>
        <div class="card-title-row">
          <div class="card-title">
            <span>存储挂载</span>
            <el-tag size="small" type="info" effect="plain">{{ mounts.length }}</el-tag>
          </div>
          <el-button size="small" :type="showMountForm ? 'default' : 'primary'" @click="showMountForm = !showMountForm">
            {{ showMountForm ? '收起表单' : '+ 添加存储挂载' }}
          </el-button>
        </div>
      </template>

      <div v-if="showMountForm" class="sub-box">
        <el-form label-position="top" @submit.prevent="createMount">
          <el-row :gutter="14">
            <el-col :xs="24" :md="6">
              <el-form-item label="挂载名称">
                <el-input v-model="newMount.name" placeholder="例如：NAS-影音盘" />
              </el-form-item>
            </el-col>
            <el-col :xs="24" :md="5">
              <el-form-item label="存储驱动">
                <el-select v-model="newMount.driver_type" style="width: 100%;">
                  <el-option label="本地磁盘 (local)" value="local" />
                  <el-option label="WebDAV（预留）" value="webdav" disabled />
                  <el-option label="Alist（预留）" value="alist" disabled />
                </el-select>
              </el-form-item>
            </el-col>
            <el-col :xs="24" :md="13">
              <el-form-item label="服务器目录路径">
                <el-input v-model="newMount.base_path" placeholder="点击右侧按钮选择目录">
                  <template #append>
                    <el-button :icon="FolderOpened" @click="openMountDirPicker">浏览目录</el-button>
                  </template>
                </el-input>
              </el-form-item>
            </el-col>
          </el-row>

          <div style="display: flex; justify-content: space-between; align-items: center; padding-bottom: 10px; flex-wrap: wrap; gap: 10px;">
            <div style="display: flex; align-items: center; gap: 8px;">
              <el-switch v-model="newMount.redirect_enabled" />
              <span class="muted">允许 HTTP 302 直链重定向（远程挂载生效）</span>
            </div>
            <el-button type="primary" native-type="submit" :icon="Plus">添加挂载</el-button>
          </div>
        </el-form>
      </div>

      <el-table :data="mounts" empty-text="暂无存储挂载，请先在上方选择媒体所在目录">
        <el-table-column prop="name" label="名称" min-width="140" />
        <el-table-column label="驱动类型" width="120">
          <template #default="{ row }">
            <el-tag size="small" type="primary">{{ driverTypeLabel(row.driver_type) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="基础路径" min-width="220">
          <template #default="{ row }">
            <span class="mono">{{ row.base_path }}</span>
          </template>
        </el-table-column>
        <el-table-column label="302 直链" width="110">
          <template #default="{ row }">
            <el-tag size="small" :type="row.redirect_enabled ? 'success' : 'info'">
              {{ row.redirect_enabled ? '已开启' : '未开启' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="100" align="right">
          <template #default="{ row }">
            <div class="table-actions">
              <el-button type="danger" text bg size="small" @click="removeMount(row.id)">删除</el-button>
            </div>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <!-- Libraries -->
    <el-card class="section-card">
      <template #header>
        <div class="card-title-row">
          <div class="card-title">
            <span>媒体库</span>
            <el-tag size="small" type="info" effect="plain">{{ libraries.length }}</el-tag>
          </div>
          <el-button size="small" :type="showLibForm ? 'default' : 'primary'" @click="showLibForm = !showLibForm">
            {{ showLibForm ? '收起表单' : '+ 创建媒体库' }}
          </el-button>
        </div>
      </template>

      <div v-if="showLibForm" class="sub-box">
        <el-form label-position="top" @submit.prevent="createLibrary">
          <el-row :gutter="14">
            <el-col :xs="24" :md="6">
              <el-form-item label="媒体库名称">
                <el-input v-model="newLib.name" placeholder="例如：4K 电影 / 新番" />
              </el-form-item>
            </el-col>
            <el-col :xs="24" :md="5">
              <el-form-item label="内容类型（刮削策略）">
                <el-select v-model="newLib.media_type" style="width: 100%;">
                  <el-option label="混合 (电影 + 剧集)" value="mixed" />
                  <el-option label="电影 (movie)" value="movie" />
                  <el-option label="电视剧 (tv)" value="tv" />
                  <el-option label="动漫 / 番剧 (anime)" value="anime" />
                </el-select>
              </el-form-item>
            </el-col>
            <el-col :xs="24" :md="6">
              <el-form-item label="所属存储挂载">
                <el-select
                  v-model="newLib.mount_id"
                  :placeholder="mounts.length ? '请选择存储挂载' : '请先在上方添加挂载'"
                  style="width: 100%;"
                  @change="newLib.root_paths = []"
                >
                  <el-option v-for="m in mounts" :key="m.id" :label="m.name" :value="m.id" />
                </el-select>
              </el-form-item>
            </el-col>
            <el-col :xs="24" :md="7">
              <el-form-item label="定时扫库频率">
                <el-select v-model="scanPreset" style="width: 100%;" @change="onPresetChange">
                  <el-option v-for="p in scanPresets" :key="p.value" :label="p.label" :value="p.value" />
                  <el-option label="自定义时间…" value="__custom__" />
                </el-select>
              </el-form-item>
            </el-col>
          </el-row>

          <div v-if="scanPreset === '__custom__'" style="margin-bottom: 14px;">
            <CronBuilder v-model="newLib.scan_cron" />
          </div>

          <div style="display: flex; justify-content: space-between; align-items: center; padding-bottom: 10px; flex-wrap: wrap; gap: 12px;">
            <div style="display: flex; align-items: center; gap: 8px; flex-wrap: wrap;">
              <el-button :icon="FolderOpened" :disabled="!newLib.mount_id" @click="openLibDirPicker">
                选择扫库子目录
              </el-button>
              <template v-if="newLib.root_paths.length > 0">
                <el-tag v-for="(rp, idx) in newLib.root_paths" :key="rp" closable @close="removeLibRootPath(idx)">
                  {{ rp || '/' }}
                </el-tag>
              </template>
              <span v-else class="muted">未指定子目录时，默认扫描挂载根目录</span>
            </div>

            <div style="display: flex; align-items: center; gap: 14px;">
              <div style="display: flex; align-items: center; gap: 8px;">
                <el-switch v-model="newLib.watch_enabled" />
                <span class="muted">实时监听</span>
              </div>
              <el-button type="primary" native-type="submit" :icon="VideoCamera" :disabled="!newLib.mount_id">
                创建媒体库
              </el-button>
            </div>
          </div>
        </el-form>
      </div>

      <el-table :data="libraries" empty-text="暂无媒体库">
        <el-table-column prop="name" label="名称" min-width="140" />
        <el-table-column label="内容类型" width="120">
          <template #default="{ row }">
            <el-tag size="small" type="primary">{{ mediaTypeLabel(row.media_type) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="所属挂载" width="140">
          <template #default="{ row }">{{ mountName(row.mount_id) }}</template>
        </el-table-column>
        <el-table-column label="扫描范围" min-width="160">
          <template #default="{ row }">
            <span class="mono">{{ (row.root_paths || ['']).join(', ') || '/' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="定时扫库" width="160">
          <template #default="{ row }">
            <span class="muted">{{ formatScanSchedule(row.scan_cron) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="240" align="right">
          <template #default="{ row }">
            <div class="table-actions">
              <el-button type="primary" text bg size="small" @click="triggerScan(row.id)">立即扫库</el-button>
              <el-button type="warning" text bg size="small" @click="triggerRescrape(row)">重新刮削</el-button>
              <el-button type="danger" text bg size="small" @click="removeLibrary(row.id)">删除</el-button>
            </div>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <DirPickerModal
      :visible="picker.visible"
      :mode="picker.mode"
      :mount-id="picker.mountId"
      :initial-path="picker.initialPath"
      :multi-select="picker.multiSelect"
      :selected-paths="newLib.root_paths"
      @close="picker.visible = false"
      @select="onPickSingle"
      @select-multiple="onPickMultiple"
    />
  </div>
</template>
