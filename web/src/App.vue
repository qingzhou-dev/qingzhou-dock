<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import {
  DataBoard,
  FolderOpened,
  Search,
  User,
  Setting,
  SwitchButton,
  Document,
  Download,
  Menu as MenuIcon,
} from '@element-plus/icons-vue'
import { setToken } from './api/client'

const route = useRoute()
const router = useRouter()
const isLogin = computed(() => route.path === '/login')
const mobileNavOpen = ref(false)

watch(
  () => route.path,
  () => {
    mobileNavOpen.value = false
  },
)

function logout() {
  setToken('')
  router.push('/login')
}
</script>

<template>
  <el-config-provider :locale="zhCn">
    <router-view v-if="isLogin" />
    <el-container v-else class="app-layout">
      <!-- Desktop Sidebar -->
      <el-aside width="244px" class="app-aside app-aside-desktop">
        <div class="brand-box">
          <div class="brand-logo">
            <img src="/logo.png" alt="QingZhou Dock" class="brand-logo-img" />
          </div>
          <div>
            <div style="font-weight: 700; font-size: 15px; letter-spacing: -0.01em; color: #f8fafc;">
              QingZhou Dock
            </div>
            <div class="muted" style="font-size: 11.5px;">私有媒体库控制台</div>
          </div>
        </div>

        <el-menu :default-active="route.path" router class="app-menu">
          <div class="nav-section-label">总览与媒体</div>
          <el-menu-item index="/">
            <el-icon><DataBoard /></el-icon>
            <span>平台概览</span>
          </el-menu-item>
          <el-menu-item index="/libraries">
            <el-icon><FolderOpened /></el-icon>
            <span>挂载与媒体库</span>
          </el-menu-item>
          <el-menu-item index="/media">
            <el-icon><Search /></el-icon>
            <span>刮削与纠偏</span>
          </el-menu-item>

          <div class="nav-section-label">下载自动化</div>
          <el-menu-item index="/downloads">
            <el-icon><Download /></el-icon>
            <span>RSS 与下载</span>
          </el-menu-item>

          <div class="nav-section-label">权限与系统</div>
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
          <el-button style="width: 100%; justify-content: center;" text bg :icon="SwitchButton" @click="logout">
            退出登录
          </el-button>
        </div>
      </el-aside>

      <!-- Main Column -->
      <div class="app-main-wrap">
        <header class="app-mobile-bar">
          <div style="display: flex; align-items: center; gap: 10px;">
            <div class="brand-logo" style="width: 30px; height: 30px; border-radius: 8px;">
              <img src="/logo.png" alt="QingZhou Dock" class="brand-logo-img" />
            </div>
            <span style="font-weight: 700; font-size: 14px;">QingZhou Dock</span>
          </div>
          <el-button size="small" text bg :icon="MenuIcon" @click="mobileNavOpen = true">菜单</el-button>
        </header>

        <el-main class="app-main">
          <router-view />
        </el-main>
      </div>

      <!-- Mobile Navigation Drawer -->
      <el-drawer v-model="mobileNavOpen" title="QingZhou Dock" direction="ltr" size="256px">
        <div style="display: flex; flex-direction: column; height: 100%;">
          <el-menu :default-active="route.path" router class="app-menu" style="flex: 1;">
            <div class="nav-section-label">总览与媒体</div>
            <el-menu-item index="/">
              <el-icon><DataBoard /></el-icon>
              <span>平台概览</span>
            </el-menu-item>
            <el-menu-item index="/libraries">
              <el-icon><FolderOpened /></el-icon>
              <span>挂载与媒体库</span>
            </el-menu-item>
            <el-menu-item index="/media">
              <el-icon><Search /></el-icon>
              <span>刮削与纠偏</span>
            </el-menu-item>
            <div class="nav-section-label">下载自动化</div>
            <el-menu-item index="/downloads">
              <el-icon><Download /></el-icon>
              <span>RSS 与下载</span>
            </el-menu-item>
            <div class="nav-section-label">权限与系统</div>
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
            <el-button style="width: 100%;" text bg :icon="SwitchButton" @click="logout">退出登录</el-button>
          </div>
        </div>
      </el-drawer>
    </el-container>
  </el-config-provider>
</template>
