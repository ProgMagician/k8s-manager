<template>
  <div class="ds-page">
    <div class="page-header">
      <div>
        <h2>数据服务与中间件主备态势</h2>
        <div class="subtitle">实例管理、备份恢复、性能监控、主备同步 · 就绪副本来自 K8s API，主备指标来自 Prometheus，模板项标注为文档规划</div>
      </div>
      <el-button size="small" @click="load" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
    </div>

    <div class="stat-grid">
      <div class="stat-card"><div class="icon-box" style="background:#326ce5"><el-icon><Coin /></el-icon></div><div><div class="label">登记实例</div><div class="value">{{ (data.services || []).length }}</div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#67c23a"><el-icon><Monitor /></el-icon></div><div><div class="label">现场已识别</div><div class="value">{{ detectedCount }}</div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#909399"><el-icon><Files /></el-icon></div><div><div class="label">文档模板</div><div class="value">{{ (data.services || []).length - detectedCount }}</div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#e6a23c"><el-icon><DataAnalysis /></el-icon></div><div><div class="label">主备已配置</div><div class="value">{{ standbyCount }}</div></div></div>
    </div>

    <div class="filter-bar">
      <el-radio-group v-model="filter" size="small">
        <el-radio-button label="all">全部</el-radio-button>
        <el-radio-button label="detected">现场实例</el-radio-button>
        <el-radio-button label="template">文档模板</el-radio-button>
      </el-radio-group>
      <span class="filter-hint">模板项的指标名来自文档，现场 Prometheus 未采集时显示「未采集」</span>
    </div>

    <div class="service-grid">
      <div v-for="svc in filtered" :key="svc.name + svc.namespace" class="table-card service-card" :class="{ template: !svc.detected }">
        <div class="svc-head">
          <div>
            <div class="svc-name">{{ svc.name }}</div>
            <div class="svc-ns">{{ svc.namespace || '集群外' }} · {{ svc.type }}</div>
          </div>
          <el-tag size="small" :type="svc.detected ? 'success' : 'info'">{{ svc.detected ? '现场实例' : '文档模板' }}</el-tag>
        </div>
        <div class="svc-rows">
          <div class="svc-row"><span>部署模式</span><b>{{ svc.mode }}</b></div>
          <div class="svc-row"><span>主节点</span><b>{{ svc.primary }}</b></div>
          <div class="svc-row"><span>备用节点</span><b :class="{ missing: String(svc.standby).includes('未配置') || String(svc.standby).includes('待现场') }">{{ svc.standby }}</b></div>
          <div class="svc-row"><span>就绪副本</span><b>{{ svc.detected ? svc.readyReplicas : '不适用' }}</b></div>
        </div>
        <div v-if="(svc.metricValues || []).length" class="metrics">
          <div v-for="m in svc.metricValues" :key="m.key" class="metric">
            <span>{{ m.label }}</span>
            <b v-if="m.value !== null && m.value !== undefined">{{ m.value }}<small>{{ m.unit }}</small></b>
            <i v-else>未采集</i>
          </div>
        </div>
        <div class="svc-foot">{{ svc.docRef }}</div>
      </div>
    </div>

    <!-- 低频信息收进默认折叠面板：口径说明与配置路径 -->
    <el-collapse class="more-collapse">
      <el-collapse-item name="more">
        <template #title><el-icon><InfoFilled /></el-icon>&nbsp;口径说明与配置依据（低频信息，点击展开）</template>
        <ul class="notes"><li v-for="n in data.notes || []" :key="n">{{ n }}</li></ul>
        <div class="path-note">无指标 ≠ 无故障，仅表示未采集 · 规划配置 {{ data.configPath || '-' }} · 调整展示项编辑该配置并重启服务</div>
      </el-collapse-item>
    </el-collapse>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import api from '../api'

const data = ref({})
const loading = ref(false)
const filter = ref('all')

const detectedCount = computed(() => (data.value.services || []).filter(s => s.detected).length)
const standbyCount = computed(() => (data.value.services || []).filter(s => s.standby && !/未配置|待现场/.test(s.standby)).length)
const filtered = computed(() => {
  const all = data.value.services || []
  if (filter.value === 'detected') return all.filter(s => s.detected)
  if (filter.value === 'template') return all.filter(s => !s.detected)
  return all
})

async function load() {
  loading.value = true
  try { data.value = await api.get('/fusion/dataservices', { silent: true }) } finally { loading.value = false }
}

onMounted(load)
</script>

<style scoped>
.ds-page{display:flex;flex-direction:column;gap:16px}
.filter-bar{display:flex;align-items:center;gap:14px}.filter-hint{font-size:12px;color:#909399}
.service-grid{display:grid;grid-template-columns:repeat(3,1fr);gap:16px}
.service-card.template{background:#fafafa}
.svc-head{display:flex;justify-content:space-between;align-items:flex-start;gap:8px;margin-bottom:10px}
.svc-name{font-weight:600;font-size:14px;word-break:break-all;color:var(--text-title,#1a2b4a)}.svc-ns{font-size:11px;color:#909399;margin-top:3px}
.svc-row{display:flex;justify-content:space-between;gap:10px;font-size:12px;padding:5px 0;border-bottom:1px solid #ebeef5}
.svc-row span{color:#909399;white-space:nowrap}.svc-row b{font-weight:400;text-align:right;word-break:break-all;color:#303133}.svc-row b.missing{color:#e6a23c}
.metrics{display:flex;gap:12px;margin-top:10px;flex-wrap:wrap}
.metric{background:#f5f7fa;border-radius:6px;padding:5px 9px;font-size:11px;color:#606266;display:flex;gap:6px;align-items:baseline}
.metric b{color:#1a2b4a;font-size:14px}.metric small{font-size:10px;color:#909399}.metric i{font-style:normal;color:#909399}
.svc-foot{font-size:11px;color:#909399;margin-top:10px;border-top:1px solid #ebeef5;padding-top:8px}
.section-header{font-size:15px;font-weight:600;color:var(--text-title,#1a2b4a);margin-bottom:12px}
.notes{margin:0;padding-left:20px;font-size:12px;color:#606266;line-height:1.9}
.more-collapse{border:1px solid #e4e7ed;border-radius:8px;background:var(--card-bg,#fff);padding:0 16px;}
.more-collapse :deep(.el-collapse-item__header){font-size:13px;color:#606266;border-bottom:none;}
.more-collapse :deep(.el-collapse-item__wrap){border-bottom:none;}
.path-note{font-size:11px;color:#909399;margin-top:8px;font-family:monospace;word-break:break-all}
@media(max-width:1200px){.service-grid{grid-template-columns:1fr 1fr}}
@media(max-width:800px){.service-grid{grid-template-columns:1fr}}
</style>
