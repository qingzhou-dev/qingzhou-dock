<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import { DataBoard, FolderOpened, Search, User, Setting, SwitchButton, Document, Download } from '@element-plus/icons-vue'
import { setToken } from './api/client'

const route = useRoute()
const router = useRouter()
const isLogin = computed(() => route.path === '/login')

function logout() {
  setToken('')
  router.push('/login')
}
</script>

<template>
  <el-config-provider :locale="zhCn">
    <router-view v-if="isLogin" />
    <el-container v-else class="app-layout">
      <el-aside width="236px" class="app-aside">
        <div class="brand-box">
          <div class="brand-logo">
            <img src="/logo.png" alt="QingZhou Dock" class="brand-logo-img" />
          </div>
          <div>
            <div style="font-weight: 700; font-size: 15px;">QingZhou Dock</div>
            <div class="muted">本地媒体库管理台</div>
          </div>
        </div>

        <el-menu :default-active="route.path" router class="app-menu">
          <el-menu-item index="/">
            <el-icon><DataBoard /></el-icon>
            <span>平台概览</span>
          </el-menu-item>
          <el-menu-item index="/libraries">
            <el-icon><FolderOpened /></el-icon>
            <span>挂载与媒体库</span>
          </el-menu-item>
          <el-menu-item index="/downloads">
            <el-icon><Download /></el-icon>
            <span>RSS 与下载</span>
          </el-menu-item>
          <el-menu-item index="/media">
            <el-icon><Search /></el-icon>
            <span>刮削与纠偏</span>
          </el-menu-item>
          <el-menu-item index="/users">
            <el-icon><User /></el-icon>
            <span>角色与用户</span>
          </el-menu-item>
          <el-menu-item index="/settings">
            <el-icon><Setting /></el-icon>
            <span>系统与刮削</span>
          </el-menu-item>
          <el-menu-item index="/audit">
            <el-icon><Document /></el-icon>
            <span>操作审计</span>
          </el-menu-item>
        </el-menu>

        <div class="aside-footer">
          <el-button style="width: 100%;" :icon="SwitchButton" @click="logout">退出登录</el-button>
        </div>
      </el-aside>

      <el-main class="app-main">
        <router-view />
      </el-main>
    </el-container>
  </el-config-provider>
</template>
