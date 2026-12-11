<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Lock, User as UserIcon } from '@element-plus/icons-vue'
import { api, setToken } from '../api/client'

const router = useRouter()
const needsSetup = ref(false)
const username = ref('')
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
  <div class="login-stage">
    <div class="login-orb login-orb--a" />
    <div class="login-orb login-orb--b" />

    <el-card class="login-card">
      <div style="display: flex; align-items: center; gap: 14px; margin-bottom: 24px;">
        <div class="brand-logo" style="width: 50px; height: 50px; border-radius: 14px;">
          <img src="/logo.png" alt="QingZhou Dock" class="brand-logo-img" />
        </div>
        <div>
          <h2 style="margin: 0; font-size: 20px; font-weight: 700; letter-spacing: -0.02em;">QingZhou Dock</h2>
          <div class="muted" style="margin-top: 3px; font-size: 13px;">
            {{ needsSetup ? '首次启动：请创建管理员账号' : '私有媒体库服务端管理控制台' }}
          </div>
        </div>
      </div>

      <el-form label-position="top" @submit.prevent="submit">
        <el-form-item label="用户名">
          <el-input v-model="username" placeholder="请输入用户名" size="large" :prefix-icon="UserIcon" />
        </el-form-item>
        <el-form-item label="密码">
          <el-input
            v-model="password"
            type="password"
            show-password
            placeholder="至少 6 位字符"
            size="large"
            :prefix-icon="Lock"
          />
        </el-form-item>
        <el-button
          type="primary"
          native-type="submit"
          :loading="loading"
          size="large"
          style="width: 100%; margin-top: 8px; height: 42px;"
        >
          {{ needsSetup ? '初始化管理员并进入' : '进入控制台' }}
        </el-button>
      </el-form>

      <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" style="margin-top: 16px;" />
    </el-card>
  </div>
</template>

<style scoped>
.login-stage {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  position: relative;
  overflow: hidden;
}

.login-orb {
  position: absolute;
  border-radius: 50%;
  filter: blur(80px);
  pointer-events: none;
  opacity: 0.42;
}

.login-orb--a {
  width: 360px;
  height: 360px;
  background: rgba(255, 255, 255, 0.14);
  top: 12%;
  left: 18%;
}

.login-orb--b {
  width: 320px;
  height: 320px;
  background: rgba(10, 132, 255, 0.16);
  bottom: 14%;
  right: 18%;
}

.login-card {
  width: 100%;
  max-width: 416px;
  position: relative;
  z-index: 1;
  border-radius: 20px !important;
  box-shadow: 0 28px 70px rgba(0, 0, 0, 0.58), inset 0 1px 0 rgba(255, 255, 255, 0.06) !important;
}
</style>
