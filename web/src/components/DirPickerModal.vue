<script setup lang="ts">
import { ref, watch } from 'vue'
import { Folder, ArrowLeft } from '@element-plus/icons-vue'
import { api, type DirEntry } from '../api/client'

const props = defineProps<{
  visible: boolean
  mode: 'fs' | 'mount'
  mountId?: number
  initialPath?: string
  multiSelect?: boolean
  selectedPaths?: string[]
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'select', path: string): void
  (e: 'select-multiple', paths: string[]): void
}>()

const currentPath = ref('')
const parentPath = ref('')
const hasParent = ref(false)
const quickRoots = ref<DirEntry[]>([])
const entries = ref<DirEntry[]>([])
const showHidden = ref(false)
const loading = ref(false)
const err = ref('')
const pickedMulti = ref<string[]>([])

async function loadDir(targetPath = '') {
  loading.value = true
  err.value = ''
  try {
    if (props.mode === 'mount' && props.mountId) {
      const res = await api.browseMount(props.mountId, targetPath, showHidden.value)
      currentPath.value = res.current_path
      parentPath.value = res.parent_path
      hasParent.value = res.has_parent
      quickRoots.value = [{ name: '挂载根目录 (/)', path: '' }]
      entries.value = res.entries
    } else {
      const res = await api.browseFS(targetPath, showHidden.value)
      currentPath.value = res.current_path
      parentPath.value = res.parent_path
      hasParent.value = Boolean(res.parent_path)
      quickRoots.value = res.quick_roots || []
      entries.value = res.entries
    }
  } catch (e: any) {
    err.value = e.message
  } finally {
    loading.value = false
  }
}

watch(
  () => props.visible,
  (open) => {
    if (open) {
      pickedMulti.value = [...(props.selectedPaths || [])]
      loadDir(props.initialPath || '')
    }
  },
)

function toggleMultiPath(p: string) {
  const idx = pickedMulti.value.indexOf(p)
  if (idx >= 0) {
    pickedMulti.value.splice(idx, 1)
  } else {
    pickedMulti.value.push(p)
  }
}

function confirmSelection() {
  if (props.multiSelect) {
    if (pickedMulti.value.length === 0) {
      pickedMulti.value = [currentPath.value]
    }
    emit('select-multiple', [...pickedMulti.value])
  } else {
    emit('select', currentPath.value)
  }
  emit('close')
}
</script>

<template>
  <el-dialog
    :model-value="visible"
    :title="mode === 'mount' ? '选择挂载内子目录' : '选择服务器目录'"
    width="660px"
    @close="emit('close')"
  >
    <div style="display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 12px;">
      <el-button v-for="r in quickRoots" :key="r.path" size="small" @click="loadDir(r.path)">
        {{ r.name }}
      </el-button>
    </div>

    <div class="sub-box" style="padding: 10px 12px; margin-bottom: 12px; display: flex; justify-content: space-between; align-items: center; gap: 10px;">
      <div style="display: flex; align-items: center; gap: 10px; min-width: 0; flex: 1;">
        <el-button size="small" :icon="ArrowLeft" :disabled="!hasParent || loading" @click="loadDir(parentPath)">
          上一级
        </el-button>
        <span class="mono" style="word-break: break-all;">{{ currentPath || '/' }}</span>
      </div>
      <div style="display: flex; align-items: center; gap: 6px; flex-shrink: 0;">
        <span class="muted">隐藏目录</span>
        <el-switch v-model="showHidden" size="small" @change="loadDir(currentPath)" />
      </div>
    </div>

    <el-alert v-if="err" :title="err" type="error" show-icon :closable="false" style="margin-bottom: 12px;" />

    <el-scrollbar v-loading="loading" max-height="300px" style="border: 1px solid var(--el-border-color-light); border-radius: 8px;">
      <el-empty v-if="!loading && entries.length === 0" description="当前目录下没有子文件夹" :image-size="64" />
      <div
        v-for="entry in entries"
        :key="entry.path"
        style="display: flex; justify-content: space-between; align-items: center; padding: 9px 14px; border-bottom: 1px solid var(--el-border-color-lighter);"
      >
        <div
          style="cursor: pointer; flex: 1; display: flex; align-items: center; gap: 8px;"
          @click="loadDir(entry.path)"
        >
          <el-icon color="#38bdf8"><Folder /></el-icon>
          <span>{{ entry.name }}</span>
        </div>
        <el-button
          v-if="multiSelect"
          size="small"
          :type="pickedMulti.includes(entry.path) ? 'primary' : 'default'"
          @click="toggleMultiPath(entry.path)"
        >
          {{ pickedMulti.includes(entry.path) ? '已选' : '选中' }}
        </el-button>
        <el-button
          v-else
          size="small"
          @click="emit('select', entry.path); emit('close')"
        >
          选定
        </el-button>
      </div>
    </el-scrollbar>

    <div v-if="multiSelect && pickedMulti.length > 0" style="display: flex; flex-wrap: wrap; gap: 6px; margin-top: 12px; align-items: center;">
      <span class="muted">已选目录：</span>
      <el-tag v-for="p in pickedMulti" :key="p" closable @close="toggleMultiPath(p)">
        {{ p || '/' }}
      </el-tag>
    </div>

    <template #footer>
      <div style="display: flex; justify-content: space-between; align-items: center;">
        <span class="muted">{{ multiSelect ? '可多选多个子目录一起扫描' : '点击文件夹可进入下一级' }}</span>
        <div>
          <el-button @click="emit('close')">取消</el-button>
          <el-button type="primary" @click="confirmSelection">
            {{ multiSelect ? `确认使用 (${pickedMulti.length || 1})` : '选择当前目录' }}
          </el-button>
        </div>
      </div>
    </template>
  </el-dialog>
</template>
