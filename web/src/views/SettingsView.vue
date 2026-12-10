<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Connection, Check, Delete, Edit, Document } from '@element-plus/icons-vue'
import { api } from '../api/client'

const router = useRouter()

const form = ref({
  tmdb_api_key: '',
  tmdb_proxy_url: '',
  tmdb_api_base_url: 'https://api.themoviedb.org/3',
  tmdb_image_base_url: 'https://image.tmdb.org/t/p',
  tmdb_include_adult: false,
  metatube_enabled: true,
  metatube_proxy_url: '',
  watched_threshold: '0.90',
  qb_enabled: false,
  qb_url: '',
  qb_username: '',
  qb_password: '',
  qb_default_save_path: '',
  qb_poll_interval_sec: '10',
})

const keyConfigured = ref(false)
const keyHint = ref('')
const editingKey = ref(false)
const qbPassConfigured = ref(false)
const qbPassHint = ref('')
const editingQBPass = ref(false)
const saving = ref(false)
const testing = ref(false)
const testingMT = ref(false)
const testingQB = ref(false)
const qbTestResult = ref<{ version: string; categories: string[] } | null>(null)
const testMTQuery = ref('SONE-979')
const mtTestSummary = ref<{
  ok: boolean
  query: string
  results: number
  providers_total: number
  hit_providers: number
  error_providers: number
  providers: Array<{ provider: string; status: string; hits: number; duration_ms: number; error?: string }>
} | null>(null)

function applySettingsResponse(s: Record<string, string>) {
  keyConfigured.value = s.tmdb_api_key_configured === 'true'
  keyHint.value = s.tmdb_api_key_hint || ''
  editingKey.value = !keyConfigured.value
  qbPassConfigured.value = s.qb_password_configured === 'true'
  qbPassHint.value = s.qb_password_hint || ''
  editingQBPass.value = !qbPassConfigured.value
  form.value = {
    tmdb_api_key: '', // never store raw secret in browser state
    tmdb_proxy_url: s.tmdb_proxy_url || '',
    tmdb_api_base_url: s.tmdb_api_base_url || 'https://api.themoviedb.org/3',
    tmdb_image_base_url: s.tmdb_image_base_url || 'https://image.tmdb.org/t/p',
    tmdb_include_adult: s.tmdb_include_adult === 'true',
    metatube_enabled: s.metatube_enabled !== 'false',
    metatube_proxy_url: s.metatube_proxy_url || '',
    watched_threshold: s.watched_threshold || '0.90',
    qb_enabled: s.qb_enabled === 'true',
    qb_url: s.qb_url || '',
    qb_username: s.qb_username || '',
    qb_password: '',
    qb_default_save_path: s.qb_default_save_path || '',
    qb_poll_interval_sec: s.qb_poll_interval_sec || '10',
  }
}

onMounted(async () => {
  try {
    const s = await api.getSettings()
    applySettingsResponse(s)
  } catch (e: any) {
    ElMessage.error(e.message)
  }
})

async function save() {
  saving.value = true
  try {
    const payload: Record<string, string> = {
      tmdb_proxy_url: form.value.tmdb_proxy_url,
      tmdb_api_base_url: form.value.tmdb_api_base_url,
      tmdb_image_base_url: form.value.tmdb_image_base_url,
      tmdb_include_adult: form.value.tmdb_include_adult ? 'true' : 'false',
      metatube_enabled: form.value.metatube_enabled ? 'true' : 'false',
      metatube_proxy_url: form.value.metatube_proxy_url,
      watched_threshold: form.value.watched_threshold,
      qb_enabled: form.value.qb_enabled ? 'true' : 'false',
      qb_url: form.value.qb_url.trim(),
      qb_username: form.value.qb_username.trim(),
      qb_default_save_path: form.value.qb_default_save_path.trim(),
      qb_poll_interval_sec: String(form.value.qb_poll_interval_sec || '10').trim(),
    }
    if (form.value.tmdb_api_key.trim()) {
      payload.tmdb_api_key = form.value.tmdb_api_key.trim()
    }
    if (form.value.qb_password) {
      payload.qb_password = form.value.qb_password
    }
    const res = await api.updateSettings(payload)
    applySettingsResponse(res)
    ElMessage.success('配置已保存并热加载')
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    saving.value = false
  }
}

async function clearQBPassword() {
  saving.value = true
  try {
    const res = await api.updateSettings({ clear_qb_password: 'true' })
    applySettingsResponse(res)
    ElMessage.success('已清除保存的 qBittorrent 密码')
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    saving.value = false
  }
}

async function testQB() {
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

async function clearKey() {
  saving.value = true
  try {
    const res = await api.updateSettings({ clear_tmdb_api_key: 'true' })
    applySettingsResponse(res)
    ElMessage.success('已清除保存的 TMDB 密钥')
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    saving.value = false
  }
}

async function testTMDB() {
  testing.value = true
  try {
    const res = await api.testTMDB()
    ElMessage.success(`TMDB 连通成功！测试搜索返回 ${res.results} 条记录`)
  } catch (e: any) {
    ElMessage.error(`TMDB 测试失败：${e.message}`)
  } finally {
    testing.value = false
  }
}

async function testMetaTube() {
  testingMT.value = true
  mtTestSummary.value = null
  try {
    const res = await api.testMetaTube(testMTQuery.value.trim() || 'SONE-979')
    mtTestSummary.value = res
    if (res.results > 0) {
      ElMessage.success(`MetaTube 连通成功！「${res.query}」返回 ${res.results} 条（${res.hit_providers} 个源命中）`)
    } else {
      ElMessage.warning(`MetaTube 未命中结果（${res.error_providers} 个数据源异常，可在下方或日志页查看明细）`)
    }
  } catch (e: any) {
    ElMessage.error(`MetaTube 测试失败：${e.message}`)
  } finally {
    testingMT.value = false
  }
}
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h2>系统与刮削设置</h2>
        <p>配置 TMDB 凭据、网络代理或反代加速地址，保存后立即生效</p>
      </div>
    </div>

    <el-card class="section-card" style="max-width: 780px;">
      <template #header>
        <div style="display: flex; justify-content: space-between; align-items: center;">
          <span style="font-weight: 600;">TMDB 刮削配置（默认 zh-CN 优先，缺失回退 en-US）</span>
          <el-tag :type="keyConfigured ? 'success' : 'warning'" effect="dark" size="small">
            {{ keyConfigured ? '✓ TMDB 密钥已配置' : '未配置 TMDB 密钥' }}
          </el-tag>
        </div>
      </template>

      <el-form label-position="top" @submit.prevent="save">
        <el-form-item label="TMDB API Key (v3) 或 Read Access Token (v4)">
          <!-- Configured masked view -->
          <div v-if="keyConfigured && !editingKey" style="display: flex; gap: 8px; width: 100%; align-items: center;">
            <el-input :model-value="keyHint" readonly class="mono">
              <template #prefix>
                <el-tag type="success" size="small" effect="dark" style="margin-right: 6px;">已配置</el-tag>
              </template>
            </el-input>
            <el-button :icon="Edit" @click="editingKey = true">更换密钥</el-button>
            <el-button type="danger" text bg :icon="Delete" @click="clearKey">清除</el-button>
          </div>

          <!-- Edit / initial input view -->
          <div v-else style="display: flex; gap: 8px; width: 100%; align-items: center;">
            <el-input
              v-model="form.tmdb_api_key"
              type="password"
              show-password
              :placeholder="keyConfigured ? '输入新密钥后点击下方「保存配置」覆盖原密钥' : '未配置密钥，请填写 TMDB API Key (v3) 或 Read Access Token (v4)'"
            >
              <template v-if="!keyConfigured" #prefix>
                <el-tag type="warning" size="small" effect="dark" style="margin-right: 6px;">未配置</el-tag>
              </template>
            </el-input>
            <el-button v-if="keyConfigured" @click="editingKey = false; form.tmdb_api_key = ''">取消</el-button>
          </div>
        </el-form-item>

        <el-form-item label="网络代理地址（支持 http:// / https:// / socks5://）">
          <el-input v-model="form.tmdb_proxy_url" placeholder="例如：http://127.0.0.1:7890 或 socks5://127.0.0.1:7891" />
        </el-form-item>

        <el-row :gutter="14">
          <el-col :xs="24" :md="12">
            <el-form-item label="TMDB API Base URL（v4 Token 也请保留 /3）">
              <el-input v-model="form.tmdb_api_base_url" />
            </el-form-item>
          </el-col>
          <el-col :xs="24" :md="12">
            <el-form-item label="TMDB Image Base URL">
              <el-input v-model="form.tmdb_image_base_url" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-form-item label="自动标记「已看」播放进度阈值（0.1 ~ 1.0）" style="max-width: 260px;">
          <el-input v-model="form.watched_threshold" />
        </el-form-item>

        <el-form-item label="成人内容检索（TMDB）">
          <div style="display: flex; align-items: center; gap: 12px; flex-wrap: wrap;">
            <el-switch v-model="form.tmdb_include_adult" active-text="允许检索 TMDB 成人条目" />
            <span class="muted">对应 TMDB include_adult 参数</span>
          </div>
        </el-form-item>

        <el-divider content-position="left">内置 MetaTube 番号刮削引擎（单容器内嵌，无需额外部署容器）</el-divider>

        <el-form-item label="启用 MetaTube 自动识别番号">
          <div style="display: flex; align-items: center; gap: 12px; flex-wrap: wrap;">
            <el-switch v-model="form.metatube_enabled" active-text="命中番号格式时优先通过内置 MetaTube 刮削（DMM / JavBus / Jav321 / FC2 等）" />
          </div>
        </el-form-item>

        <el-form-item label="MetaTube 网络代理地址（留空则自动复用上方 TMDB 网络代理）">
          <el-input v-model="form.metatube_proxy_url" placeholder="例如：http://127.0.0.1:7890 或 socks5://127.0.0.1:7891（留空复用上方代理）" />
        </el-form-item>

        <el-form-item label="MetaTube 连通性测试与日志">
          <div style="display: flex; gap: 8px; width: 100%; align-items: center; flex-wrap: wrap;">
            <el-input v-model="testMTQuery" placeholder="测试番号，如 SONE-979" style="width: 180px;" />
            <el-button :loading="testingMT" :icon="Connection" @click="testMetaTube">测试 MetaTube 连通性</el-button>
            <el-button :icon="Document" @click="router.push('/audit?tab=metatube')">查看 MetaTube 日志</el-button>
          </div>
          <div v-if="mtTestSummary" class="sub-box" style="margin-top: 10px; margin-bottom: 0; padding: 10px 12px; width: 100%;">
            <div style="margin-bottom: 8px; font-size: 13px;">
              测试番号 <span class="mono">{{ mtTestSummary.query }}</span>：返回 <strong>{{ mtTestSummary.results }}</strong> 条，
              命中数据源 <strong>{{ mtTestSummary.hit_providers }}</strong> / {{ mtTestSummary.providers_total }}，
              异常数据源 <strong :style="{ color: mtTestSummary.error_providers > 0 ? '#f87171' : '#4ade80' }">{{ mtTestSummary.error_providers }}</strong>
            </div>
            <div style="display: flex; flex-wrap: wrap; gap: 6px;">
              <el-tag
                v-for="p in mtTestSummary.providers"
                :key="p.provider"
                size="small"
                :type="p.status === 'hit' ? 'success' : p.status === 'error' ? 'danger' : 'info'"
                :title="p.error || `${p.duration_ms}ms`"
              >
                {{ p.provider }} ({{ p.status === 'hit' ? `${p.hits}条` : p.status === 'error' ? '异常' : '无' }}, {{ p.duration_ms }}ms)
              </el-tag>
            </div>
          </div>
        </el-form-item>

        <el-divider content-position="left">qBittorrent 下载器联动配置（PT RSS 订阅与自动入库）</el-divider>

        <el-form-item label="启用 qBittorrent 下载联动">
          <div style="display: flex; align-items: center; gap: 12px; flex-wrap: wrap;">
            <el-switch v-model="form.qb_enabled" active-text="启用自动推种、下载进度监听与完成后自动扫库" />
          </div>
        </el-form-item>

        <el-row :gutter="14">
          <el-col :xs="24" :md="16">
            <el-form-item label="qBittorrent WebUI 地址">
              <el-input v-model="form.qb_url" placeholder="例如：http://127.0.0.1:8080 或 http://qbittorrent:8080" />
            </el-form-item>
          </el-col>
          <el-col :xs="24" :md="8">
            <el-form-item label="状态轮询间隔（秒，5 ~ 300）">
              <el-input v-model="form.qb_poll_interval_sec" />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="14">
          <el-col :xs="24" :md="10">
            <el-form-item label="WebUI 用户名（免密网段可留空）">
              <el-input v-model="form.qb_username" placeholder="admin" />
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
                  v-model="form.qb_password"
                  type="password"
                  show-password
                  :placeholder="qbPassConfigured ? '输入新密码后点击下方「保存配置」覆盖原密码' : 'WebUI 登录密码（免密网段可留空）'"
                />
                <el-button v-if="qbPassConfigured" @click="editingQBPass = false; form.qb_password = ''">取消</el-button>
              </div>
            </el-form-item>
          </el-col>
        </el-row>

        <el-form-item label="默认下载保存路径（可选，不填则使用 qBittorrent 分类默认路径）">
          <el-input v-model="form.qb_default_save_path" placeholder="例如：/downloads（填 qBittorrent 视角内的路径）" />
        </el-form-item>

        <div v-if="qbTestResult" class="sub-box" style="margin-bottom: 12px; padding: 10px 12px;">
          <div style="font-size: 13px;">
            qBittorrent 版本：<strong class="mono">{{ qbTestResult.version }}</strong>，
            已有分类：<span class="mono">{{ qbTestResult.categories.length ? qbTestResult.categories.join(', ') : '(暂无分类)' }}</span>
          </div>
        </div>

        <div style="display: flex; gap: 10px; margin-top: 8px; flex-wrap: wrap;">
          <el-button type="primary" native-type="submit" :loading="saving" :icon="Check">保存配置</el-button>
          <el-button :loading="testing" :icon="Connection" @click="testTMDB">测试 TMDB 连通性</el-button>
          <el-button :loading="testingQB" :icon="Connection" @click="testQB">测试 qBittorrent 连通性</el-button>
          <el-button @click="router.push('/downloads')">打开 RSS 与下载管理</el-button>
        </div>
      </el-form>
    </el-card>
  </div>
</template>
