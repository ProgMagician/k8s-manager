<template>
  <div class="tenant-page">
    <div class="page-header">
      <div>
        <h2>租户工作空间与 RBAC 配额</h2>
        <div class="subtitle">命名空间与用户实测 · 租户归属为规划配置 · 配额明细见「安全与治理 → 资源配额 Quota」</div>
      </div>
      <el-button size="small" @click="load" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
    </div>

    <div class="stat-grid">
      <div class="stat-card"><div class="icon-box" style="background:#326ce5"><el-icon><Folder /></el-icon></div><div><div class="label">命名空间（实测）</div><div class="value">{{ (data.tenants || []).length }}</div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#13a8a8"><el-icon><OfficeBuilding /></el-icon></div><div><div class="label">已登记租户（规划）</div><div class="value">{{ data.registeredCount ?? '-' }}</div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#e6a23c"><el-icon><User /></el-icon></div><div><div class="label">平台用户</div><div class="value">{{ data.users ?? '-' }}</div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#67c23a"><el-icon><DataAnalysis /></el-icon></div><div><div class="label">ResourceQuota</div><div class="value">{{ data.resourceQuotas ?? '-' }}</div></div></div>
    </div>

    <div class="table-card">
      <div class="section-header">
        租户空间列表 <span>「未登记租户」表示配置中无该命名空间的归属信息，不代表异常</span>
        <div class="spacer"></div>
        <el-input v-model="keyword" size="small" placeholder="搜索命名空间/租户" clearable style="width:220px" />
      </div>
      <el-table :data="filteredTenants" size="small" stripe border height="430">
        <el-table-column prop="namespace" label="命名空间" min-width="170" />
        <el-table-column prop="tenant" label="租户/业务" min-width="180" />
        <el-table-column label="环境" width="110">
          <template #default="{ row }"><el-tag size="small" :type="row.env === '生产' ? 'success' : row.env === '基础设施' ? 'warning' : 'info'">{{ row.env }}</el-tag></template>
        </el-table-column>
        <el-table-column label="资源模式" width="160">
          <template #default="{ row }"><el-tag size="small" :type="String(row.mode).includes('专享') ? 'warning' : 'info'" effect="plain">{{ row.mode }}</el-tag></template>
        </el-table-column>
        <el-table-column label="登记状态" width="100">
          <template #default="{ row }"><span :class="row.registered ? 'yes' : 'no'">{{ row.registered ? '已登记' : '待确认' }}</span></template>
        </el-table-column>
        <el-table-column prop="docRef" label="文档依据" width="140" show-overflow-tooltip />
        <el-table-column label="配额明细" width="100">
          <template #default="{ row }"><router-link :to="'/resource/resourcequotas'">查看 Quota →</router-link></template>
        </el-table-column>
      </el-table>
    </div>

    <!-- 低频信息收进默认折叠面板：角色矩阵与边界说明，缩短主页面滚动 -->
    <el-collapse class="more-collapse">
      <el-collapse-item name="more">
        <template #title><el-icon><InfoFilled /></el-icon>&nbsp;平台角色矩阵与边界说明（低频信息，点击展开）</template>
        <div class="collapse-grid">
          <div>
            <div class="collapse-sub">平台角色矩阵 <span>实测自平台用户数据库</span></div>
            <el-table :data="data.roles || []" size="small" stripe>
              <el-table-column prop="name" label="角色" width="120" />
              <el-table-column prop="description" label="权限边界" min-width="280" show-overflow-tooltip />
            </el-table>
          </div>
          <div>
            <div class="collapse-sub">边界说明</div>
            <ul class="notes"><li v-for="n in data.notes || []" :key="n">{{ n }}</li></ul>
            <div class="path-note">文档依据 PPT P11 · 配置 {{ data.configPath || 'backend/config/fusion-config.json' }} · 调整租户归属编辑其 tenants 数组</div>
          </div>
        </div>
      </el-collapse-item>
    </el-collapse>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import api from '../api'

const data = ref({})
const loading = ref(false)
const keyword = ref('')

const filteredTenants = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  const all = data.value.tenants || []
  if (!q) return all
  return all.filter(t => [t.namespace, t.tenant, t.env, t.mode].join(' ').toLowerCase().includes(q))
})

async function load() {
  loading.value = true
  try { data.value = await api.get('/fusion/tenants', { silent: true }) } finally { loading.value = false }
}

onMounted(load)
</script>

<style scoped>
.tenant-page{display:flex;flex-direction:column;gap:14px}
.section-header{font-size:15px;font-weight:600;color:var(--text-title,#1a2b4a);margin-bottom:12px;display:flex;align-items:center;gap:8px}
.section-header span{font-size:11px;color:#909399;font-weight:400}
.section-header .spacer{flex:1}
.yes{color:#67c23a;font-size:12px}.no{color:#909399;font-size:12px}
.tenant-page a{color:#326ce5;text-decoration:none;white-space:nowrap}
/* 折叠面板：与卡片同风格，低频信息默认收起 */
.more-collapse{border:1px solid #e4e7ed;border-radius:8px;background:var(--card-bg,#fff);padding:0 16px}
.more-collapse :deep(.el-collapse-item__header){font-size:13px;color:#606266;border-bottom:none}
.more-collapse :deep(.el-collapse-item__wrap){border-bottom:none}
.collapse-grid{display:grid;grid-template-columns:1.3fr 1fr;gap:16px;padding-bottom:12px}
.collapse-sub{font-size:13px;font-weight:600;color:var(--text-title,#1a2b4a);margin-bottom:10px}
.collapse-sub span{font-size:11px;color:#909399;font-weight:400;margin-left:8px}
.notes{margin:0;padding-left:20px;font-size:12px;color:#606266;line-height:1.9}
.path-note{font-size:11px;color:#909399;margin-top:8px;font-family:monospace;word-break:break-all}
@media(max-width:1200px){.collapse-grid{grid-template-columns:1fr}}
</style>
