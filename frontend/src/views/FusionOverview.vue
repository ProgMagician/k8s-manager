<template>
  <div class="fusion-page">
    <div class="page-header">
      <div>
        <h2>云原生能力全景</h2>
        <div class="subtitle">数据实时取自 Kubernetes / Prometheus / Harbor / etcd<span v-if="data.configVersion"> · 配置版本 {{ data.configVersion }}</span></div>
      </div>
      <el-button size="small" @click="load" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
    </div>

    <el-alert v-if="(data.errors || []).length" type="warning" :closable="false" show-icon
      :title="`部分数据源采集失败（${data.errors.length} 项），相关卡片显示为空或 0`"
      :description="data.errors.join('；')" />

    <div class="stat-grid">
      <div class="stat-card"><div class="icon-box" style="background:#326ce5"><el-icon><Monitor /></el-icon></div><div><div class="label">Ready 节点</div><div class="value">{{ data.summary?.nodes ?? '-' }}<small>/{{ data.summary?.nodesTotal ?? '-' }}</small></div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#13a8a8"><el-icon><Box /></el-icon></div><div><div class="label">运行容器组</div><div class="value">{{ data.summary?.pods ?? '-' }}</div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#e6a23c"><el-icon><Folder /></el-icon></div><div><div class="label">命名空间</div><div class="value">{{ data.summary?.namespaces ?? '-' }}</div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#67c23a"><el-icon><Grid /></el-icon></div><div><div class="label">CNI</div><div class="value text-value">{{ data.summary?.cni || '-' }}</div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#909399"><el-icon><DataAnalysis /></el-icon></div><div><div class="label">CRD（可纳管 Operator）</div><div class="value">{{ data.summary?.crds ?? '-' }}</div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#326ce5"><el-icon><Cpu /></el-icon></div><div><div class="label">已具备能力</div><div class="value">{{ readyCount }}<small>/{{ (data.capabilities || []).length }}</small></div></div></div>
    </div>

    <div class="main-grid">
      <div class="panel">
        <div class="panel-title">能力成熟度雷达 <span class="panel-hint">实测信号打分：具备 100 / 部分 60 / 缺失 20</span></div>
        <div ref="radar" class="radar"></div>
      </div>
      <div class="panel">
        <div class="panel-title">能力地图 <span class="panel-hint">点击卡片下方链接查看对应专题</span></div>
        <div class="cap-grid">
          <div v-for="cap in data.capabilities || []" :key="cap.key" class="cap-card" :class="cap.status">
            <div class="cap-head">
              <span class="cap-name">{{ cap.name }}</span>
              <el-tag size="small" :type="statusTag(cap.status)">{{ statusText(cap.status) }}</el-tag>
            </div>
            <div class="cap-detail">{{ cap.detail }}</div>
            <div class="cap-metrics">
              <span v-for="m in cap.metrics || []" :key="m.label" class="cap-metric">
                <b>{{ m.value ?? '-' }}</b><em>{{ m.label }}</em><i v-if="m.kind === 'planned'">规划</i>
              </span>
            </div>
            <div class="cap-foot">
              <span class="cap-ref">{{ cap.docRef }}</span>
              <router-link :to="linkOf(cap.key)">{{ linkText(cap.key) }} →</router-link>
            </div>
            <div v-if="cap.hint" class="cap-hint">{{ cap.hint }}</div>
          </div>
        </div>
      </div>
    </div>

    <!-- 低频信息收进默认折叠面板：文档映射与规划配置路径 -->
    <el-collapse class="more-collapse">
      <el-collapse-item name="more">
        <template #title><el-icon><InfoFilled /></el-icon>&nbsp;文档到功能的映射与规划配置（低频信息，点击展开）</template>
        <div class="path-hint" style="margin-bottom:10px">规划配置：{{ data.configPath || 'config/fusion-config.json' }} · 实测信号与文档规划值分列标注</div>
        <el-table :data="mapping" size="small" stripe border>
          <el-table-column prop="source" label="来源文档" width="190" />
          <el-table-column prop="concept" label="核心理念" min-width="280" show-overflow-tooltip />
          <el-table-column prop="feature" label="平台落地功能" min-width="180" />
          <el-table-column label="入口" width="120">
            <template #default="{ row }"><router-link v-if="row.to" :to="row.to">{{ row.entry }}</router-link><span v-else>{{ row.entry }}</span></template>
          </el-table-column>
        </el-table>
      </el-collapse-item>
    </el-collapse>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted, nextTick } from 'vue'
import * as echarts from 'echarts'
import api from '../api'

const data = ref({})
const loading = ref(false)
const radar = ref(null)
let chart = null

const readyCount = computed(() => (data.value.capabilities || []).filter(c => c.status === 'ready').length)

const mapping = [
  { source: '安迪苏云原生平台交流 V1.5', concept: '多租户 RBAC / 网络管理 / 存储管理 / 全栈安全 / 组件市场', feature: '能力全景 + 租户配额', to: '/fusion/tenants', entry: '租户配额' },
  { source: '安迪苏云原生平台交流 V1.5', concept: '数据服务（实例/备份/监控）+ MySQL MGR 高可用', feature: '数据服务主备态势', to: '/fusion/dataservices', entry: '数据服务' },
  { source: '边缘计算方案', concept: '云边协同 / 边缘自治 / Chart 批量下发 / 多组网适配', feature: '边缘站点纳管与下发计划', to: '/fusion/edge', entry: '边缘站点' },
  { source: '全栈容灾方案', concept: '平台/数据/应用/服务/发布/网络六层容灾 + RTO/RPO', feature: '六层容灾态势与演练登记', to: '/fusion/dr', entry: '容灾中心' },
  { source: '三份文档共同要求', concept: '全过程操作可审计、可追溯', feature: '审计日志 + 融合活动日志', to: '/audit', entry: '审计日志' }
]

function statusTag(s) { return s === 'ready' ? 'success' : s === 'partial' ? 'warning' : 'info' }
function statusText(s) { return s === 'ready' ? '已具备' : s === 'partial' ? '部分具备' : '待建设' }
function linkOf(k) { return { tenant: '/fusion/tenants', network: '/resource/services', storage: '/resource/persistentvolumeclaims', security: '/audit', data: '/fusion/dataservices', edge: '/fusion/edge', dr: '/fusion/dr', market: '/fusion/dataservices' }[k] || '/dashboard' }
function linkText(k) { return { tenant: '租户配额', network: '服务网络', storage: '存储管理', security: '审计日志', data: '数据服务', edge: '边缘站点', dr: '容灾中心', market: '数据服务' }[k] || '查看' }

async function drawRadar() {
  await nextTick()
  if (!radar.value) return
  if (chart) chart.dispose()
  chart = echarts.init(radar.value)
  const caps = data.value.capabilities || []
  const score = s => s === 'ready' ? 100 : s === 'partial' ? 60 : 20
  chart.setOption({
    tooltip: { trigger: 'item' },
    radar: {
      indicator: caps.map(c => ({ name: c.name.replace('与', ''), max: 100 })),
      radius: '65%', center: ['50%', '52%'],
      axisName: { color: '#606266', fontSize: 11 },
      splitArea: { areaStyle: { color: ['rgba(64,158,255,.04)', 'rgba(64,158,255,.09)'] } },
      splitLine: { lineStyle: { color: '#dfe6f0' } },
      axisLine: { lineStyle: { color: '#dfe6f0' } }
    },
    series: [{
      type: 'radar', symbolSize: 5,
      data: [{ value: caps.map(c => score(c.status)), name: '能力成熟度',
        areaStyle: { color: 'rgba(64,158,255,.25)' },
        lineStyle: { color: '#326ce5', width: 2 },
        itemStyle: { color: '#326ce5' } }]
    }]
  })
}

async function load() {
  loading.value = true
  try {
    data.value = await api.get('/fusion/overview', { silent: true })
    await drawRadar()
  } finally { loading.value = false }
}

let timer = null
onMounted(() => { load(); timer = setInterval(load, 60000) })
onUnmounted(() => { if (timer) clearInterval(timer); if (chart) chart.dispose() })
</script>

<style scoped>
.fusion-page { display:flex; flex-direction:column; gap:16px; }
.path-hint { color:#909399; font-family:monospace; font-size:12px; }
.more-collapse{border:1px solid #e4e7ed;border-radius:8px;background:var(--card-bg,#fff);padding:0 16px;}
.more-collapse :deep(.el-collapse-item__header){font-size:13px;color:#606266;border-bottom:none;}
.more-collapse :deep(.el-collapse-item__wrap){border-bottom:none;}
.more-collapse a{color:#326ce5;text-decoration:none;}
.stat-card .value small { font-size:13px; color:#909399; font-weight:400; }
.stat-card .value.text-value { font-size:18px; line-height:32px; }
.main-grid { display:grid; grid-template-columns:340px 1fr; gap:16px; }
.panel { background:var(--card-bg,#fff); border-radius:var(--card-radius,8px); padding:20px; box-shadow:var(--card-shadow,0 1px 4px rgba(0,0,0,.06)); }
.panel-title { font-size:15px; font-weight:600; color:var(--text-title,#1a2b4a); margin-bottom:12px; display:flex; align-items:center; gap:10px; }
.panel-hint { font-size:11px; color:#909399; font-weight:400; }
.radar { width:100%; height:340px; }
.cap-grid { display:grid; grid-template-columns:repeat(2,1fr); gap:12px; }
.cap-card { border:1px solid #e4e7ed; border-radius:8px; padding:12px 14px; background:#fff; }
.cap-head { display:flex; justify-content:space-between; align-items:center; gap:8px; }
.cap-name { font-weight:600; font-size:14px; }
.cap-detail { font-size:12px; color:#606266; margin:8px 0; min-height:32px; line-height:1.5; }
.cap-metrics { display:flex; gap:16px; flex-wrap:wrap; margin-bottom:8px; }
.cap-metric { display:flex; align-items:baseline; gap:4px; font-size:12px; color:#606266; }
.cap-metric b { font-size:16px; color:#1a2b4a; }
.cap-metric em { font-style:normal; color:#909399; }
.cap-metric i { font-style:normal; font-size:10px; color:#909399; border:1px dashed #c0c4cc; border-radius:4px; padding:0 3px; }
.cap-foot { display:flex; justify-content:space-between; align-items:center; border-top:1px solid #ebeef5; padding-top:8px; font-size:11px; }
.cap-foot a { color:#326ce5; text-decoration:none; }
.cap-ref { color:#909399; }
.cap-hint { font-size:11px; color:#e6a23c; margin-top:6px; line-height:1.5; }
.source-panel a { color:#326ce5; text-decoration:none; }
@media (max-width:1400px){ .main-grid{grid-template-columns:1fr;} .cap-grid{grid-template-columns:1fr;} }
</style>
