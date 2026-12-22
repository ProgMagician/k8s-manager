<template>
  <div>
    <div class="page-header">
      <div>
        <h2>证书管理</h2>
        <div class="subtitle">汇总集群全部 TLS Secret 的证书有效期，按到期时间排序，30 天内到期或已过期会高亮</div>
      </div>
      <el-button @click="load" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
    </div>

    <div class="cert-summary">
      <div class="cert-card"><div class="label">证书总数</div><div class="value">{{ summary.total }}</div></div>
      <div class="cert-card"><div class="label">30 天内到期</div><div class="value warn">{{ summary.expiring }}</div></div>
      <div class="cert-card"><div class="label">已过期</div><div class="value danger">{{ summary.expired }}</div></div>
    </div>

    <div class="table-card">
      <el-table :data="items" stripe size="small" v-loading="loading" max-height="640">
        <el-table-column label="状态" width="110">
          <template #default="{row}"><el-tag :type="tagType(row.status)" size="small">{{ row.statusText }}</el-tag></template>
        </el-table-column>
        <el-table-column prop="namespace" label="命名空间" width="150" />
        <el-table-column prop="name" label="Secret 名称" min-width="190" show-overflow-tooltip />
        <el-table-column label="剩余天数" width="110" align="center">
          <template #default="{row}"><span :style="{color: row.daysLeft < 0 ? '#f56c6c' : row.daysLeft <= 30 ? '#e6a23c' : '#67c23a'}">{{ row.daysLeft }}</span></template>
        </el-table-column>
        <el-table-column prop="expiry" label="到期时间" width="190" />
        <el-table-column prop="issuer" label="签发者" width="160" show-overflow-tooltip />
        <el-table-column label="域名" min-width="220">
          <template #default="{row}">
            <span v-if="row.dnsNames && row.dnsNames.length">{{ row.dnsNames.join(', ') }}</span>
            <span v-else style="color:#909399">-</span>
          </template>
        </el-table-column>
      </el-table>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import api from '../api'

const items = ref([])
const loading = ref(false)
const summary = computed(() => ({ total: items.value.length, expiring: items.value.filter(x => x.status === 'warning').length, expired: items.value.filter(x => x.status === 'critical').length }))

function tagType(status) {
  if (status === 'critical') return 'danger'
  if (status === 'warning') return 'warning'
  if (status === 'healthy') return 'success'
  return 'info'
}
async function load() {
  loading.value = true
  try {
    const res = await api.get('/certs', { silent: true })
    items.value = res.items || []
  } finally { loading.value = false }
}
onMounted(load)
</script>

<style scoped>
.cert-summary { display:grid; grid-template-columns:repeat(3,1fr); gap:14px; margin-bottom:16px; }
.cert-card { background:var(--card-bg,#fff); border:1px solid var(--border-color,#e4e7ed); border-radius:10px; padding:16px; }
.cert-card .label { color:#909399; font-size:12px; }
.cert-card .value { font-size:28px; font-weight:700; margin-top:6px; }
.cert-card .value.warn { color:#e6a23c; }
.cert-card .value.danger { color:#f56c6c; }
@media (max-width:900px) { .cert-summary { grid-template-columns:1fr; } }
</style>
