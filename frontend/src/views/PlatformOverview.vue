<template>
  <div class="platform-page">
    <!-- 平台管理头部：对齐参考截图的「平台管理」运营视角 -->
    <div class="platform-hero">
      <div class="hero-icon">⚙️</div>
      <div>
        <h2>平台管理</h2>
        <p>提供项目管理、Kubernetes 资源管理、多集群视图、平台运维、用户角色管理、审计和运营统计能力。</p>
      </div>
      <div class="hero-version">Kubernetes {{ data.version || '-' }}</div>
    </div>

    <div class="page-toolbar">
      <div class="subtitle">数据来源：Kubernetes API · Prometheus · 平台用户数据库 · 实时采集</div>
      <div>
        <el-button size="small" @click="load" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
      </div>
    </div>

    <!-- 六个核心运营指标 -->
    <div class="stat-grid">
      <div class="stat-item"><div class="stat-label">项目（命名空间）</div><div class="stat-value">{{ data.summary?.projects ?? '-' }}</div></div>
      <div class="stat-item"><div class="stat-label">集群</div><div class="stat-value">{{ data.summary?.clusters ?? '-' }}</div></div>
      <div class="stat-item">
        <div class="stat-label">节点</div><div class="stat-value">{{ data.summary?.nodes ?? '-' }}</div>
        <div class="stat-sub ok">Ready {{ data.summary?.readyNodes ?? 0 }} · 异常 {{ data.summary?.notReadyNodes ?? 0 }}</div>
      </div>
      <div class="stat-item"><div class="stat-label">用户</div><div class="stat-value">{{ data.summary?.users ?? '-' }}</div></div>
      <div class="stat-item"><div class="stat-label">角色</div><div class="stat-value">{{ data.summary?.roles ?? '-' }}</div></div>
      <div class="stat-item"><div class="stat-label">命名空间</div><div class="stat-value">{{ data.summary?.namespaces ?? '-' }}</div></div>
    </div>

    <div class="mid-grid">
      <!-- 安装合规插件的集群/组件 -->
      <div class="panel">
        <div class="panel-title">安装合规插件的组件</div>
        <div class="plugin-body">
          <div ref="pluginChart" class="plugin-chart"></div>
          <div class="plugin-legend">
            <div class="legend-row"><span class="dot green"></span>已安装 <b>{{ data.plugins?.installed ?? 0 }}</b></div>
            <div class="legend-row"><span class="dot orange"></span>未安装 <b>{{ data.plugins?.missing ?? 0 }}</b></div>
            <div class="legend-divider"></div>
            <div v-for="p in data.plugins?.items || []" :key="p.name" class="plugin-row">
              <span class="status-dot" :class="p.installed ? 'status-ready' : 'status-failed'"></span>
              <span>{{ p.name }}</span>
              <el-tooltip :content="p.detail" placement="top"><span class="plugin-detail">{{ p.detail }}</span></el-tooltip>
            </div>
          </div>
        </div>
      </div>

      <!-- 存在违规/异常的问题 Top5 -->
      <div class="panel">
        <div class="panel-title">
          存在违规问题的项 Top 5
          <span class="panel-hint">当前告警 {{ data.violations?.alertTotal ?? 0 }} 条</span>
        </div>
        <el-table :data="data.violations?.items || []" size="small" stripe empty-text="无违规问题">
          <el-table-column label="级别" width="90">
            <template #default="{row}">
              <el-tag :type="levelTag(row.level)" size="small" effect="dark">{{ levelText(row.level) }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="name" label="问题" min-width="140" show-overflow-tooltip />
          <el-table-column prop="category" label="类别" width="100" />
          <el-table-column prop="count" label="数量" width="70" align="center" />
          <el-table-column prop="detail" label="详情" min-width="160" show-overflow-tooltip />
        </el-table>
        <div v-if="data.alertError" class="warn-line">Prometheus 不可用，告警类违规项未采集：{{ data.alertError }}</div>
      </div>
    </div>

    <!-- CPU / 内存 / 容器组：与截图同款资源概览 -->
    <div class="resource-grid">
      <div class="panel resource-card">
        <div class="panel-title">CPU（核）</div>
        <div class="gauge-wrap"><div ref="cpuGauge" class="gauge"></div></div>
        <div class="resource-foot">
          <div>请求率 <b>{{ data.resources?.cpuRequestPercent ?? 0 }}%</b></div>
          <div>使用率 <b>{{ data.resources?.cpuUsedPercent ?? 0 }}%</b></div>
          <div class="resource-total">{{ data.resources?.cpuCapacityStr || '-' }}</div>
        </div>
      </div>
      <div class="panel resource-card">
        <div class="panel-title">内存（Gi）</div>
        <div class="gauge-wrap"><div ref="memGauge" class="gauge"></div></div>
        <div class="resource-foot">
          <div>请求率 <b>{{ data.resources?.memRequestPercent ?? 0 }}%</b></div>
          <div>使用率 <b>{{ data.resources?.memUsedPercent ?? 0 }}%</b></div>
          <div class="resource-total">{{ data.resources?.memCapacityStr || '-' }}</div>
        </div>
      </div>
      <div class="panel resource-card">
        <div class="panel-title">容器组</div>
        <div class="pod-total">{{ data.resources?.podsTotal ?? 0 }}</div>
        <div class="pod-legend">
          <span class="dot green"></span>运行中 <b>{{ data.resources?.podsRunning ?? 0 }}</b>
          <span class="dot orange" style="margin-left:14px"></span>其他 <b>{{ data.resources?.podsOther ?? 0 }}</b>
        </div>
        <el-progress :percentage="podPercent" :stroke-width="12" :show-text="false" :color="podColor" />
        <div class="resource-foot" style="margin-top:14px">
          <div>运行占比 <b>{{ podPercent }}%</b></div>
          <div>用量口径 {{ data.resources?.metricsMode === 'metrics-server' ? '真实用量' : '请求估算' }}</div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted, nextTick } from 'vue'
import * as echarts from 'echarts'
import api from '../api'

const data = ref({})
const loading = ref(false)
const pluginChart = ref(null)
const cpuGauge = ref(null)
const memGauge = ref(null)
let chartInstances = []

const podPercent = computed(() => {
  const r = data.value.resources
  if (!r || !r.podsTotal) return 0
  return Math.round((r.podsRunning / r.podsTotal) * 100)
})
function podColor(v) { return v < 60 ? '#f56c6c' : v < 90 ? '#e6a23c' : '#67c23a' }

function levelTag(level) {
  if (level === 'critical') return 'danger'
  if (level === 'warning') return 'warning'
  return 'info'
}
function levelText(level) {
  if (level === 'critical') return '严重'
  if (level === 'warning') return '警告'
  return '已静默'
}

function drawGauge(el, percent, color) {
  if (!el) return null
  const chart = echarts.init(el)
  chart.setOption({
    series: [{
      type: 'gauge', startAngle: 90, endAngle: -270, radius: '96%', center: ['50%', '52%'],
      min: 0, max: 100, progress: { show: true, roundCap: true, width: 14 },
      axisLine: { roundCap: true, lineStyle: { width: 14, color: [[1, '#e9edf2']] } },
      pointer: { show: false }, axisTick: { show: false }, splitLine: { show: false }, axisLabel: { show: false },
      anchor: { show: false }, title: { show: false },
      detail: { formatter: '{value}%', offsetCenter: [0, '0%'], fontSize: 22, fontWeight: 'bold', color: '#1a2b4a' },
      data: [{ value: Number(percent || 0), itemStyle: { color } }]
    }]
  })
  return chart
}

async function drawCharts() {
  await nextTick()
  chartInstances.forEach(c => c && c.dispose())
  chartInstances = []
  const installed = data.value.plugins?.installed || 0
  const missing = data.value.plugins?.missing || 0
  if (pluginChart.value) {
    const chart = echarts.init(pluginChart.value)
    chart.setOption({
      tooltip: { trigger: 'item' },
      series: [{
        type: 'pie', radius: ['62%', '84%'], center: ['50%', '50%'],
        avoidLabelOverlap: false, label: { show: false }, labelLine: { show: false },
        data: [
          { value: installed, name: '已安装', itemStyle: { color: '#67c23a' } },
          { value: missing, name: '未安装', itemStyle: { color: '#e6a23c' } }
        ]
      }],
      graphic: [{ type: 'text', left: 'center', top: '42%', style: { text: String(installed + missing), fontSize: 26, fontWeight: 'bold', fill: '#1a2b4a' } },
                { type: 'text', left: 'center', top: '57%', style: { text: '总数', fontSize: 12, fill: '#909399' } }]
    })
    chartInstances.push(chart)
  }
  chartInstances.push(drawGauge(cpuGauge.value, data.value.resources?.cpuUsedPercent, '#409eff'))
  chartInstances.push(drawGauge(memGauge.value, data.value.resources?.memUsedPercent, '#13a8a8'))
}

async function load() {
  loading.value = true
  try {
    data.value = await api.get('/platform/overview', { silent: true })
    await drawCharts()
  } finally {
    loading.value = false
  }
}

let timer = null
onMounted(() => {
  load()
  timer = setInterval(load, 60000) // 平台级概览一分钟刷新一次，避免给 Prometheus 太大压力
})
onUnmounted(() => {
  if (timer) clearInterval(timer)
  chartInstances.forEach(c => c && c.dispose())
})
</script>

<style scoped>
.platform-page { display: flex; flex-direction: column; gap: 16px; }
.platform-hero {
  background: linear-gradient(120deg, #1d4ed8, #326ce5 58%, #4f8df7);
  color: #fff; border-radius: 12px; padding: 22px 26px; display: flex; align-items: center; gap: 18px;
  box-shadow: 0 8px 24px rgba(50,108,229,.22);
}
.hero-icon { width: 52px; height: 52px; border-radius: 14px; background: rgba(255,255,255,.18); display:grid; place-items:center; font-size:26px; }
.platform-hero h2 { margin: 0 0 6px; font-size: 24px; }
.platform-hero p { margin: 0; opacity: .9; font-size: 13px; }
.hero-version { margin-left: auto; background: rgba(255,255,255,.16); padding: 6px 12px; border-radius: 20px; font-size: 12px; }
.page-toolbar { display:flex; justify-content:space-between; align-items:center; }
.subtitle { color: var(--text-secondary, #606266); font-size: 12px; }
.stat-grid { display: grid; grid-template-columns: repeat(6, 1fr); gap: 12px; }
.stat-item { background: var(--card-bg, #fff); border: 1px solid var(--border-color, #e4e7ed); border-radius: 10px; padding: 16px; }
.stat-label { font-size: 12px; color: #909399; }
.stat-value { font-size: 27px; font-weight: 700; color: #1a2b4a; margin-top: 8px; }
.stat-sub { font-size: 11px; margin-top: 6px; }
.stat-sub.ok { color: #67c23a; }
.mid-grid { display: grid; grid-template-columns: 1fr 1.4fr; gap: 16px; }
.panel { background: var(--card-bg, #fff); border: 1px solid var(--border-color, #e4e7ed); border-radius: 10px; padding: 16px; }
.panel-title { font-weight: 600; font-size: 15px; margin-bottom: 14px; display:flex; align-items:center; gap:10px; }
.panel-hint { font-size: 11px; color: #909399; font-weight: 400; }
.plugin-body { display:flex; gap:12px; align-items:center; }
.plugin-chart { width: 170px; height: 170px; flex: 0 0 170px; }
.plugin-legend { flex: 1; min-width: 0; }
.legend-row { font-size: 13px; margin-bottom: 6px; color: #606266; }
.legend-divider { height: 1px; background: #ebeef5; margin: 10px 0; }
.plugin-row { display:flex; align-items:center; gap:6px; font-size: 12px; margin-bottom: 7px; }
.plugin-detail { margin-left:auto; max-width: 130px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; color:#909399; }
.dot { display:inline-block; width:9px; height:9px; border-radius:50%; }
.dot.green { background:#67c23a; } .dot.orange { background:#e6a23c; }
.warn-line { color:#e6a23c; font-size:12px; margin-top:10px; }
.resource-grid { display: grid; grid-template-columns: repeat(3, 1fr); gap: 16px; }
.resource-card { text-align:center; }
.gauge-wrap { display:flex; justify-content:center; }
.gauge { width: 180px; height: 130px; }
.resource-foot { display:flex; justify-content:space-around; font-size:12px; color:#606266; margin-top:8px; }
.resource-foot b { color:#1a2b4a; }
.resource-total { color:#909399; }
.pod-total { font-size: 34px; font-weight:700; color:#1a2b4a; margin: 18px 0 10px; }
.pod-legend { font-size:12px; color:#606266; margin-bottom:14px; }
@media (max-width: 1200px) {
  .stat-grid { grid-template-columns: repeat(3, 1fr); }
  .mid-grid, .resource-grid { grid-template-columns: 1fr; }
}
</style>
