<template>
  <el-dialog :model-value="modelValue" @update:model-value="$emit('update:modelValue', $event)" :title="`Pod 监控 · ${namespace}/${pod}`" width="min(1100px, 96vw)" @opened="load" @closed="close">
    <div class="monitor-toolbar">
      <el-select v-model="windowSeconds" style="width:150px" @change="load"><el-option v-for="w in windows" :key="w.value" :label="w.label" :value="w.value" /></el-select>
      <el-button :loading="loading" @click="load">刷新</el-button>
      <el-switch v-model="autoRefresh" active-text="每 30 秒刷新" />
      <span v-if="updated">更新于 {{ updated }}</span>
    </div>
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
    <el-alert title="CPU 单位为核，内存为工作集；速率为近 5 分钟平均。缺数据不代表零。" type="info" :closable="false" />
    <div v-loading="loading" class="pod-metric-grid">
      <section v-for="group in groups" :key="group.title" class="pod-metric-card">
        <h3>{{ group.title }}</h3>
        <div class="pod-metric-values"><span v-for="key in group.keys" :key="key">{{ labels[key] }} <b>{{ format(metrics[key]?.current, group.unit) }}</b><small v-if="metrics[key]?.status === 'error'"> 查询失败</small></span></div>
        <div :ref="el => setChartEl(group.title, el)" class="pod-metric-chart"></div>
        <div v-if="group.keys.every(key => metrics[key]?.status !== 'ok')" class="pod-no-data">{{ loading ? '正在查询…' : '暂无可用数据（not available）' }}</div>
      </section>
    </div>
    <p class="pod-scope">{{ scope || '数据源：Prometheus / kubelet cAdvisor。IOPS 是每秒完成的读写次数；不是 HTTP 请求数，不代表 PVC 容量。' }}</p>
  </el-dialog>
</template>

<script setup>
import { ref, watch, nextTick, onBeforeUnmount } from 'vue'
import * as echarts from 'echarts'
import api from '../api'
const props = defineProps({ modelValue: Boolean, namespace: String, pod: String })
defineEmits(['update:modelValue'])
const windowSeconds = ref(3600), autoRefresh = ref(false), loading = ref(false), error = ref(''), metrics = ref({}), scope = ref(''), updated = ref('')
const windows = [{ label: '最近 15 分钟', value: 900 }, { label: '最近 1 小时', value: 3600 }, { label: '最近 6 小时', value: 21600 }, { label: '最近 24 小时', value: 86400 }]
const groups = [{ title: 'CPU', keys: ['cpuCores'], unit: 'cores' }, { title: '内存工作集', keys: ['memoryBytes'], unit: 'bytes' }, { title: '网络 Rx / Tx', keys: ['networkRx', 'networkTx'], unit: 'B/s' }, { title: '磁盘读写吞吐', keys: ['diskRead', 'diskWrite'], unit: 'B/s' }, { title: '磁盘读写 IOPS', keys: ['readIOPS', 'writeIOPS'], unit: 'IOPS' }]
const labels = { cpuCores: 'CPU', memoryBytes: '内存', networkRx: '接收', networkTx: '发送', diskRead: '读', diskWrite: '写', readIOPS: '读', writeIOPS: '写' }
const elements = new Map(), charts = new Map()
let timer, generation = 0, activeController
function setChartEl(key, el) { if (el) elements.set(key, el) }
function format(value, unit) {
  if (value === null || value === undefined || !Number.isFinite(Number(value))) return '不可用'
  const n = Number(value)
  if (unit === 'cores') return `${n.toFixed(3)} 核`
  if (unit === 'IOPS') return `${n.toFixed(2)} 次/s`
  let i = 0, v = n
  while (Math.abs(v) >= 1024 && i < 4) { v /= 1024; i++ }
  return `${v.toFixed(2)} ${['B', 'KiB', 'MiB', 'GiB', 'TiB'][i]}${unit === 'B/s' ? '/s' : ''}`
}
function render() {
  for (const group of groups) {
    const el = elements.get(group.title)
    if (!el) continue
    let chart = charts.get(group.title)
    if (!chart) { chart = echarts.init(el); charts.set(group.title, chart) }
    chart.setOption({ animation: false, color: ['#409eff', '#67c23a'], grid: { left: 80, right: 20, top: 28, bottom: 30 }, tooltip: { trigger: 'axis', valueFormatter: v => format(v, group.unit) }, legend: { data: group.keys.map(k => labels[k]) }, xAxis: { type: 'time' }, yAxis: { type: 'value', min: 0, axisLabel: { formatter: v => format(v, group.unit) } }, series: group.keys.map(key => ({ name: labels[key], type: 'line', showSymbol: false, connectNulls: false, data: (metrics.value[key]?.points || []).map(([t, v]) => [t * 1000, v]) })) }, true)
    chart.resize()
  }
}
async function load() {
  if (!props.modelValue) return
  const id = ++generation
  activeController?.abort()
  const controller = new AbortController(); activeController = controller
  loading.value = true; error.value = ''; metrics.value = {}; updated.value = ''
  try {
    const end = Math.floor(Date.now() / 1000)
    const path = `/pods/${encodeURIComponent(props.namespace)}/${encodeURIComponent(props.pod)}/monitor`
    const [history, instant] = await Promise.all([
      api.get(path, { params: { start: end - windowSeconds.value, end, step: Math.max(15, Math.ceil(windowSeconds.value / 240)) }, signal: controller.signal, silent: true }),
      api.get(path, { params: { time: end }, signal: controller.signal, silent: true })
    ])
    if (id !== generation) return
    metrics.value = Object.fromEntries(Object.entries(history.metrics).map(([key, metric]) => [key, { ...metric, current: instant.metrics[key]?.current ?? null, status: metric.status === 'error' || instant.metrics[key]?.status === 'error' ? 'error' : metric.status }]))
    scope.value = instant.scope
    updated.value = new Date().toLocaleTimeString()
    if (Object.values(metrics.value).some(m => m.status === 'error')) error.value = '部分指标查询失败；不可用项未填零，可稍后刷新。'
  } catch (e) {
    if (id === generation && e.code !== 'ERR_CANCELED') error.value = e.response?.data?.error || '监控查询失败，请稍后重试'
  } finally {
    if (id === generation) { loading.value = false; await nextTick(); render() }
  }
}
function close() { generation++; activeController?.abort(); loading.value = false; metrics.value = {}; scope.value = ''; error.value = ''; updated.value = ''; for (const chart of charts.values()) chart.dispose(); charts.clear() }
function resize() { for (const chart of charts.values()) chart.resize() }
watch(() => [props.namespace, props.pod], () => { if (props.modelValue) load() })
timer = setInterval(() => { if (autoRefresh.value && props.modelValue && !loading.value) load() }, 30000)
window.addEventListener('resize', resize)
onBeforeUnmount(() => { close(); clearInterval(timer); window.removeEventListener('resize', resize) })
</script>

<style scoped>
.monitor-toolbar { display:flex; align-items:center; gap:12px; flex-wrap:wrap; margin-bottom:14px; }
.pod-metric-grid { display:grid; grid-template-columns:repeat(auto-fit,minmax(360px,1fr)); gap:14px; margin-top:16px; }
.pod-metric-card { border:1px solid var(--el-border-color); border-radius:8px; padding:14px; min-width:0; }
.pod-metric-card h3 { margin:0 0 12px; }
.pod-metric-values { display:flex; gap:18px; flex-wrap:wrap; }
.pod-metric-chart { height:230px; }
.pod-no-data,.pod-scope { color:var(--el-text-color-secondary); font-size:13px; line-height:1.7; }
@media(max-width:600px) { .pod-metric-grid { grid-template-columns:1fr; } }
</style>
