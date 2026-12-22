<template>
  <div>
    <div class="page-header">
      <div>
        <h2>Dashboard</h2>
        <div class="subtitle">
          集群实时概览 · {{ ov.version }} · 数据来自 {{ ov.metricsMode === 'metrics-server' ? 'Metrics Server（真实用量）' : '资源请求估算' }}
          <span v-if="lastUpdated" style="color:#409eff;font-weight:500"> · 最后更新 {{ lastUpdated }}</span>
          <span v-if="loadError" style="color:#f56c6c;font-weight:500"> · {{ loadError }}</span>
        </div>
      </div>
      <div style="display:flex;align-items:center;gap:10px">
        <el-switch v-model="autoRefresh" active-text="自动刷新" inline-prompt size="small" @change="onAutoRefreshChange" />
        <el-button @click="load" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
      </div>
    </div>

    <div class="stat-grid">
      <div class="stat-card">
        <div class="icon-box" style="background:#326ce5"><el-icon><Monitor /></el-icon></div>
        <div><div class="label">节点数</div><div class="value">{{ ov.nodes }}</div><div class="trend">{{ ov.readyNodes }} 个 Ready</div></div>
      </div>
      <div class="stat-card">
        <div class="icon-box" style="background:#13a8a8"><el-icon><Box /></el-icon></div>
        <div><div class="label">Pod 总数</div><div class="value">{{ ov.pods }}</div><div class="trend">{{ ov.runningPods }} 个 Running</div></div>
      </div>
      <div class="stat-card">
        <div class="icon-box" style="background:#e6a23c"><el-icon><Folder /></el-icon></div>
        <div><div class="label">命名空间</div><div class="value">{{ ov.namespaces }}</div></div>
      </div>
      <div class="stat-card">
        <div class="icon-box" style="background:#67c23a"><el-icon><Cpu /></el-icon></div>
        <div><div class="label">集群容量</div><div class="value" style="font-size:20px">{{ ov.cpuCapacityStr }}</div><div class="trend">{{ ov.memCapacityStr }} 内存</div></div>
      </div>
    </div>

    <div class="chart-grid">
      <div class="chart-card">
        <h3>内存使用率</h3>
        <div ref="memChart" class="chart-box"></div>
        <div style="display:flex;justify-content:space-around;text-align:center;margin-top:8px">
          <div><div style="color:#909399;font-size:12px">Used</div><div style="font-weight:600;font-size:16px">{{ ov.memUsedStr }}</div></div>
          <div><div style="color:#909399;font-size:12px">Total</div><div style="font-weight:600;font-size:16px">{{ ov.memCapacityStr }}</div></div>
        </div>
      </div>
      <div class="chart-card">
        <h3>CPU 使用率</h3>
        <div ref="cpuChart" class="chart-box"></div>
        <div style="display:flex;justify-content:space-around;text-align:center;margin-top:8px">
          <div><div style="color:#909399;font-size:12px">Used</div><div style="font-weight:600;font-size:16px">{{ ov.cpuUsedStr }}</div></div>
          <div><div style="color:#909399;font-size:12px">Total</div><div style="font-weight:600;font-size:16px">{{ ov.cpuCapacityStr }}</div></div>
        </div>
      </div>
    </div>

    <div class="table-card">
      <div class="page-header" style="margin-bottom:12px">
        <h3 style="font-size:15px">节点资源使用</h3>
        <el-button link type="primary" @click="$router.push('/nodes')">查看全部节点 →</el-button>
      </div>
      <el-table :data="nodes" stripe style="width:100%" size="small">
        <el-table-column prop="name" label="节点名称" min-width="130">
          <template #default="{row}"><span class="status-dot" :class="row.status==='Ready'?'status-ready':'status-failed'"></span>{{ row.name }}</template>
        </el-table-column>
        <el-table-column prop="roles" label="角色" width="120" />
        <el-table-column prop="internalIP" label="IP" width="130" />
        <el-table-column prop="pods" label="Pod 数" width="80" align="center" />
        <el-table-column label="CPU" min-width="160">
          <template #default="{row}">
            <div style="font-size:12px">{{ row.cpuUsedStr }} / {{ row.cpuCapStr }} cores</div>
            <el-progress :percentage="row.cpuPercent" :stroke-width="6" :show-text="false" :color="pctColor" />
          </template>
        </el-table-column>
        <el-table-column label="内存" min-width="160">
          <template #default="{row}">
            <div style="font-size:12px">{{ row.memUsedStr }} / {{ row.memCapStr }}</div>
            <el-progress :percentage="row.memPercent" :stroke-width="6" :show-text="false" :color="pctColor" />
          </template>
        </el-table-column>
        <!-- 磁盘使用率：来自 node-exporter 的根分区（/）指标 -->
        <el-table-column label="磁盘 (/)" min-width="160">
          <template #default="{row}">
            <template v-if="row.diskCapStr && row.diskCapStr !== '-'">
              <div style="font-size:12px">{{ row.diskUsedStr }} / {{ row.diskCapStr }}</div>
              <el-progress :percentage="row.diskPercent" :stroke-width="6" :show-text="false" :color="pctColor" />
            </template>
            <span v-else style="color:#909399;font-size:12px">无数据</span>
          </template>
        </el-table-column>
        <el-table-column prop="version" label="版本" width="100" />
      </el-table>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted, onUnmounted, nextTick } from 'vue'
import * as echarts from 'echarts'
import api from '../api'

const ov = ref({ version: '-', nodes: 0, pods: 0, runningPods: 0, namespaces: 0, cpuCapacityStr: '-', memCapacityStr: '-', cpuUsedStr: '-', memUsedStr: '-', cpuUsedPercent: 0, memUsedPercent: 0, metricsMode: '' })
const nodes = ref([])
const loading = ref(false)
const memChart = ref(null)
const cpuChart = ref(null)
const autoRefresh = ref(true)      // 自动刷新开关，默认开启
const lastUpdated = ref('')        // 最近一次刷新时间（HH:MM:SS）
const loadError = ref('')          // 加载失败提示
let memInst, cpuInst
let refreshTimer = null            // 定时器句柄
const REFRESH_MS = 30000            // 刷新间隔：30 秒

function pctColor(v) { return v < 50 ? '#67c23a' : v < 80 ? '#e6a23c' : '#f56c6c' }

function gauge(el, percent, label) {
  if (!el) return
  const chart = echarts.init(el)
  chart.setOption({
    series: [{
      type: 'gauge', startAngle: 90, endAngle: -270,
      radius: '92%', center: ['50%', '55%'],
      min: 0, max: 100,
      progress: { show: true, roundCap: true, width: 18 },
      axisLine: { roundCap: true, lineStyle: { width: 18, color: [[1, '#e9edf2']] } },
      pointer: { show: false },
      axisTick: { show: false }, splitLine: { show: false },
      axisLabel: { show: false },
      anchor: { show: false },
      title: { show: false },
      detail: {
        valueAnimation: true, formatter: '{value}%',
        offsetCenter: [0, '0%'], fontSize: 28, fontWeight: 'bold', color: '#1a2b4a'
      },
      data: [{ value: percent, itemStyle: { color: percent < 50 ? '#67c23a' : percent < 80 ? '#e6a23c' : '#f56c6c' } }]
    }]
  })
  return chart
}

async function load() {
  loading.value = true
  try {
    const [o, n] = await Promise.all([api.get('/overview'), api.get('/nodes')])
    ov.value = o
    nodes.value = n.items || []
    await nextTick()
    if (memInst) memInst.dispose()
    if (cpuInst) cpuInst.dispose()
    memInst = gauge(memChart.value, o.memUsedPercent, '内存')
    cpuInst = gauge(cpuChart.value, o.cpuUsedPercent, 'CPU')
    // 记录刷新时间，让用户看到数据是活的
    lastUpdated.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
    loadError.value = ''           // 成功则清除错误提示
  } catch (e) {
    // 保留上一次数据，明确告知加载失败（不再静默吞异常）
    loadError.value = '加载失败，正在重试（' + (e?.response?.data?.error || e?.message || '网络异常') + '）'
  } finally { loading.value = false }
}

// 启动/停止自动刷新定时器
function startTimer() {
  stopTimer()
  refreshTimer = setInterval(load, REFRESH_MS)
}
function stopTimer() {
  if (refreshTimer) { clearInterval(refreshTimer); refreshTimer = null }
}
function onAutoRefreshChange(val) { val ? startTimer() : stopTimer() }

onMounted(() => { load(); if (autoRefresh.value) startTimer() })
onUnmounted(stopTimer)  // 离开页面时清理，避免内存泄漏
</script>
