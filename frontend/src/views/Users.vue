<template>
  <div>
    <div class="page-header">
      <div>
        <h2>用户与角色管理</h2>
        <div class="subtitle">平台内置 RBAC：管理员 / 运维工程师 / 只读观察员，密码使用 bcrypt 加盐保存</div>
      </div>
      <el-button type="primary" @click="openCreate"><el-icon><Plus /></el-icon>&nbsp;新建用户</el-button>
    </div>

    <div class="role-grid">
      <div v-for="r in roles" :key="r.role" class="role-card">
        <div class="role-title">{{ r.name }} <el-tag size="small">{{ r.role }}</el-tag></div>
        <div class="role-desc">{{ r.description }}</div>
        <div class="role-perms"><span v-for="p in r.permissions" :key="p">{{ p }}</span></div>
      </div>
    </div>

    <div class="table-card">
      <el-table :data="users" stripe size="small" v-loading="loading">
        <el-table-column prop="username" label="用户名" min-width="130" />
        <el-table-column prop="displayName" label="显示名" min-width="120" />
        <el-table-column label="角色" width="130">
          <template #default="{row}"><el-tag :type="roleTag(row.role)" size="small">{{ roleName(row.role) }}</el-tag></template>
        </el-table-column>
        <el-table-column label="状态" width="90">
          <template #default="{row}"><el-tag :type="row.enabled?'success':'danger'" size="small" effect="plain">{{ row.enabled?'启用':'停用' }}</el-tag></template>
        </el-table-column>
        <el-table-column prop="createdAt" label="创建时间" min-width="170" />
        <el-table-column prop="updatedAt" label="更新时间" min-width="170" />
        <el-table-column label="操作" width="260" fixed="right">
          <template #default="{row}">
            <el-button link type="primary" size="small" @click="openEdit(row)">编辑</el-button>
            <el-button link type="warning" size="small" @click="resetPassword(row)">重置密码</el-button>
            <el-button link type="danger" size="small" :disabled="row.username==='admin'" @click="removeUser(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-dialog v-model="dialog.visible" :title="dialog.editing ? '编辑用户' : '新建用户'" width="480px">
      <el-form :model="form" label-width="90px">
        <el-form-item label="用户名" v-if="!dialog.editing"><el-input v-model="form.username" placeholder="至少 2 个字符" /></el-form-item>
        <el-form-item label="显示名"><el-input v-model="form.displayName" placeholder="例如：张三 / 运维值班" /></el-form-item>
        <el-form-item label="角色">
          <el-select v-model="form.role" style="width:100%">
            <el-option v-for="r in roles" :key="r.role" :label="r.name + '（' + r.role + '）'" :value="r.role" />
          </el-select>
        </el-form-item>
        <el-form-item label="密码" v-if="!dialog.editing"><el-input v-model="form.password" type="password" show-password placeholder="至少 8 位" /></el-form-item>
        <el-form-item label="启用" v-if="dialog.editing"><el-switch v-model="form.enabled" /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialog.visible=false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="save">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import api from '../api'

const users = ref([])
const roles = ref([])
const loading = ref(false)
const saving = ref(false)
const dialog = ref({ visible: false, editing: false, username: '' })
const form = ref({ username: '', displayName: '', role: 'viewer', password: '', enabled: true })

function roleName(role) {
  const r = roles.value.find(x => x.role === role)
  return r ? r.name : role
}
function roleTag(role) {
  if (role === 'admin') return 'danger'
  if (role === 'operator') return 'warning'
  return 'info'
}
async function load() {
  loading.value = true
  try {
    const [u, r] = await Promise.all([api.get('/users'), api.get('/roles')])
    users.value = u.items || []
    roles.value = r.items || []
  } finally { loading.value = false }
}
function openCreate() {
  dialog.value = { visible: true, editing: false, username: '' }
  form.value = { username: '', displayName: '', role: 'viewer', password: '', enabled: true }
}
function openEdit(row) {
  dialog.value = { visible: true, editing: true, username: row.username }
  form.value = { username: row.username, displayName: row.displayName, role: row.role, password: '', enabled: row.enabled }
}
async function save() {
  saving.value = true
  try {
    if (dialog.value.editing) {
      const name = dialog.value.username
      await api.put('/users/' + encodeURIComponent(name), {
        displayName: form.value.displayName, role: form.value.role, enabled: form.value.enabled
      })
      ElMessage.success('用户已更新')
    } else {
      await api.post('/users', {
        username: form.value.username, displayName: form.value.displayName,
        role: form.value.role, password: form.value.password
      })
      ElMessage.success('用户已创建')
    }
    dialog.value.visible = false
    load()
  } finally { saving.value = false }
}
async function resetPassword(row) {
  try {
    const { value } = await ElMessageBox.prompt('留空则生成随机临时口令（仅显示一次），输入则使用自定义密码（至少 8 位）。', '重置 ' + row.username + ' 的密码', {
      inputType: 'password', inputPlaceholder: '留空生成随机口令', confirmButtonText: '重置', cancelButtonText: '取消'
    })
    const res = await api.post('/users/' + encodeURIComponent(row.username) + '/password', { password: value || '' })
    if (res.temporaryPassword) {
      await ElMessageBox.alert('临时密码：' + res.temporaryPassword + '\n请立即复制并告知用户，此密码不会再次显示。', '重置成功', { confirmButtonText: '已复制' })
    } else {
      ElMessage.success('密码已重置')
    }
  } catch (e) { /* 用户取消不做处理 */ }
}
async function removeUser(row) {
  try {
    await ElMessageBox.confirm('确认删除用户 ' + row.username + '？该用户的登录令牌将立即失效。', '删除确认', { type: 'warning' })
    await api.delete('/users/' + encodeURIComponent(row.username))
    ElMessage.success('用户已删除')
    load()
  } catch (e) { /* 用户取消不做处理 */ }
}
onMounted(load)
</script>

<style scoped>
.role-grid { display:grid; grid-template-columns:repeat(3,1fr); gap:14px; margin-bottom:16px; }
.role-card { background:var(--card-bg,#fff); border:1px solid var(--border-color,#e4e7ed); border-radius:10px; padding:14px; }
.role-title { font-weight:600; display:flex; align-items:center; gap:8px; margin-bottom:8px; }
.role-desc { font-size:12px; color:#606266; line-height:1.6; }
.role-perms { display:flex; flex-wrap:wrap; gap:5px; margin-top:10px; }
.role-perms span { background:#f4f6fa; color:#606266; border-radius:4px; padding:2px 6px; font-size:11px; }
@media (max-width:1100px) { .role-grid { grid-template-columns:1fr; } }
</style>
