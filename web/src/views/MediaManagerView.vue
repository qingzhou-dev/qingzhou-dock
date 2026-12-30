<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Search, Picture, User, Film, Refresh, InfoFilled } from '@element-plus/icons-vue'
import {
  api,
  imageUrl,
  metatubePreviewUrl,
  tmdbPreviewUrl,
  type ItemDetail,
  type Library,
  type MediaItem,
  type MetaTubeSearchResult,
  type Person,
  type TMDBSearchResult,
} from '../api/client'

const tab = ref<'unmatched' | 'all' | 'persons'>('unmatched')
const router = useRouter()
const query = ref('')
const personQuery = ref('')
const filterLibraryId = ref<number>(0)
const filterStatus = ref('')
const libraries = ref<Library[]>([])
const loading = ref(false)
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
const items = ref<MediaItem[]>([])
const persons = ref<Person[]>([])

// Detail drawer
const detailVisible = ref(false)
const detailLoading = ref(false)
const detail = ref<ItemDetail | null>(null)
const seasonChildren = ref<Record<number, MediaItem[]>>({})

// Person detail dialog
const personDialogVisible = ref(false)
const personLoading = ref(false)
const personRefreshing = ref(false)
const activePerson = ref<Person | null>(null)
const personWorks = ref<MediaItem[]>([])

// Reidentify dialog
const activeItem = ref<MediaItem | null>(null)
const searchSource = ref<'tmdb' | 'metatube'>('tmdb')
const tmdbType = ref('movie')
const tmdbQuery = ref('')
const tmdbYear = ref<number | undefined>(undefined)
const tmdbIncludeAdult = ref(false)
const tmdbResults = ref<TMDBSearchResult[]>([])
const mtResults = ref<MetaTubeSearchResult[]>([])
const searching = ref(false)
const bindingTarget = ref<string | null>(null)

// Manual edit dialog
const editItem = ref<MediaItem | null>(null)
const editForm = ref({
  title: '',
  original_title: '',
  year: 0,
  release_date: '',
  overview: '',
  locked_fields: [] as string[],
})

const lockOptions = [
  { key: 'title', label: '标题' },
  { key: 'original_title', label: '原标题' },
  { key: 'overview', label: '简介' },
  { key: 'release_date', label: '发行日期' },
  { key: 'year', label: '年份' },
  { key: 'poster_path', label: '海报' },
]

function itemTypeLabel(itemType: string): string {
  switch (itemType) {
    case 'movie':
      return '电影'
    case 'series':
      return '剧集'
    case 'season':
      return '季'
    case 'episode':
      return '单集'
    default:
      return itemType
  }
}

function sourceTypeLabel(sourceType: string): string {
  switch (sourceType) {
    case 'file':
      return '视频文件'
    case 'bdmv':
      return '蓝光原盘'
    case 'iso':
      return 'ISO 镜像'
    default:
      return sourceType
  }
}

function sourceRoleLabel(role: string): string {
  switch (role) {
    case 'main':
      return '正片'
    case 'trailer':
      return '预告片'
    case 'extra':
      return '花絮'
    case 'sample':
      return '试看'
    default:
      return role
  }
}

function streamTypeLabel(streamType: string): string {
  switch (streamType) {
    case 'video':
      return '视频'
    case 'audio':
      return '音频'
    case 'subtitle':
      return '字幕'
    default:
      return streamType
  }
}

async function load() {
  loading.value = true
  const offset = (page.value - 1) * pageSize.value
  try {
    if (tab.value === 'unmatched') {
      const res = await api.listUnmatched(pageSize.value, offset)
      items.value = res.items || []
      total.value = res.total || 0
    } else if (tab.value === 'all') {
      const res = await api.listItems(query.value.trim(), filterLibraryId.value, pageSize.value, offset, filterStatus.value)
      items.value = res.items || []
      total.value = res.total || 0
    } else {
      const res = await api.listPersons(personQuery.value.trim(), pageSize.value, offset)
      persons.value = res.items || []
      total.value = res.total || 0
    }
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    loading.value = false
  }
}

function onTabChange() {
  page.value = 1
  load()
}

function onSearch() {
  page.value = 1
  load()
}

onMounted(async () => {
  await load()
  try {
    const [s, libs] = await Promise.all([api.getSettings(), api.listLibraries()])
    tmdbIncludeAdult.value = s.tmdb_include_adult === 'true'
    libraries.value = libs || []
  } catch {
    // non-admin or settings unavailable
  }
})

async function openDetail(item: MediaItem) {
  detailVisible.value = true
  detailLoading.value = true
  detail.value = null
  seasonChildren.value = {}
  try {
    const res = await api.getItemDetail(item.id)
    detail.value = res
    if (res.item.item_type === 'series' && res.children) {
      for (const s of res.children) {
        api.getItemDetail(s.id).then((sd) => {
          seasonChildren.value[s.id] = sd.children || []
        }).catch(() => {})
      }
    }
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    detailLoading.value = false
  }
}

async function openPersonDetail(personId: number) {
  personDialogVisible.value = true
  personLoading.value = true
  activePerson.value = null
  personWorks.value = []
  try {
    const res = await api.getPersonDetail(personId)
    activePerson.value = res.person
    personWorks.value = res.items || []
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    personLoading.value = false
  }
}

async function refreshPersonInfo() {
  if (!activePerson.value) return
  personRefreshing.value = true
  try {
    const updated = await api.refreshPerson(activePerson.value.id)
    activePerson.value = updated
    ElMessage.success('已从 TMDB 更新演职员资料')
    if (tab.value === 'persons') {
      await load()
    }
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    personRefreshing.value = false
  }
}

function looksLikeCatalogCode(title: string): boolean {
  return /^(?:fc2[-_\s]*(?:ppv[-_\s]*)?\d{5,8}|[a-z]{2,6}[-_]\d{3,5})/i.test(title.trim())
}

function openReidentify(item: MediaItem) {
  activeItem.value = item
  tmdbType.value = item.item_type === 'series' ? 'tv' : 'movie'
  tmdbQuery.value = item.original_title && looksLikeCatalogCode(item.original_title) ? item.original_title : item.title
  tmdbYear.value = item.year || undefined
  searchSource.value = item.item_type === 'movie' && looksLikeCatalogCode(tmdbQuery.value) ? 'metatube' : 'tmdb'
  tmdbResults.value = []
  mtResults.value = []
  bindingTarget.value = null
}

async function doReidentifySearch() {
  if (!tmdbQuery.value.trim()) return
  searching.value = true
  try {
    if (searchSource.value === 'metatube') {
      mtResults.value = await api.searchMetaTube(tmdbQuery.value.trim())
    } else {
      tmdbResults.value = await api.searchTMDB(tmdbType.value, tmdbQuery.value, tmdbYear.value || 0, tmdbIncludeAdult.value)
    }
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    searching.value = false
  }
}

async function bindTMDB(tmdbId: number) {
  if (!activeItem.value || bindingTarget.value) return
  const key = `tmdb:${tmdbId}`
  bindingTarget.value = key
  try {
    await api.reidentifyItem(activeItem.value.id, { tmdb_id: tmdbId })
    ElMessage.success(`条目 "${activeItem.value.title}" 已绑定 TMDB #${tmdbId}`)
    activeItem.value = null
    await load()
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    bindingTarget.value = null
  }
}

async function bindMetaTube(providerId: string) {
  if (!activeItem.value || bindingTarget.value) return
  const key = `mt:${providerId}`
  bindingTarget.value = key
  try {
    await api.reidentifyItem(activeItem.value.id, { metatube_id: providerId })
    ElMessage.success(`条目 "${activeItem.value.title}" 已通过 MetaTube 绑定 (${providerId})`)
    activeItem.value = null
    await load()
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    bindingTarget.value = null
  }
}

function openEdit(item: MediaItem) {
  editItem.value = item
  editForm.value = {
    title: item.title,
    original_title: item.original_title || '',
    year: item.year || 0,
    release_date: item.release_date || '',
    overview: item.overview || '',
    locked_fields: [...(item.locked_fields || ['title', 'overview'])],
  }
}

async function saveEdit() {
  if (!editItem.value) return
  try {
    await api.updateItem(editItem.value.id, editForm.value)
    ElMessage.success('元数据已保存并锁定指定字段')
    editItem.value = null
    await load()
  } catch (e: any) {
    ElMessage.error(e.message)
  }
}

async function markLocal(item: MediaItem) {
  try {
    await api.markItemLocal(item.id)
    ElMessage.success(`已将「${item.title}」设为本地视频，不再重复匹配`)
    await load()
  } catch (e: any) {
    ElMessage.error(e.message)
  }
}

async function onPosterFileChange(ev: Event) {
  const input = ev.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file || !editItem.value) return
  try {
    const updated = await api.uploadItemPoster(editItem.value.id, file)
    editItem.value.poster_path = updated.poster_path
    if (!editForm.value.locked_fields.includes('poster_path')) {
      editForm.value.locked_fields.push('poster_path')
    }
    ElMessage.success('自定义封面已上传并锁定')
    await load()
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    input.value = ''
  }
}

function statusTagType(s: string): 'success' | 'warning' | 'info' {
  if (s === 'unmatched') return 'warning'
  if (s === 'local') return 'info'
  return 'success'
}

function statusLabel(s: string): string {
  if (s === 'matched') return '已刮削'
  if (s === 'manual') return '已手动匹配'
  if (s === 'local') return '本地视频'
  return '待确认'
}

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '-'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let val = bytes
  let idx = 0
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return `${val >= 100 || idx === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`
}

function creditLabel(t: string): string {
  if (t === 'director') return '导演'
  if (t === 'writer') return '编剧'
  return '演员'
}
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h2>刮削与纠偏</h2>
        <p>查看海报剧照、演职员资料与媒体源流信息，处理未命中条目或锁定自定义元数据</p>
      </div>
    </div>

    <el-card class="section-card">
      <div class="sub-box" style="display: flex; justify-content: space-between; align-items: center; padding-bottom: 14px; flex-wrap: wrap; gap: 12px;">
        <el-radio-group v-model="tab" @change="onTabChange">
          <el-radio-button value="unmatched">待人工匹配</el-radio-button>
          <el-radio-button value="all">全部媒体</el-radio-button>
          <el-radio-button value="persons">演职员库</el-radio-button>
        </el-radio-group>

        <div v-if="tab === 'all'" style="display: flex; gap: 8px; flex-wrap: wrap;">
          <el-select v-model="filterLibraryId" placeholder="全部媒体库" style="width: 150px;" @change="onSearch">
            <el-option label="全部媒体库" :value="0" />
            <el-option v-for="l in libraries" :key="l.id" :label="l.name" :value="l.id" />
          </el-select>
          <el-select v-model="filterStatus" placeholder="全部状态" clearable style="width: 130px;" @change="onSearch">
            <el-option label="全部状态" value="" />
            <el-option label="已刮削" value="matched" />
            <el-option label="已手动匹配" value="manual" />
            <el-option label="本地视频" value="local" />
            <el-option label="待确认" value="unmatched" />
          </el-select>
          <el-input v-model="query" placeholder="搜索片名 / 简介…" style="width: 220px;" clearable @keyup.enter="onSearch" @clear="onSearch" />
          <el-button :icon="Search" @click="onSearch">搜索</el-button>
        </div>
        <div v-if="tab === 'persons'" style="display: flex; gap: 8px;">
          <el-input v-model="personQuery" placeholder="搜索演员 / 导演姓名…" style="width: 240px;" clearable @keyup.enter="onSearch" @clear="onSearch" />
          <el-button :icon="Search" @click="onSearch">搜索</el-button>
        </div>
      </div>

      <!-- Media Items Table -->
      <el-table v-if="tab !== 'persons'" v-loading="loading" :data="items" empty-text="暂无媒体条目">
        <el-table-column label="海报" width="76">
          <template #default="{ row }">
            <el-image
              v-if="row.poster_path"
              :src="imageUrl(row.poster_path, 'thumb')"
              fit="cover"
              style="width: 48px; height: 68px; border-radius: 6px; cursor: pointer; display: block;"
              @click="openDetail(row)"
            />
            <div
              v-else
              style="width: 48px; height: 68px; border-radius: 6px; background: rgba(148,163,184,0.12); display: grid; place-items: center; cursor: pointer;"
              @click="openDetail(row)"
            >
              <el-icon color="#64748b"><Picture /></el-icon>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="标题" min-width="220">
          <template #default="{ row }">
            <div style="font-weight: 600; cursor: pointer;" @click="openDetail(row)">{{ row.title }}</div>
            <div v-if="row.original_title" class="muted">{{ row.original_title }}</div>
          </template>
        </el-table-column>

        <el-table-column label="类型" width="90">
          <template #default="{ row }">
            <el-tag size="small">{{ itemTypeLabel(row.item_type) }}</el-tag>
          </template>
        </el-table-column>

        <el-table-column label="年份 / 评分" width="120">
          <template #default="{ row }">
            <div>{{ row.year || '-' }}</div>
            <div v-if="row.rating" class="muted">★ {{ row.rating.toFixed(1) }}</div>
          </template>
        </el-table-column>

        <el-table-column label="TMDB ID" width="110">
          <template #default="{ row }">
            <span class="mono">{{ row.tmdb_id || '-' }}</span>
          </template>
        </el-table-column>

        <el-table-column label="状态" width="110">
          <template #default="{ row }">
            <el-tag size="small" :type="statusTagType(row.match_status)">
              {{ statusLabel(row.match_status) }}
            </el-tag>
          </template>
        </el-table-column>

        <el-table-column label="操作" width="330" align="right">
          <template #default="{ row }">
            <div class="table-actions">
              <el-button text bg size="small" :icon="InfoFilled" @click="openDetail(row)">详情</el-button>
              <el-button type="primary" text bg size="small" @click="openReidentify(row)">重新匹配</el-button>
              <el-button v-if="row.match_status === 'unmatched'" type="info" text bg size="small" @click="markLocal(row)">
                无需匹配
              </el-button>
              <el-button text bg size="small" @click="openEdit(row)">编辑</el-button>
            </div>
          </template>
        </el-table-column>
      </el-table>

      <!-- Persons Grid / Table -->
      <div v-else v-loading="loading">
        <el-empty v-if="persons.length === 0" description="暂无演职员数据（刮削电影或剧集后会自动入库）" />
        <el-row v-else :gutter="14">
          <el-col v-for="p in persons" :key="p.id" :xs="12" :sm="8" :md="6" :lg="4" style="margin-bottom: 14px;">
            <el-card
              shadow="hover"
              style="cursor: pointer; border-radius: 12px;"
              :body-style="{ padding: '12px', textAlign: 'center' }"
              @click="openPersonDetail(p.id)"
            >
              <el-avatar :size="72" :src="p.profile_path ? imageUrl(p.profile_path, 'thumb') : undefined" style="margin-bottom: 8px;">
                <el-icon :size="28"><User /></el-icon>
              </el-avatar>
              <div style="font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis;">{{ p.name }}</div>
              <div class="muted" style="white-space: nowrap; overflow: hidden; text-overflow: ellipsis;">{{ p.original_name || '-' }}</div>
              <el-tag size="small" type="info" style="margin-top: 6px;">{{ p.media_count || 0 }} 部作品</el-tag>
            </el-card>
          </el-col>
        </el-row>
      </div>

      <div v-if="total > 0" class="table-footer">
        <span class="muted tabular">共 {{ total }} 条记录</span>
        <el-pagination
          v-model:current-page="page"
          v-model:page-size="pageSize"
          :total="total"
          :page-sizes="[20, 48, 100]"
          size="small"
          layout="sizes, prev, pager, next"
          @current-change="load"
          @size-change="onSearch"
        />
      </div>
    </el-card>

    <!-- Media Detail Drawer (Backdrop, Poster, Genres, Collection, Credits, Sources/Streams) -->
    <el-drawer v-model="detailVisible" title="媒体详情" size="62%" destroy-on-close>
      <div v-loading="detailLoading" style="min-height: 240px;">
        <template v-if="detail">
          <!-- Backdrop Banner + Poster + Core Metadata -->
          <div
            class="sub-box"
            :style="detail.item.backdrop_path ? {
              backgroundImage: `linear-gradient(to right, rgba(14,14,16,0.96), rgba(14,14,16,0.75)), url(${imageUrl(detail.item.backdrop_path, 'medium')})`,
              backgroundSize: 'cover',
              backgroundPosition: 'center',
            } : {}"
            style="padding: 18px; display: flex; gap: 18px; align-items: flex-start; flex-wrap: wrap;"
          >
            <el-image
              v-if="detail.item.poster_path"
              :src="imageUrl(detail.item.poster_path, 'medium')"
              :preview-src-list="[imageUrl(detail.item.poster_path, 'orig')]"
              fit="cover"
              style="width: 136px; height: 200px; border-radius: 10px; flex-shrink: 0; box-shadow: 0 10px 25px rgba(0,0,0,0.45);"
            />
            <div
              v-else
              style="width: 136px; height: 200px; border-radius: 10px; background: rgba(148,163,184,0.12); display: grid; place-items: center; flex-shrink: 0;"
            >
              <el-icon :size="36" color="#64748b"><Picture /></el-icon>
            </div>

            <div style="flex: 1; min-width: 240px;">
              <div style="display: flex; align-items: center; gap: 10px; flex-wrap: wrap;">
                <h3 style="margin: 0; font-size: 20px;">{{ detail.item.title }}</h3>
                <el-tag v-if="detail.item.rating" type="warning" size="small">★ {{ detail.item.rating.toFixed(1) }}</el-tag>
                <el-tag v-if="detail.item.tmdb_id" type="primary" size="small">TMDB #{{ detail.item.tmdb_id }}</el-tag>
                <el-tag v-if="detail.item.imdb_id" type="info" size="small">{{ detail.item.imdb_id }}</el-tag>
              </div>
              <div v-if="detail.item.original_title" class="muted" style="margin-top: 4px;">
                {{ detail.item.original_title }} · {{ detail.item.release_date || detail.item.year || '-' }}
              </div>
              <div v-if="detail.item.tagline" style="color: #a1a1a6; font-style: italic; margin-top: 8px; font-size: 13px;">
                “{{ detail.item.tagline }}”
              </div>
              <p style="margin: 10px 0; color: #cbd5e1; font-size: 13px; line-height: 1.65;">
                {{ detail.item.overview || '暂无简介' }}
              </p>

              <div style="display: flex; flex-wrap: wrap; gap: 6px; margin-top: 8px;">
                <el-tag v-for="g in (detail.genres || [])" :key="g.id" size="small">{{ g.name }}</el-tag>
                <el-tag v-if="detail.collection" size="small" type="success">合集：{{ detail.collection.name }}</el-tag>
              </div>
            </div>
          </div>

          <!-- Credits (Cast & Crew) -->
          <div style="margin-top: 18px;">
            <h4 style="margin: 0 0 10px; display: flex; align-items: center; gap: 6px;">
              <el-icon><User /></el-icon>
              <span>演职员表 ({{ (detail.credits || []).length }})</span>
            </h4>
            <el-empty v-if="!detail.credits || detail.credits.length === 0" description="暂无演职员信息" :image-size="48" />
            <div v-else style="display: flex; gap: 12px; overflow-x: auto; padding-bottom: 8px;">
              <div
                v-for="c in detail.credits"
                :key="c.id"
                class="sub-box"
                style="width: 112px; flex-shrink: 0; padding: 10px 8px; text-align: center; cursor: pointer; margin-bottom: 0;"
                @click="c.person && openPersonDetail(c.person.id)"
              >
                <el-avatar
                  :size="56"
                  :src="c.person?.profile_path ? imageUrl(c.person.profile_path, 'thumb') : undefined"
                  style="margin-bottom: 6px;"
                >
                  <el-icon><User /></el-icon>
                </el-avatar>
                <div style="font-size: 12px; font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis;">
                  {{ c.person?.name || '-' }}
                </div>
                <div class="muted" style="white-space: nowrap; overflow: hidden; text-overflow: ellipsis;">
                  {{ c.character_name || creditLabel(c.credit_type) }}
                </div>
              </div>
            </div>
          </div>

          <!-- Physical Sources & Streams -->
          <div v-if="detail.sources && detail.sources.length > 0" style="margin-top: 18px;">
            <h4 style="margin: 0 0 10px; display: flex; align-items: center; gap: 6px;">
              <el-icon><Film /></el-icon>
              <span>媒体源文件与流信息 ({{ detail.sources.length }})</span>
            </h4>
            <el-table :data="detail.sources" size="small">
              <el-table-column label="文件路径" min-width="220">
                <template #default="{ row }">
                  <div class="mono">{{ row.rel_path }}</div>
                  <div v-if="row.streams && row.streams.length > 0" style="display: flex; flex-wrap: wrap; gap: 4px; margin-top: 4px;">
                    <el-tag
                      v-for="st in row.streams"
                      :key="st.id"
                      size="small"
                      :type="st.is_external ? 'warning' : 'info'"
                    >
                      {{ streamTypeLabel(st.stream_type) }}: {{ st.codec }}{{ st.language ? ` (${st.language})` : '' }}{{ st.is_external ? ' [外挂]' : '' }}
                    </el-tag>
                  </div>
                </template>
              </el-table-column>
              <el-table-column label="类型 / 角色" width="150">
                <template #default="{ row }">
                  <el-tag size="small">{{ sourceTypeLabel(row.source_type) }}</el-tag>
                  <el-tag size="small" :type="row.source_role === 'main' ? 'success' : 'info'" style="margin-left: 4px;">
                    {{ sourceRoleLabel(row.source_role) }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column label="规格" width="160">
                <template #default="{ row }">
                  <span v-if="row.width > 0">{{ row.width }}×{{ row.height }} {{ row.video_codec }} {{ row.hdr_type }}</span>
                  <span v-else class="muted">未探测</span>
                </template>
              </el-table-column>
              <el-table-column label="体积" width="90" align="right">
                <template #default="{ row }">{{ formatBytes(row.file_size) }}</template>
              </el-table-column>
            </el-table>
          </div>

          <!-- Series Seasons & Episodes -->
          <div v-if="detail.item.item_type === 'series' && detail.children && detail.children.length > 0" style="margin-top: 18px;">
            <h4 style="margin: 0 0 10px;">分季与剧集</h4>
            <el-collapse>
              <el-collapse-item v-for="season in detail.children" :key="season.id" :title="`${season.title}（第 ${season.season_number} 季）`">
                <el-table :data="seasonChildren[season.id] || []" size="small" empty-text="加载剧集中…">
                  <el-table-column label="集" width="70">
                    <template #default="{ row }">E{{ String(row.episode_number).padStart(2, '0') }}</template>
                  </el-table-column>
                  <el-table-column prop="title" label="标题" min-width="180" />
                  <el-table-column prop="release_date" label="播出日期" width="110" />
                  <el-table-column label="操作" width="100" align="right">
                    <template #default="{ row }">
                      <el-button text bg size="small" @click="openDetail(row)">查看源</el-button>
                    </template>
                  </el-table-column>
                </el-table>
              </el-collapse-item>
            </el-collapse>
          </div>
        </template>
      </div>
    </el-drawer>

    <!-- Person Detail Dialog -->
    <el-dialog v-model="personDialogVisible" title="演职员详情" width="680px">
      <div v-loading="personLoading" style="min-height: 160px;">
        <template v-if="activePerson">
          <div style="display: flex; gap: 18px; align-items: flex-start; margin-bottom: 16px;">
            <el-avatar
              :size="88"
              :src="activePerson.profile_path ? imageUrl(activePerson.profile_path, 'medium') : undefined"
              style="flex-shrink: 0;"
            >
              <el-icon :size="36"><User /></el-icon>
            </el-avatar>
            <div style="flex: 1;">
              <div style="display: flex; justify-content: space-between; align-items: center; gap: 10px;">
                <div>
                  <h3 style="margin: 0;">{{ activePerson.name }}</h3>
                  <div class="muted">
                    {{ activePerson.original_name || '-' }} · TMDB #{{ activePerson.tmdb_person_id }}
                  </div>
                </div>
                <el-button size="small" type="primary" :icon="Refresh" :loading="personRefreshing" @click="refreshPersonInfo">
                  同步 TMDB 资料
                </el-button>
              </div>
              <div class="muted" style="margin-top: 6px;">
                出生日期：{{ activePerson.birthday || '未知' }} · 出生地：{{ activePerson.place_of_birth || '未知' }}
              </div>
              <p style="margin: 8px 0 0; font-size: 13px; color: #cbd5e1; max-height: 120px; overflow-y: auto;">
                {{ activePerson.biography || '暂无个人简介，可点击右上角「同步 TMDB 资料」拉取完整信息' }}
              </p>
            </div>
          </div>

          <h4 style="margin: 0 0 10px;">库内参演作品 ({{ personWorks.length }})</h4>
          <el-table :data="personWorks" size="small" max-height="240" empty-text="当前权限范围内暂无关联作品">
            <el-table-column label="海报" width="60">
              <template #default="{ row }">
                <el-image
                  v-if="row.poster_path"
                  :src="imageUrl(row.poster_path, 'thumb')"
                  fit="cover"
                  style="width: 36px; height: 52px; border-radius: 4px;"
                />
              </template>
            </el-table-column>
            <el-table-column prop="title" label="标题" min-width="180" />
            <el-table-column prop="year" label="年份" width="80" />
            <el-table-column label="操作" width="90" align="right">
              <template #default="{ row }">
                <el-button text bg size="small" @click="personDialogVisible = false; openDetail(row)">查看</el-button>
              </template>
            </el-table-column>
          </el-table>
        </template>
      </div>
    </el-dialog>

    <!-- Reidentify Dialog (TMDB / MetaTube) -->
    <el-dialog :model-value="Boolean(activeItem)" :title="`重新匹配元数据：${activeItem?.title || ''}`" width="760px" :close-on-click-modal="!bindingTarget" @close="activeItem = null; bindingTarget = null">
      <div style="display: flex; gap: 10px; margin-bottom: 14px; align-items: center; flex-wrap: wrap;">
        <el-radio-group v-model="searchSource" size="small">
          <el-radio-button value="tmdb">TMDB</el-radio-button>
          <el-radio-button value="metatube" :disabled="activeItem?.item_type !== 'movie'">MetaTube (番号)</el-radio-button>
        </el-radio-group>
        <el-select v-if="searchSource === 'tmdb'" v-model="tmdbType" style="width: 120px;">
          <el-option label="电影" value="movie" />
          <el-option label="剧集 / 动漫" value="tv" />
        </el-select>
        <el-input v-model="tmdbQuery" :placeholder="searchSource === 'metatube' ? '输入番号，如 SONE-979' : '输入片名关键词'" style="flex: 1; min-width: 180px;" @keyup.enter="doReidentifySearch" />
        <el-input-number v-if="searchSource === 'tmdb'" v-model="tmdbYear" placeholder="年份" :controls="false" style="width: 90px;" />
        <el-checkbox v-if="searchSource === 'tmdb'" v-model="tmdbIncludeAdult">包含成人内容</el-checkbox>
        <el-button type="primary" :loading="searching" @click="doReidentifySearch">
          {{ searchSource === 'metatube' ? '搜索 MetaTube' : '搜索 TMDB' }}
        </el-button>
        <el-button v-if="searchSource === 'metatube'" text size="small" @click="activeItem = null; router.push('/audit?tab=metatube')">
          查看日志
        </el-button>
      </div>

      <el-table v-if="searchSource === 'tmdb'" :data="tmdbResults" empty-text="输入片名并点击「搜索 TMDB」" max-height="360">
        <el-table-column label="海报" width="70">
          <template #default="{ row }">
            <el-image
              v-if="row.poster_path"
              :src="tmdbPreviewUrl(row.poster_path)"
              fit="cover"
              style="width: 44px; height: 64px; border-radius: 4px;"
            />
          </template>
        </el-table-column>
        <el-table-column label="标题" min-width="240">
          <template #default="{ row }">
            <div style="font-weight: 600;">{{ row.title }} <span class="muted">({{ row.year || '-' }})</span></div>
            <div class="muted">{{ row.original_title }}</div>
            <div class="muted" style="display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden;">
              {{ row.overview }}
            </div>
          </template>
        </el-table-column>
        <el-table-column prop="tmdb_id" label="TMDB ID" width="100" />
        <el-table-column label="操作" width="110" align="right">
          <template #default="{ row }">
            <el-button
              type="primary"
              text
              bg
              size="small"
              :loading="bindingTarget === `tmdb:${row.tmdb_id}`"
              :disabled="bindingTarget !== null && bindingTarget !== `tmdb:${row.tmdb_id}`"
              @click="bindTMDB(row.tmdb_id)"
            >绑定此条目</el-button>
          </template>
        </el-table-column>
      </el-table>

      <el-table v-else :data="mtResults" empty-text="输入番号并点击「搜索 MetaTube」" max-height="360">
        <el-table-column label="封面" width="90">
          <template #default="{ row }">
            <el-image
              v-if="row.thumb_url || row.cover_url"
              :src="metatubePreviewUrl(row.provider_id, row.thumb_url || row.cover_url)"
              fit="cover"
              style="width: 72px; height: 50px; border-radius: 4px;"
            />
          </template>
        </el-table-column>
        <el-table-column label="番号 / 标题" min-width="240">
          <template #default="{ row }">
            <div style="display: flex; align-items: center; gap: 6px; flex-wrap: wrap;">
              <el-tag size="small" type="warning">{{ row.provider }}</el-tag>
              <span class="mono" style="font-weight: 600;">{{ row.number }}</span>
              <span class="muted">{{ row.release_date || row.year || '-' }}</span>
            </div>
            <div style="margin-top: 4px;">{{ row.title }}</div>
            <div v-if="row.actors && row.actors.length > 0" class="muted">演员：{{ row.actors.join('、') }}</div>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="120" align="right">
          <template #default="{ row }">
            <el-button
              type="primary"
              text
              bg
              size="small"
              :loading="bindingTarget === `mt:${row.provider_id}`"
              :disabled="bindingTarget !== null && bindingTarget !== `mt:${row.provider_id}`"
              @click="bindMetaTube(row.provider_id)"
            >绑定此条目</el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-dialog>

    <!-- Manual Edit Dialog -->
    <el-dialog :model-value="Boolean(editItem)" :title="`编辑元数据：${editItem?.title || ''}`" width="620px" @close="editItem = null">
      <el-form label-position="top">
        <el-form-item label="标题">
          <el-input v-model="editForm.title" />
        </el-form-item>
        <el-form-item label="原标题">
          <el-input v-model="editForm.original_title" />
        </el-form-item>
        <el-row :gutter="12">
          <el-col :span="10">
            <el-form-item label="年份">
              <el-input-number v-model="editForm.year" :min="0" style="width: 100%;" />
            </el-form-item>
          </el-col>
          <el-col :span="14">
            <el-form-item label="发行日期">
              <el-input v-model="editForm.release_date" placeholder="YYYY-MM-DD" />
            </el-form-item>
          </el-col>
        </el-row>
        <el-form-item label="简介">
          <el-input v-model="editForm.overview" type="textarea" :rows="4" />
        </el-form-item>
        <el-form-item label="自定义封面">
          <div style="display: flex; align-items: center; gap: 14px;">
            <el-image
              v-if="editItem?.poster_path"
              :src="imageUrl(editItem.poster_path, 'thumb')"
              fit="cover"
              style="width: 48px; height: 68px; border-radius: 6px;"
            />
            <label style="cursor: pointer;">
              <input type="file" accept="image/*" style="display: none;" @change="onPosterFileChange" />
              <span class="el-button el-button--small">上传封面图片</span>
            </label>
          </div>
        </el-form-item>
        <el-form-item label="锁定字段（定时重扫时不覆盖已勾选字段）">
          <el-checkbox-group v-model="editForm.locked_fields">
            <el-checkbox v-for="opt in lockOptions" :key="opt.key" :value="opt.key" border size="small">
              {{ opt.label }}
            </el-checkbox>
          </el-checkbox-group>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="editItem = null">取消</el-button>
        <el-button type="primary" @click="saveEdit">保存并应用锁定</el-button>
      </template>
    </el-dialog>
  </div>
</template>
