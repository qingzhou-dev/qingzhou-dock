<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Connection, Check, Delete, Edit } from '@element-plus/icons-vue'
import { api } from '../api/client'

const form = ref({
  tmdb_api_key: '',
  tmdb_proxy_url: '',
  tmdb_api_base_url: 'https://api.themoviedb.org/3',
  tmdb_image_base_url: 'https://image.tmdb.org/t/p',
  tmdb_include_adult: false,
  metatube_enabled: true,
  metatube_proxy_url: '',
  watched_threshold: '0.90',
})

const keyConfigured = ref(false)
const keyHint = ref('')
const editingKey = ref(false)
const saving = ref(false)
const testing = ref(false)

function applySettingsResponse(s: Record<string, string>) {
  keyConfigured.value = s.tmdb_api_key_configured === 'true'
  keyHint.value = s.tmdb_api_key_hint || ''
  editingKey.value = !keyConfigured.value
  form.value = {
    tmdb_api_key: '', // never store raw secret in browser state
    tmdb_proxy_url: s.tmdb_proxy_url || '',
    tmdb_api_base_url: s.tmdb_api_base_url || 'https://api.themoviedb.org/3',
    tmdb_image_base_url: s.tmdb_image_base_url || 'https://image.tmdb.org/t/p',
    tmdb_include_adult: s.tmdb_include_adult === 'true',
    metatube_enabled: s.metatube_enabled !== 'false',
    metatube_proxy_url: s.metatube_proxy_url || '',
    watched_threshold: s.watched_threshold || '0.90',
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
    }
    if (form.value.tmdb_api_key.trim()) {
      payload.tmdb_api_key = form.value.tmdb_api_key.trim()
    }
    const res = await api.updateSettings(payload)
    applySettingsResponse(res)
    ElMessage.success('配置已保存并热加载到刮削引擎')
  } catch (e: any) {
    ElMessage.error(e.message)
  } finally {
    saving.value = false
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

        <div style="display: flex; gap: 10px; margin-top: 8px;">
          <el-button type="primary" native-type="submit" :loading="saving" :icon="Check">保存配置</el-button>
          <el-button :loading="testing" :icon="Connection" @click="testTMDB">测试 TMDB 连通性</el-button>
        </div>
      </el-form>
    </el-card>
  </div>
</template>
