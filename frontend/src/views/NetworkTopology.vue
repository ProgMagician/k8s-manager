<template>
  <div class="net-page">
    <div class="page-header">
      <div>
        <h2>网络拓扑</h2>
        <div class="subtitle">真实数据：K8s 节点状态 + blackbox-exporter 网络探测（ICMP/TCP22） · 探测 30s 一轮，页面数据手动刷新</div>
      </div>
      <el-button size="small" @click="load" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
    </div>

    <div class="stat-grid">
      <div class="stat-card">
        <div class="icon-box" style="background:#326ce5"><el-icon><Share /></el-icon></div>
        <div><div class="label">探测目标</div><div class="value">{{ d.summary?.totalTargets ?? '-' }}</div></div>
      </div>
      <div class="stat-card">
        <div class="icon-box" style="background:#67c23a"><el-icon><CircleCheck /></el-icon></div>
        <div><div class="label">在线目标</div><div class="value">{{ d.summary?.upTargets ?? '-' }}</div></div>
      </div>
      <div class="stat-card">
        <div class="icon-box" style="background:#e6a23c"><el-icon><Timer /></el-icon></div>
        <div><div class="label">内网平均时延</div><div class="value">{{ d.summary?.avgLanRttMs != null ? d.summary.avgLanRttMs.toFixed(1) + ' ms' : '-' }}</div></div>
      </div>
      <div class="stat-card">
        <div class="icon-box" style="background:#909399"><el-icon><Connection /></el-icon></div>
        <div><div class="label">WG 隧道时延</div><div class="value">{{ d.summary?.wgRttMs != null && d.summary.wgRttMs >= 0 ? d.summary.wgRttMs.toFixed(1) + ' ms' : '无数据' }}</div></div>
      </div>
    </div>

    <!-- 拓扑图：坐标手工布置（层：公网 → 云节点/WG → LAN/VIP），颜色=探测状态 -->
    <div class="topo-card">
      <div class="topo-title">物理与逻辑链路拓扑 <span class="topo-hint">节点颜色：<i class="dot" style="background:#67c23a"></i>探测正常 <i class="dot" style="background:#f56c6c"></i>失联 <i class="dot" style="background:#c0c4cc"></i>主动关机/无探测</span></div>
      <div ref="chart" class="topo-chart"></div>
    </div>

    <!-- 探测目标明细 -->
    <div class="table-card">
      <div class="section-header">探测目标明细（blackbox-exporter，Prometheus 最近 5 分钟窗口）</div>
      <el-table :data="d.probes || []" size="small" stripe>
        <el-table-column label="目标" min-width="120">
          <template #default="{row}">
            <span class="status-dot" :class="row.up ? 'status-ready' : (row.hasData ? 'status-failed' : 'status-offline')"></span>{{ row.ip }}
          </template>
        </el-table-column>
        <el-table-column prop="label" label="角色" min-width="220" show-overflow-tooltip />
        <el-table-column label="链路层" width="110"><template #default="{row}">{{ groupText(row.group) }}</template></el-table-column>
        <el-table-column label="探测方式" width="100"><template #default="{row}">{{ row.type === 'tcp22' ? 'TCP 22' : 'ICMP' }}</template></el-table-column>
        <el-table-column label="状态" width="90">
          <template #default="{row}"><el-tag size="small" :type="row.up ? 'success' : (row.hasData ? 'danger' : 'info')">{{ row.up ? '在线' : (row.hasData ? '失联' : '无数据') }}</el-tag></template>
        </el-table-column>
        <el-table-column label="时延" width="100" align="right">
          <template #default="{row}">{{ row.up && row.rttMs ? row.rttMs.toFixed(1) + ' ms' : '-' }}</template>
        </el-table-column>
        <el-table-column prop="note" label="说明" min-width="320" show-overflow-tooltip />
      </el-table>
    </div>

    <!-- 拓扑模型说明 -->
    <el-collapse class="detail-collapse">
      <el-collapse-item title="拓扑模型与链路说明">
        <ul class="notes"><li v-for="m in d.meta?.topologyModel || []" :key="m">{{ m }}</li></ul>
        <div class="path-note">采集时间：{{ d.collectedAt || '-' }} · 探测器：{{ d.meta?.prober || '-' }}</div>
      </el-collapse-item>
    </el-collapse>
  </div>
</template>

<script setup>
import { ref, onMounted, onUnmounted, nextTick } from 'vue'
import * as echarts from 'echarts'
import api from '../api'

const loading = ref(false)
const d = ref({})
const chart = ref(null)
let chartIns = null

// 拓扑手工坐标（[x, y] 越大越靠下）
// 层次：公网(60) → 云节点/WG(230) → LAN/VIP(400) → 网关/宿主机(560)
const topoNodes = [
  { ip: '198.51.100.10', name: '云节点公网 ECS\n198.51.100.10', x: 500, y: 60, group: 'internet', size: 46 },
  { ip: '10.8.0.2',     name: 'k8s-cloud01\n10.8.0.2',        x: 500, y: 230, group: 'wg', size: 44 },
  { ip: '192.0.2.10', name: 'master01\n129',  x: 300, y: 400, group: 'lan', size: 44 },
  { ip: '192.0.2.12', name: 'master02\n131',  x: 420, y: 400, group: 'lan', size: 44 },
  { ip: '192.0.2.13', name: 'master03\n132',  x: 540, y: 400, group: 'lan', size: 44 },
  { ip: '192.0.2.11', name: 'node01\n130',    x: 660, y: 400, group: 'lan', size: 44 },
  { ip: '192.0.2.15', name: 'node02\n135',    x: 780, y: 400, group: 'offline', size: 40 },
  { ip: '192.0.2.200', name: 'VIP 管理平台\n192.0.2.200', x: 480, y: 530, group: 'vip', size: 44 },
  { ip: '192.0.2.2',   name: 'NAT 网关\n192.0.2.2', x: 300, y: 640, group: 'lan', size: 44 },
  { ip: '192.0.2.1',   name: '宿主机\n192.0.2.1',   x: 130, y: 530, group: 'lan', size: 44 },
]
// 链路（source→target，可带样式标注）
const topoEdges = [
  { s: '198.51.100.10', t: '10.8.0.2', label: '公网链路 TCP22', dashed: true },
  { s: '10.8.0.2', t: '192.0.2.10', label: 'WireGuard UDP 51820', dashed: true },
  { s: '192.0.2.10', t: '192.0.2.12', label: '' },
  { s: '192.0.2.12', t: '192.0.2.13', label: '' },
  { s: '192.0.2.13', t: '192.0.2.11', label: '' },
  { s: '192.0.2.11', t: '192.0.2.15', label: '（主动关机）', dashed: true },
  { s: '192.0.2.10', t: '192.0.2.200', label: 'keepalived', dashed: false },
  { s: '192.0.2.12', t: '192.0.2.200', label: '', dashed: false },
  { s: '192.0.2.13', t: '192.0.2.200', label: '', dashed: false },
  { s: '192.0.2.2', t: '192.0.2.10', label: '' },
  { s: '192.0.2.2', t: '192.0.2.11', label: '' },
  { s: '192.0.2.2', t: '192.0.2.12', label: '' },
  { s: '192.0.2.1', t: '192.0.2.2', label: 'NAT 出网', labelShow: true },
]

function groupText(g) {
  return { internet: '公网', wg: 'WG 隧道', lan: '局域网', vip: 'VIP' }[g] || g
}

function renderChart() {
  if (!chart.value) return
  if (!chartIns) chartIns = echarts.init(chart.value)
  const probes = d.value.probes || []
  const byIp = Object.fromEntries(probes.map(p => [p.ip, p]))
  const colorUp = '#67c23a', colorDown = '#f56c6c', colorOff = '#c0c4cc'

  const nodes = topoNodes.map(n => {
    const p = byIp[n.ip]
    let color = colorOff
    if (n.group === 'offline') color = colorOff
    else if (p) color = p.up ? colorUp : colorDown
    return {
      id: n.ip,
      name: n.name,
      x: n.x, y: n.y,
      fixed: true,
      symbolSize: n.size,
      itemStyle: { color, borderColor: '#fff', borderWidth: 2 },
      label: { show: true, position: 'bottom', fontSize: 11, color: '#303133', formatter: () => n.name },
    }
  })

  const links = topoEdges.map(e => ({
    source: e.s, target: e.t,
    lineStyle: {
      type: e.dashed ? 'dashed' : 'solid',
      color: '#b0b6bf', width: 1.6,
    },
    label: e.label ? { show: true, fontSize: 10, color: '#909399', formatter: e.label } : undefined,
  }))

  // 失联边高亮红
  for (const e of links) {
    const a = byIp[e.source], b = byIp[e.target]
    const srcDown = topoNodes.find(n => n.ip === e.source)?.group === 'offline'
    if ((a && !a.up && a.hasData) || (b && !b.up && b.hasData) || (e.t === '192.0.2.15')) {
      e.lineStyle.color = (srcDown || e.t === '192.0.2.15') ? '#c0c4cc' : '#f56c6c'
    }
  }

  chartIns.setOption({
    layout: 'none',
    roam: true,
    tooltip: {
      formatter: (p) => {
        if (p.dataType === 'node') {
          const pr = byIp[p.data.id]
          if (p.data.id === '192.0.2.15') return 'k8s-node02 · 主动关机（用户确认），不参与探测'
          if (!pr) return p.data.name
          return `${pr.ip}<br/>${pr.label}<br/>${pr.type === 'tcp22' ? 'TCP22' : 'ICMP'}：${pr.up ? '在线' : '失联'}${pr.up ? ' · ' + pr.rttMs.toFixed(1) + ' ms' : ''}`
        }
        return `${p.data.source} → ${p.data.target}`
      },
    },
    series: [{ type: 'graph', layout: 'none', data: nodes, links, edgeSymbol: ['none', 'arrow'], edgeSymbolSize: 8 }],
  }, true)
}

function onResize() { if (chartIns) chartIns.resize() }

async function load() {
  loading.value = true
  try {
    d.value = await api.get('/network/topology', { silent: true })
    await nextTick()
    renderChart()
  } catch (e) {} finally {
    loading.value = false
  }
}

onMounted(() => { load(); window.addEventListener('resize', onResize) })
onUnmounted(() => {
  window.removeEventListener('resize', onResize)
  if (chartIns) chartIns.dispose()
})
</script>

<style scoped>
.net-page { display: flex; flex-direction: column; gap: 16px; }
.stat-grid { display: grid; grid-template-columns: repeat(4, 1fr); gap: 16px; }
.topo-card { background: #fff; border: 1px solid var(--border, #dcdfe6); border-radius: 4px; padding: 12px 16px; }
.topo-title { font-size: 15px; font-weight: 600; color: var(--text-title, #1a2b4a); margin-bottom: 8px; }
.topo-hint { font-size: 12px; font-weight: 400; color: var(--text-muted, #909399); margin-left: 12px; }
.topo-hint .dot { display: inline-block; width: 9px; height: 9px; border-radius: 50%; margin: 0 3px 0 10px; }
.topo-chart { height: 560px; width: 100%; }
.section-header { font-size: 15px; font-weight: 600; color: var(--text-title, #1a2b4a); margin-bottom: 12px; }
.detail-collapse :deep(.el-collapse-item__header) { font-weight: 600; }
.notes { margin: 0; padding-left: 20px; font-size: 12px; color: #606266; line-height: 1.9; }
.path-note { font-size: 11px; color: #909399; margin-top: 8px; font-family: monospace; }
@media (max-width: 1200px) { .stat-grid { grid-template-columns: 1fr 1fr; } }
</style>
