<template>
  <div>
    <div class="page-header">
      <div>
        <h2>操作审计</h2>
        <div class="subtitle">记录谁在何时从哪个 IP 对平台做了什么；不记录请求体，避免密码与 Secret 落盘</div>
      </div>
      <el-button @click="load" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
    </div>

    <div class="filter-bar">
      <el-input v-model="filters.q" placeholder="搜索对象 / 路径 / 用户" clearable style="width:240px" @keyup.enter="load" />
      <el-input v-model="filters.username" placeholder="操作用户" clearable style="width:150px" @keyup.enter="load" />
      <el-select v-model="filters.action" placeholder="操作类型" clearable style="width:150px">
        <el-option label="创建/执行" value="创建/执行" />
        <el-option label="更新" value="更新" />
        <el-option label="删除" value="删除" />
        <el-option label="登录" value="登录" />
      </el-select>
      <el-button type="primary" @click="load">查询</el-button>
      <el-button @click="resetFilters">重置</el-button>
      <span class="file-hint">审计文件：{{ auditFile }}</span>
    </div>

    <div class="table-card">
      <el-table :data="items" stripe size="small" v-loading="loading" max-height="640">
        <el-table-column prop="time" label="时间" width="175" />
        <el-table-column prop="username" label="用户" width="110" />
        <el-table-column label="角色" width="100">
          <template #default="{row}"><el-tag size="small" :type="row.role==='admin'?'danger':row.role==='operator'?'warning':'info'">{{ roleText(row.role) }}</el-tag></template>
        </el-table-column>
        <el-table-column prop="action" label="动作" width="110" />
        <el-table-column prop="target" label="对象" width="140" show-overflow-tooltip />
        <el-table-column prop="method" label="方法" width="80" />
        <el-table-column prop="path" label="路径" min-width="220" show-overflow-tooltip />
        <el-table-column prop="ip" label="来源 IP" width="130" />
        <el-table-column label="状态" width="80">
          <template #default="{row}"><span :style="{color: row.status>=400?'#f56c6c':'#67c23a'}">{{ row.status }}</span></template>
        </el-table-column>
        <el-table-column prop="detail" label="详情" min-width="160" show-overflow-tooltip />
      </el-table>
      <div class="foot">共 {{ total }} 条记录（最多返回 1000 条）</div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import api from '../api'

const items = ref([])
const total = ref(0)
const auditFile = ref('-')
const loading = ref(false)
const filters = ref({ q: '', username: '', action: '' })

function roleText(role) {
  return role === 'admin' ? '管理员' : role === 'operator' ? '运维' : '只读'
}
function resetFilters() {
  filters.value = { q: '', username: '', action: '' }
  load()
}
async function load() {
  loading.value = true
  try {
    const f = filters.value
    const res = await api.get('/audit', {
      params: { q: f.q, username: f.username, action: f.action, limit: 1000 }, silent: true
    })
    items.value = res.items || []
    total.value = res.total || 0
    auditFile.value = res.file || '-'
  } finally { loading.value = false }
}
onMounted(load)
</script>

<style scoped>
.filter-bar { display:flex; align-items:center; gap:10px; margin-bottom:14px; flex-wrap:wrap; }
.file-hint { color:#909399; font-size:12px; margin-left:auto; }
.foot { text-align:right; color:#909399; font-size:12px; padding:8px 2px 0; }
</style>
