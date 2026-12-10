import { createRouter, createWebHistory } from 'vue-router'
import { getToken } from './api/client'
import LoginView from './views/LoginView.vue'
import DashboardView from './views/DashboardView.vue'
import LibrariesView from './views/LibrariesView.vue'
import MediaManagerView from './views/MediaManagerView.vue'
import UsersView from './views/UsersView.vue'
import SettingsView from './views/SettingsView.vue'
import AuditLogsView from './views/AuditLogsView.vue'
import DownloadsView from './views/DownloadsView.vue'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/login', component: LoginView, meta: { public: true } },
    { path: '/', component: DashboardView },
    { path: '/libraries', component: LibrariesView },
    { path: '/downloads', component: DownloadsView },
    { path: '/media', component: MediaManagerView },
    { path: '/users', component: UsersView },
    { path: '/settings', component: SettingsView },
    { path: '/audit', component: AuditLogsView },
  ],
})

router.beforeEach((to) => {
  if (!to.meta.public && !getToken()) {
    return '/login'
  }
})

export default router
