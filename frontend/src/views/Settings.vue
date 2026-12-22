<template>
  <div>
    <div class="page-header">
      <div>
        <h2>平台设置</h2>
        <div class="subtitle">展示平台认证、集成地址、审计与存储口径；敏感凭证不通过页面暴露</div>
      </div>
      <el-button @click="load" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
    </div>

    <div class="setting-grid">
      <div class="panel">
        <div class="panel-title">认证与权限</div>
        <el-descriptions :column="1" border size="small">
          <el-descriptions-item label="认证模式">{{ data.auth?.mode }}</el-descriptions-item>
          <el-descriptions-item label="内置管理员">{{ data.auth?.builtinAdmin }}</el-descriptions-item>
          <el-descriptions-item label="用户文件">{{ data.auth?.usersFile }}</el-descriptions-item>
        </el-descriptions>
        <el-table :data="data.auth?.roles || []" size="small" stripe style="margin-top:12px">
          <el-table-column prop="name" label="角色" width="120" />
          <el-table-column prop="description" label="说明" min-width="220" show-overflow-tooltip />
        </el-table>
      </div>

      <div class="panel">
        <div class="panel-title">组件集成地址</div>
        <el-descriptions :column="1" border size="small">
          <el-descriptions-item v-for="(v,k) in data.integrations || {}" :key="k" :label="labelMap[k] || k">{{ v }}</el-descriptions-item>
        </el-descriptions>
        <div class="quick-links">
          <el-button size="small" @click="$router.push('/monitoring')">监控中心</el-button>
          <el-button size="small" @click="$router.push('/logs')">日志中心</el-button>
          <el-button size="small" @click="$router.push('/harbor')">Harbor</el-button>
          <el-button size="small" @click="$router.push('/aiops')">AIOps</el-button>
        </div>
      </div>

      <div class="panel">
        <div class="panel-title">审计与存储</div>
        <el-descriptions :column="1" border size="small">
          <el-descriptions-item label="审计状态">{{ data.audit?.enabled ? '已启用' : '未启用' }}</el-descriptions-item>
          <el-descriptions-item label="审计文件">{{ data.audit?.file }}</el-descriptions-item>
          <el-descriptions-item label="存储模型">{{ data.storage?.model }}</el-descriptions-item>
          <el-descriptions-item label="平台版本">{{ data.version }}</el-descriptions-item>
        </el-descriptions>
        <el-alert :title="data.note" type="info" :closable="false" show-icon style="margin-top:12px" />
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import api from '../api'

const data = ref({})
const loading = ref(false)
const labelMap = {
  prometheus: 'Prometheus', grafana: 'Grafana', alertmanager: 'Alertmanager',
  harbor: 'Harbor', aiops: 'AIOps', vmAgent: '虚拟机电源代理', elk: 'ELK 日志'
}
async function load() {
  loading.value = true
  try { data.value = await api.get('/settings', { silent: true }) }
  finally { loading.value = false }
}
onMounted(load)
</script>

<style scoped>
.setting-grid { display:grid; grid-template-columns:repeat(2,1fr); gap:16px; }
.setting-grid .panel:last-child { grid-column:1 / -1; }
.panel { background:var(--card-bg,#fff); border:1px solid var(--border-color,#e4e7ed); border-radius:10px; padding:16px; }
.panel-title { font-weight:600; margin-bottom:12px; }
.quick-links { display:flex; gap:8px; margin-top:14px; flex-wrap:wrap; }
@media (max-width:1000px) { .setting-grid { grid-template-columns:1fr; } .setting-grid .panel:last-child { grid-column:auto; } }
</style>
