<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { VideoPlay } from '@element-plus/icons-vue'
import { api, setToken } from '../api/client'

const router = useRouter()
const needsSetup = ref(false)
const username = ref('admin')
const password = ref('')
const error = ref('')
const loading = ref(false)

onMounted(async () => {
  try {
    const res = await api.authStatus()
    needsSetup.value = res.needs_setup
  } catch (e: any) {
    error.value = e.message
  }
})

async function submit() {
  error.value = ''
  loading.value = true
  try {
    const res = needsSetup.value
      ? await api.setup(username.value, password.value)
      : await api.login(username.value, password.value)
    setToken(res.access_token)
    router.push('/')
  } catch (e: any) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div style="min-height: 100vh; display: flex; align-items: center; justify-content: center; padding: 20px;">
    <el-card style="width: 400px; border-radius: 16px;">
      <div style="display: flex; align-items: center; gap: 12px; margin-bottom: 20px;">
        <div class="brand-logo" style="width: 42px; height: 42px;">
          <el-icon :size="20"><VideoPlay /></el-icon>
        </div>
        <div>
          <h2 style="margin: 0; font-size: 18px;">QingZhou Dock</h2>
          <div class="muted">{{ needsSetup ? '首次启动：请创建管理员账号' : '登录媒体库管理后台' }}</div>
        </div>
      </div>

      <el-form label-position="top" @submit.prevent="submit">
        <el-form-item label="用户名">
          <el-input v-model="username" placeholder="请输入用户名" size="large" />
        </el-form-item>
        <el-form-item label="密码">
          <el-input v-model="password" type="password" show-password placeholder="至少 6 位字符" size="large" />
        </el-form-item>
        <el-button type="primary" native-type="submit" :loading="loading" size="large" style="width: 100%; margin-top: 6px;">
          {{ needsSetup ? '初始化管理员并进入' : '登录' }}
        </el-button>
      </el-form>

      <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" style="margin-top: 14px;" />
    </el-card>
  </div>
</template>
