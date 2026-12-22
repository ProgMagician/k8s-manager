<template>
  <div class="logs-page">
    <el-card shadow="never">
      <template #header>
        <div class="card-head">
          <div>
            <span class="title">ELK 日志中心</span>
            <span class="sub">Fluent Bit 采集 · Elasticsearch 存储 · 全文检索</span>
          </div>
          <div class="actions">
            <el-tag :type="health?.status === 'green' ? 'success' : health?.status === 'yellow' ? 'warning' : 'danger'" size="small">
              {{ healthOk ? '● ES ' + (health?.status || 'unknown') : '● ES 离线' }}
            </el-tag>
            <el-switch v-model="autoRefresh" size="small" active-text="自动刷新" @change="onAutoRefresh" />
            <el-button type="primary" :loading="loading" @click="search">
              <el-icon><Search /></el-icon>&nbsp;查询日志
            </el-button>
          </div>
        </div>
      </template>

      <!-- ES 离线降级提示：日志服务跑在 master01 上，节点维护/重启期间会短暂不可用，恢复后自动重连 -->
      <el-alert v-if="!healthOk" type="warning" :closable="false" show-icon style="margin-bottom:14px"
                title="日志服务（Elasticsearch）暂不可用">
        <template #default>
          <span style="font-size:12px">ES 当前运行在 master01 节点，该节点关机或重启期间日志检索会暂时中断；历史日志保存在本地磁盘不会丢失，节点恢复后会自动重连并补齐。此期间其它功能不受影响。</span>
        </template>
      </el-alert>

      <!-- 概况统计条 -->
      <el-row :gutter="12" class="stat-row" v-if="healthOk">
        <el-col :span="6"><div class="stat-box"><div class="stat-num">{{ health.totalDocs?.toLocaleString() }}</div><div class="stat-label">日志文档总数</div></div></el-col>
        <el-col :span="6"><div class="stat-box"><div class="stat-num">{{ health.indexCount }}</div><div class="stat-label">日志索引（天）</div></div></el-col>
        <el-col :span="6"><div class="stat-box"><div class="stat-num">{{ health.nodes }}</div><div class="stat-label">ES 节点数</div></div></el-col>
        <el-col :span="6"><div class="stat-box"><div class="stat-num">{{ health.unassignedShards }}</div><div class="stat-label">未分配分片</div></div></el-col>
      </el-row>

      <!-- 搜索条件 -->
      <el-form :inline="true" class="filter-form" size="small">
        <el-form-item label="关键词">
          <el-input v-model="filters.q" placeholder="支持全文 / 字段检索，如 ERROR、OOM" clearable style="width:240px" @keyup.enter="search" />
        </el-form-item>
        <el-form-item label="命名空间">
          <el-select v-model="filters.namespace" filterable clearable placeholder="全部" style="width:150px">
            <el-option v-for="n in namespaces" :key="n.name" :label="n.name + ' (' + n.count + ')'" :value="n.name" />
          </el-select>
        </el-form-item>
        <el-form-item label="Pod">
          <el-select v-model="filters.pod" filterable clearable :loading="podsLoading"
                     placeholder="全部 Pod" style="width:220px"
                     @visible-change="onPodVisible">
            <el-option v-for="p in pods" :key="p.name" :label="p.name + ' (' + p.count + ')'" :value="p.name" />
          </el-select>
        </el-form-item>
        <el-form-item label="级别">
          <el-select v-model="filters.level" clearable placeholder="全部" style="width:110px">
            <el-option label="ERROR" value="ERROR" />
            <el-option label="WARN" value="WARN" />
            <el-option label="INFO" value="INFO" />
          </el-select>
        </el-form-item>
        <el-form-item label="时间">
          <el-select v-model="filters.range" style="width:110px">
            <el-option label="15 分钟" value="15m" />
            <el-option label="1 小时" value="1h" />
            <el-option label="6 小时" value="6h" />
            <el-option label="24 小时" value="24h" />
            <el-option label="7 天" value="7d" />
            <el-option label="30 天" value="30d" />
          </el-select>
        </el-form-item>
      </el-form>

      <el-alert v-if="!searched && !loading" title="设置条件后点击「查询日志」，默认查询最近 1 小时" type="info" :closable="false" show-icon />

      <!-- 结果 -->
      <div v-if="searched">
        <div class="result-bar">
          <span>共 <b>{{ total.toLocaleString() }}</b> 条匹配日志 · 耗时 {{ took }}ms</span>
          <span class="spacer"></span>
          <el-button size="small" @click="exportCsv" :disabled="!rows.length"><el-icon><Download /></el-icon>&nbsp;导出 CSV</el-button>
        </div>
        <el-table :data="rows" stripe size="small" v-loading="loading" max-height="560" row-key="time" :row-class-name="rowClass">
          <el-table-column prop="time" label="时间" width="185">
            <template #default="{row}">{{ fmtTime(row.time) }}</template>
          </el-table-column>
          <el-table-column label="级别" width="80">
            <template #default="{row}"><el-tag :type="levelType(row.message)" size="small">{{ levelText(row.message) }}</el-tag></template>
          </el-table-column>
          <el-table-column prop="namespace" label="命名空间" width="120" show-overflow-tooltip />
          <el-table-column prop="pod" label="Pod" width="160" show-overflow-tooltip />
          <el-table-column prop="container" label="容器" width="110" show-overflow-tooltip />
          <el-table-column prop="message" label="日志内容" min-width="320">
            <template #default="{row}"><span class="log-msg">{{ row.message }}</span></template>
          </el-table-column>
        </el-table>
        <div class="pager">
          <el-pagination
            background layout="total, sizes, prev, pager, next" small
            :total="total" v-model:current-page="page" v-model:page-size="pageSize"
            :page-sizes="[50, 100, 200, 500]" @current-change="onPage" @size-change="onSize"
          />
        </div>
      </div>
    </el-card>
  </div>
</template>

<script setup>
import { ref, watch, onMounted, onUnmounted } from 'vue'
import { ElMessage } from 'element-plus'
import api from '../api'

const loading = ref(false)
const health = ref(null)
const healthOk = ref(false)
const namespaces = ref([])
const pods = ref([])
const podsLoading = ref(false)
const autoRefresh = ref(false)
const searched = ref(false)
const rows = ref([])
const total = ref(0)
const took = ref(0)
const page = ref(1)
const pageSize = ref(100)
let timer = null
let healthTimer = null            // ES 健康探测定时器（离线时也持续探测，自动重连）
const wasOnline = ref(false)       // 上次探测时 ES 是否在线，用于识别"从离线恢复"

const filters = ref({ q: '', namespace: '', pod: '', level: '', range: '1h' })

onMounted(async () => {
  await loadHealth()
  await loadNamespaces()
  await loadPods()
})

// 命名空间变化时，清空已选 Pod 并按新命名空间重新加载 Pod 列表（避免选到别的命名空间的同名 Pod）
watch(() => filters.value.namespace, () => {
  filters.value.pod = ''
  loadPods()
})

onUnmounted(() => {
  if (timer) clearInterval(timer)
  if (healthTimer) clearTimeout(healthTimer)
})

async function loadNamespaces() {
  try {
    // silent：ES 离线时由页面顶部提示条统一说明，不弹全局红条
    const ns = await api.get('/elk/namespaces', { silent: true })
    namespaces.value = ns.items || []
  } catch (e) { /* 降级：命名空间下拉为空 */ }
}

async function loadPods() {
  podsLoading.value = true
  try {
    const params = {}
    if (filters.value.namespace) params.namespace = filters.value.namespace
    const res = await api.get('/elk/pods', { params, silent: true })
    pods.value = res.items || []
  } catch (e) { /* 降级：Pod 下拉为空 */ }
  finally { podsLoading.value = false }
}

// 每次展开 Pod 下拉时刷新一次，保证列表包含最新产生日志的 Pod
function onPodVisible(open) {
  if (open) loadPods()
}

async function loadHealth() {
  try {
    health.value = await api.get('/elk/health', { silent: true })
    healthOk.value = !!health.value.ok
    // ES 从离线恢复：重新拉下拉候选与统计，让页面自动补齐
    if (healthOk.value && !wasOnline.value) {
      wasOnline.value = true
      loadNamespaces(); loadPods()
    }
    if (!healthOk.value) wasOnline.value = false
  } catch (e) {
    healthOk.value = false
    wasOnline.value = false
  }
  // 无论健康与否都安排下一次探测：节点恢复后无需手动刷新即可重连
  if (healthTimer) clearTimeout(healthTimer)
  healthTimer = setTimeout(loadHealth, 15000)
}

function search() {
  page.value = 1
  fetchLogs()
}

function fetchLogs() {
  loading.value = true
  searched.value = true
  const params = {
    q: filters.value.q, namespace: filters.value.namespace,
    pod: filters.value.pod, level: filters.value.level,
    range: filters.value.range,
    from: (page.value - 1) * pageSize.value, size: pageSize.value
  }
  api.get('/elk/search', { params, silent: true }).then(res => {
    if (!res.ok) {
      // ES 离线属于已知的短暂降级，页面顶部已有提示条，不重复弹红条
      if (!/Elasticsearch 不可用|connection refused/i.test(res.error || '')) ElMessage.error(res.error || '查询失败')
      rows.value = []
      total.value = 0
      return
    }
    rows.value = res.hits || []
    total.value = res.total || 0
    took.value = res.took || 0
    healthOk.value = true
  }).catch(() => {
    rows.value = []
    total.value = 0
  }).finally(() => { loading.value = false })
}

function onPage() { fetchLogs() }
function onSize() { page.value = 1; fetchLogs() }

function onAutoRefresh(val) {
  if (timer) { clearInterval(timer); timer = null }
  if (val) {
    loadHealth()
    timer = setInterval(() => { if (searched.value) fetchLogs() }, 15000)
  }
}

function fmtTime(t) {
  if (!t) return ''
  const d = new Date(t)
  return isNaN(d.getTime()) ? String(t) : d.toLocaleString('zh-CN', { hour12: false })
}
function levelType(msg) {
  const s = (msg || '').toUpperCase()
  if (s.includes('ERROR') || s.includes('FATAL') || s.includes('PANIC')) return 'danger'
  if (s.includes('WARN')) return 'warning'
  if (s.includes('INFO')) return 'primary'
  return 'info'
}
function levelText(msg) {
  const s = (msg || '').toUpperCase()
  if (s.includes('ERROR') || s.includes('FATAL') || s.includes('PANIC')) return 'ERROR'
  if (s.includes('WARN')) return 'WARN'
  if (s.includes('DEBUG')) return 'DEBUG'
  if (s.includes('INFO')) return 'INFO'
  return 'LOG'
}
function rowClass({ row }) {
  const s = (row.message || '').toUpperCase()
  if (s.includes('ERROR') || s.includes('FATAL')) return 'err-row'
  return ''
}
function exportCsv() {
  const header = ['时间', '级别', '命名空间', 'Pod', '容器', '日志内容']
  const esc = v => '"' + String(v ?? '').replace(/"/g, '""') + '"'
  const lines = rows.value.map(r => [fmtTime(r.time), levelText(r.message), r.namespace, r.pod, r.container, r.message].map(esc).join(','))
  const blob = new Blob(['\ufeff' + header.map(esc).join(',') + '\n' + lines.join('\n')], { type: 'text/csv;charset=utf-8' })
  const a = document.createElement('a')
  a.href = URL.createObjectURL(blob)
  a.download = 'k8s-logs-' + Date.now() + '.csv'
  a.click()
  URL.revokeObjectURL(a.href)
}
</script>

<style scoped>
.logs-page { padding: 4px; }
.card-head { display:flex; align-items:center; justify-content:space-between; flex-wrap:wrap; gap:10px; }
.title { font-size:16px; font-weight:600; }
.sub { font-size:12px; color:#909399; margin-left:12px; }
.actions { display:flex; gap:10px; align-items:center; }
.stat-row { margin-bottom:14px; }
.stat-box { background:linear-gradient(135deg,#f8fafc,#eef3fb); border:1px solid #e8edf3; border-radius:10px; padding:14px 18px; }
.stat-num { font-size:24px; font-weight:700; color:#326ce5; }
.stat-label { font-size:12px; color:#909399; margin-top:4px; }
.filter-form { margin-bottom:6px; }
.result-bar { display:flex; align-items:center; margin-bottom:10px; font-size:13px; color:#606266; }
.spacer { flex:1; }
.pager { display:flex; justify-content:flex-end; margin-top:14px; }
.log-msg { font-family:'SFMono-Regular',Consolas,Monaco,monospace; font-size:12px; white-space:pre-wrap; word-break:break-all; }
:deep(.err-row) { background:#fef0f0 !important; }
</style>
