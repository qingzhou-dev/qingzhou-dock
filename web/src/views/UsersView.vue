<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Plus, Key, UserFilled } from '@element-plus/icons-vue'
import { api, type Library, type Role, type User } from '../api/client'

const activeTab = ref<'users' | 'roles'>('users')
const users = ref<User[]>([])
const roles = ref<Role[]>([])
const libraries = ref<Library[]>([])

// Create user form
const userForm = ref({
  username: '',
  password: '',
  role_ids: [] as number[],
})

// Edit user dialog
const editingUser = ref<User | null>(null)
const editUserForm = ref({
  is_active: true,
  password: '',
  role_ids: [] as number[],
})

// Reset password dialog
const resetPwUser = ref<User | null>(null)
const resetPwForm = ref({
  password: '',
  confirm: '',
})

// Create/Edit role dialog
const roleDialogVisible = ref(false)
const editingRoleId = ref<number | null>(null)
const editingRoleIsSystemAdmin = ref(false)
const roleForm = ref({
  name: '',
  description: '',
  is_admin: false,
  all_libraries: false,
  library_ids: [] as number[],
})

async function load() {
  const [u, r, l] = await Promise.all([api.listUsers(), api.listRoles(), api.listLibraries()])
  users.value = u
  roles.value = r
  libraries.value = l
  if (userForm.value.role_ids.length === 0) {
    const member = r.find((item) => item.name === 'member')
    if (member) userForm.value.role_ids = [member.id]
  }
}

onMounted(load)

function libraryName(id: number): string {
  return libraries.value.find((l) => l.id === id)?.name || `#${id}`
}

async function createUser() {
  if (!userForm.value.username.trim() || userForm.value.password.length < 6) {
    ElMessage.warning('请填写用户名且密码不少于 6 位')
    return
  }
  if (userForm.value.role_ids.length === 0) {
    ElMessage.warning('请至少为用户分配一个角色')
    return
  }
  try {
    await api.createUser(userForm.value)
    userForm.value.username = ''
    userForm.value.password = ''
    ElMessage.success('用户创建成功')
    await load()
  } catch (e: any) {
    ElMessage.error(e.message)
  }
}

function openEditUser(u: User) {
  editingUser.value = u
  editUserForm.value = {
    is_active: u.is_active,
    password: '',
    role_ids: (u.roles || []).map((r) => r.id),
  }
}

async function saveEditUser() {
  if (!editingUser.value) return
  if (editUserForm.value.role_ids.length === 0) {
    ElMessage.warning('请至少保留一个角色')
    return
  }
  try {
    await api.updateUser(editingUser.value.id, {
      is_active: editUserForm.value.is_active,
      password: editUserForm.value.password || undefined,
      role_ids: editUserForm.value.role_ids,
      has_roles: true,
    })
    ElMessage.success('用户信息与角色已更新')
    editingUser.value = null
    await load()
  } catch (e: any) {
    ElMessage.error(e.message)
  }
}

async function toggleActive(u: User) {
  try {
    await api.updateUser(u.id, { is_active: !u.is_active })
    ElMessage.success(u.is_active ? '已停用账号' : '已启用账号')
    await load()
  } catch (e: any) {
    ElMessage.error(e.message)
  }
}

function openResetPassword(u: User) {
  resetPwUser.value = u
  resetPwForm.value = { password: '', confirm: '' }
}

async function saveResetPassword() {
  if (!resetPwUser.value) return
  if (resetPwForm.value.password.length < 6) {
    ElMessage.warning('新密码长度至少 6 位')
    return
  }
  if (resetPwForm.value.password !== resetPwForm.value.confirm) {
    ElMessage.warning('两次输入的密码不一致')
    return
  }
  try {
    await api.updateUser(resetPwUser.value.id, {
      is_active: resetPwUser.value.is_active,
      password: resetPwForm.value.password,
    })
    ElMessage.success(`已重置用户 ${resetPwUser.value.username} 的密码`)
    resetPwUser.value = null
  } catch (e: any) {
    ElMessage.error(e.message)
  }
}

function openCreateRole() {
  editingRoleId.value = null
  editingRoleIsSystemAdmin.value = false
  roleForm.value = {
    name: '',
    description: '',
    is_admin: false,
    all_libraries: false,
    library_ids: [],
  }
  roleDialogVisible.value = true
}

function openEditRole(r: Role) {
  editingRoleId.value = r.id
  editingRoleIsSystemAdmin.value = r.is_system && r.name === 'admin'
  roleForm.value = {
    name: r.name,
    description: r.description,
    is_admin: r.is_admin,
    all_libraries: r.all_libraries,
    library_ids: [...(r.library_ids || [])],
  }
  roleDialogVisible.value = true
}

async function saveRole() {
  if (!roleForm.value.name.trim()) {
    ElMessage.warning('请填写角色名称')
    return
  }
  try {
    if (editingRoleId.value) {
      await api.updateRole(editingRoleId.value, roleForm.value)
      ElMessage.success('角色授权已更新')
    } else {
      await api.createRole(roleForm.value)
      ElMessage.success('角色已创建')
    }
    roleDialogVisible.value = false
    await load()
  } catch (e: any) {
    ElMessage.error(e.message)
  }
}

async function deleteRole(r: Role) {
  try {
    await ElMessageBox.confirm(`确定删除角色「${r.name}」吗？关联该角色的用户将失去对应权限。`, '删除确认', { type: 'warning' })
    await api.deleteRole(r.id)
    ElMessage.success('角色已删除')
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
        <h2>角色与用户</h2>
        <p>为不同角色分配媒体库权限，用户通过绑定角色获得对应访问范围</p>
      </div>
    </div>

    <el-card class="section-card">
      <el-tabs v-model="activeTab">
        <!-- Tab 1: Users -->
        <el-tab-pane name="users">
          <template #label>
            <span style="display: inline-flex; align-items: center; gap: 6px;">
              <el-icon><UserFilled /></el-icon>
              <span>用户管理</span>
            </span>
          </template>

          <div class="sub-box">
            <el-form label-position="top" @submit.prevent="createUser">
              <el-row :gutter="14">
                <el-col :xs="24" :md="6">
                  <el-form-item label="用户名">
                    <el-input v-model="userForm.username" placeholder="例如：member1" />
                  </el-form-item>
                </el-col>
                <el-col :xs="24" :md="6">
                  <el-form-item label="登录密码">
                    <el-input v-model="userForm.password" type="password" show-password placeholder="至少 6 位" />
                  </el-form-item>
                </el-col>
                <el-col :xs="24" :md="9">
                  <el-form-item label="分配角色">
                    <el-select v-model="userForm.role_ids" multiple placeholder="选择角色" style="width: 100%;">
                      <el-option v-for="r in roles" :key="r.id" :label="r.name" :value="r.id">
                        <span>{{ r.name }}</span>
                        <span class="muted" style="margin-left: 8px;">{{ r.is_admin ? '管理员' : (r.all_libraries ? '全部库' : `${r.library_ids.length} 个库`) }}</span>
                      </el-option>
                    </el-select>
                  </el-form-item>
                </el-col>
                <el-col :xs="24" :md="3" style="display: flex; align-items: flex-end; padding-bottom: 18px;">
                  <el-button type="primary" native-type="submit" :icon="Plus" style="width: 100%;">创建用户</el-button>
                </el-col>
              </el-row>
            </el-form>
          </div>

          <el-table :data="users">
            <el-table-column label="成员" min-width="150">
              <template #default="{ row }">
                <div style="display: flex; align-items: center; gap: 10px;">
                  <el-avatar :size="28">{{ row.username.slice(0, 1).toUpperCase() }}</el-avatar>
                  <span style="font-weight: 600;">{{ row.username }}</span>
                </div>
              </template>
            </el-table-column>

            <el-table-column label="已绑定角色" min-width="200">
              <template #default="{ row }">
                <div style="display: flex; flex-wrap: wrap; gap: 6px;">
                  <el-tag
                    v-for="r in (row.roles || [])"
                    :key="r.id"
                    size="small"
                    :type="r.is_admin ? 'danger' : 'primary'"
                    effect="plain"
                  >
                    {{ r.name }}
                  </el-tag>
                  <span v-if="!row.roles || row.roles.length === 0" class="muted">未分配角色</span>
                </div>
              </template>
            </el-table-column>

            <el-table-column label="媒体库权限" min-width="240">
              <template #default="{ row }">
                <el-tag v-if="row.is_admin" size="small" type="success">全部管理权限 + 全部媒体库</el-tag>
                <div v-else-if="row.library_ids && row.library_ids.length > 0" style="display: flex; flex-wrap: wrap; gap: 6px;">
                  <el-tag v-for="lid in row.library_ids" :key="lid" size="small" type="info">
                    {{ libraryName(lid) }}
                  </el-tag>
                </div>
                <span v-else class="muted">暂无可访问媒体库</span>
              </template>
            </el-table-column>

            <el-table-column label="状态" width="95">
              <template #default="{ row }">
                <el-tag size="small" :type="row.is_active ? 'success' : 'danger'">
                  {{ row.is_active ? '启用中' : '已停用' }}
                </el-tag>
              </template>
            </el-table-column>

            <el-table-column label="操作" width="260" align="right">
              <template #default="{ row }">
                <div class="table-actions">
                  <el-button type="primary" text bg size="small" @click="openEditUser(row)">配置角色</el-button>
                  <el-button text bg size="small" @click="openResetPassword(row)">重置密码</el-button>
                  <el-button :type="row.is_active ? 'warning' : 'success'" text bg size="small" @click="toggleActive(row)">
                    {{ row.is_active ? '停用' : '启用' }}
                  </el-button>
                </div>
              </template>
            </el-table-column>
          </el-table>
        </el-tab-pane>

        <!-- Tab 2: Roles -->
        <el-tab-pane name="roles">
          <template #label>
            <span style="display: inline-flex; align-items: center; gap: 6px;">
              <el-icon><Key /></el-icon>
              <span>角色与媒体库授权</span>
            </span>
          </template>

          <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 14px;">
            <span class="muted">通过创建不同角色（如：儿童、成人、动漫组）并关联指定媒体库，实现精细化访问控制</span>
            <el-button type="primary" :icon="Plus" @click="openCreateRole">新建角色</el-button>
          </div>

          <el-table :data="roles">
            <el-table-column label="角色名称" min-width="160">
              <template #default="{ row }">
                <div style="display: flex; align-items: center; gap: 8px;">
                  <span style="font-weight: 600;">{{ row.name }}</span>
                  <el-tag v-if="row.is_system" size="small" type="info">系统内置</el-tag>
                </div>
                <div class="muted">{{ row.description || '-' }}</div>
              </template>
            </el-table-column>

            <el-table-column label="角色级别" width="130">
              <template #default="{ row }">
                <el-tag size="small" :type="row.is_admin ? 'danger' : 'primary'" effect="plain">
                  {{ row.is_admin ? '平台管理员' : '普通观看者' }}
                </el-tag>
              </template>
            </el-table-column>

            <el-table-column label="授权访问的媒体库" min-width="260">
              <template #default="{ row }">
                <el-tag v-if="row.is_admin || row.all_libraries" size="small" type="success">
                  全部媒体库（含新增）
                </el-tag>
                <div v-else-if="row.library_ids && row.library_ids.length > 0" style="display: flex; flex-wrap: wrap; gap: 6px;">
                  <el-tag v-for="lid in row.library_ids" :key="lid" size="small" type="info">
                    {{ libraryName(lid) }}
                  </el-tag>
                </div>
                <span v-else class="muted">未关联任何媒体库</span>
              </template>
            </el-table-column>

            <el-table-column label="关联用户数" width="110" align="center">
              <template #default="{ row }">{{ row.user_count || 0 }}</template>
            </el-table-column>

            <el-table-column label="操作" width="170" align="right">
              <template #default="{ row }">
                <div class="table-actions">
                  <el-button type="primary" text bg size="small" @click="openEditRole(row)">编辑授权</el-button>
                  <el-button type="danger" text bg size="small" :disabled="row.is_system" @click="deleteRole(row)">删除</el-button>
                </div>
              </template>
            </el-table-column>
          </el-table>
        </el-tab-pane>
      </el-tabs>
    </el-card>

    <!-- Edit User Roles Dialog -->
    <el-dialog :model-value="Boolean(editingUser)" :title="`配置用户：${editingUser?.username || ''}`" width="500px" @close="editingUser = null">
      <el-form label-position="top">
        <el-form-item label="绑定角色（可多选）">
          <el-select v-model="editUserForm.role_ids" multiple placeholder="选择角色" style="width: 100%;">
            <el-option v-for="r in roles" :key="r.id" :label="r.name" :value="r.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="重置密码（留空则不修改）">
          <el-input v-model="editUserForm.password" type="password" show-password placeholder="输入新密码（至少 6 位）" />
        </el-form-item>
        <el-form-item label="账号状态">
          <el-switch v-model="editUserForm.is_active" active-text="启用" inactive-text="停用" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="editingUser = null">取消</el-button>
        <el-button type="primary" @click="saveEditUser">保存</el-button>
      </template>
    </el-dialog>

    <!-- Reset Password Dialog -->
    <el-dialog :model-value="Boolean(resetPwUser)" :title="`重置密码：${resetPwUser?.username || ''}`" width="440px" @close="resetPwUser = null">
      <el-form label-position="top" @submit.prevent="saveResetPassword">
        <el-form-item label="新密码">
          <el-input v-model="resetPwForm.password" type="password" show-password placeholder="至少 6 位字符" />
        </el-form-item>
        <el-form-item label="确认新密码">
          <el-input v-model="resetPwForm.confirm" type="password" show-password placeholder="再次输入新密码" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="resetPwUser = null">取消</el-button>
        <el-button type="primary" @click="saveResetPassword">确认重置</el-button>
      </template>
    </el-dialog>

    <!-- Create / Edit Role Dialog -->
    <el-dialog :model-value="roleDialogVisible" :title="editingRoleId ? '编辑角色与授权' : '新建角色'" width="560px" @close="roleDialogVisible = false">
      <el-form label-position="top">
        <el-form-item label="角色名称">
          <el-input v-model="roleForm.name" :disabled="editingRoleIsSystemAdmin" placeholder="例如：儿童、家庭成员、4K影迷" />
        </el-form-item>
        <el-form-item label="角色说明">
          <el-input v-model="roleForm.description" placeholder="说明该角色的用途" />
        </el-form-item>
        <el-form-item label="平台管理权限">
          <div style="display: flex; align-items: center; gap: 10px;">
            <el-switch v-model="roleForm.is_admin" :disabled="editingRoleIsSystemAdmin" />
            <span class="muted">开启后该角色成员可进入 Web 管理后台管理所有配置</span>
          </div>
        </el-form-item>
        <el-form-item v-if="!roleForm.is_admin" label="媒体库访问范围">
          <div style="width: 100%;">
            <div style="display: flex; align-items: center; gap: 10px; margin-bottom: 10px;">
              <el-switch v-model="roleForm.all_libraries" />
              <span class="muted">允许访问全部媒体库（含未来新建库）</span>
            </div>
            <el-checkbox-group v-if="!roleForm.all_libraries" v-model="roleForm.library_ids">
              <el-checkbox v-for="l in libraries" :key="l.id" :value="l.id" border size="small" style="margin-bottom: 6px;">
                {{ l.name }}
              </el-checkbox>
            </el-checkbox-group>
            <div v-if="!roleForm.all_libraries && libraries.length === 0" class="muted">暂无媒体库可勾选</div>
          </div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="roleDialogVisible = false">取消</el-button>
        <el-button type="primary" @click="saveRole">保存角色</el-button>
      </template>
    </el-dialog>
  </div>
</template>
