<template>
  <div>
    <div class="page-header">
      <div>
        <h2>{{ kindName }}</h2>
        <div class="subtitle">共 {{ total }} 条资源记录</div>
      </div>
      <el-button @click="load" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
    </div>

    <div class="table-card">
      <div class="toolbar">
        <el-input v-model="keyword" placeholder="搜索名称/IP/状态" clearable style="width:240px" prefix-icon="Search" />
        <el-select v-if="isNamespaced" v-model="namespace" @change="load" style="width:180px" placeholder="命名空间">
          <el-option label="全部命名空间" value="all" />
          <el-option v-for="ns in namespaces" :key="ns" :label="ns" :value="ns" />
        </el-select>
        <div class="spacer"></div>
        <el-button v-if="kind==='deployments'||kind==='statefulsets'" type="primary" size="small" @click="$router.push('/create')">
          <el-icon><Plus /></el-icon>&nbsp;创建
        </el-button>
      </div>

      <el-table :data="filteredItems" stripe style="width:100%" v-loading="loading" size="small" row-key="_uid">
        <el-table-column v-for="col in columns" :key="col.key" :label="col.title" :min-width="colMinWidth(col.key)" :prop="col.key" show-overflow-tooltip>
          <template #default="{row}">
            <template v-if="col.key==='metadata.name'">
              <el-button link type="primary" @click="showDetail(row)">{{ row[col.key] }}</el-button>
            </template>
            <template v-else-if="col.key==='metadata.namespace'">
              <el-tag size="small" type="info" effect="plain">{{ row[col.key] }}</el-tag>
            </template>
            <template v-else-if="col.key==='status.phase'||col.key==='status.replicas'||col.key==='spec.replicas'">
              <span :class="phaseClass(row)">{{ displayVal(row[col.key]) }}</span>
            </template>
            <template v-else-if="col.key.includes('creationTimestamp')||col.key==='lastTimestamp'">
              {{ row._age || row[col.key] }}
            </template>
            <template v-else-if="col.key==='type'&&kind==='events'">
              <el-tag size="small" :type="row[col.key]==='Warning'?'warning':'info'">{{ row[col.key] }}</el-tag>
            </template>
            <template v-else>{{ displayVal(row[col.key]) }}</template>
          </template>
        </el-table-column>
        <el-table-column label="状态" width="100" v-if="kind!=='events'">
          <template #default="{row}"><span class="status-dot" :class="dotClass(row._phase)"></span>{{ row._phase }}</template>
        </el-table-column>
        <el-table-column label="操作" width="220" fixed="right">
          <template #default="{row}">
            <el-button link type="primary" size="small" @click="showDetail(row)">详情</el-button>
            <el-button v-if="kind==='pods'" link type="primary" size="small" @click="showLogs(row)">日志</el-button>
            <el-button v-if="kind==='pods'" link type="primary" size="small" @click="monitorRow=row; monitorVisible=true">监控</el-button>
            <el-button v-if="scalable" link type="warning" size="small" @click="openScale(row)">扩缩容</el-button>
            <el-button v-if="restartable" link type="info" size="small" @click="doRestart(row)">重启</el-button>
            <el-popconfirm title="确认删除该资源？" @confirm="doDelete(row)">
              <template #reference><el-button link type="danger" size="small">删除</el-button></template>
            </el-popconfirm>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <PodMonitor v-model="monitorVisible" :namespace="monitorRow?._namespace || ''" :pod="monitorRow?._name || ''" />
    <!-- 详情 YAML 抽屉 -->
    <el-drawer v-model="detailVisible" :title="detailTitle" size="55%" class="yaml-dialog">
      <div v-loading="detailLoading">
        <div style="margin-bottom:12px">
          <el-button size="small" @click="copyYaml"><el-icon><CopyDocument /></el-icon>&nbsp;复制 YAML</el-button>
          <el-button size="small" @click="downloadYaml"><el-icon><Download /></el-icon>&nbsp;下载</el-button>
        </div>
        <div class="yaml-code">{{ detailYaml }}</div>
      </div>
    </el-drawer>

    <!-- 日志对话框 -->
    <el-dialog v-model="logVisible" :title="'容器日志 - ' + logPod" width="75%" class="yaml-dialog">
      <div style="margin-bottom:10px">
        <el-select v-model="logTail" @change="loadLogs" style="width:150px">
          <el-option label="最近 100 行" value="100" /><el-option label="最近 200 行" value="200" />
          <el-option label="最近 500 行" value="500" /><el-option label="最近 1000 行" value="1000" />
        </el-select>
        <el-button size="small" @click="loadLogs" style="margin-left:8px"><el-icon><Refresh /></el-icon>&nbsp;刷新日志</el-button>
      </div>
      <div class="log-viewer" v-loading="logLoading">{{ logContent || '（无日志）' }}</div>
    </el-dialog>

    <!-- 扩缩容对话框 -->
    <el-dialog v-model="scaleVisible" title="扩缩容" width="400px">
      <div style="margin-bottom:12px">工作负载：<b>{{ scaleRow?._name }}</b></div>
      <div style="margin-bottom:20px">当前副本数：<b>{{ scaleRow?.['spec.replicas'] ?? 0 }}</b></div>
      <el-input-number v-model="scaleReplicas" :min="0" :max="100" style="width:100%" />
      <template #footer>
        <el-button @click="scaleVisible=false">取消</el-button>
        <el-button type="primary" @click="doScale">确定</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, computed, watch, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import api from '../api'
import PodMonitor from './PodMonitor.vue'
const monitorVisible = ref(false), monitorRow = ref(null)

const route = useRoute()
const kind = computed(() => route.meta.kind || route.path.split('/').pop())
const kindName = ref('资源')
const columns = ref([])
const items = ref([])
const total = ref(0)
const loading = ref(false)
const keyword = ref('')
const namespace = ref('all')
const namespaces = ref([])
const isNamespaced = ref(false)

const scalable = computed(() => ['deployments', 'statefulsets'].includes(kind.value))
const restartable = computed(() => ['deployments', 'statefulsets', 'daemonsets'].includes(kind.value))

const filteredItems = computed(() => {
  if (!keyword.value) return items.value
  const kw = keyword.value.toLowerCase()
  return items.value.filter(row => Object.values(row).some(v => String(v ?? '').toLowerCase().includes(kw)))
})

function colMinWidth(key) {
  if (key === 'metadata.name' || key === 'involvedObject.name') return 180
  if (key.toLowerCase().includes('message') || key === 'spec.template.spec.containers[0].image') return 260
  if (key.includes('image')) return 200
  return 120
}
function displayVal(v) {
  if (v === undefined || v === null || v === '<nil>') return '-'
  if (typeof v === 'object') {
    if (Array.isArray(v)) return v.length + ' 项'
    return Object.keys(v).length + ' 项'
  }
  return String(v)
}
function dotClass(phase) {
  const p = String(phase || '').toLowerCase()
  if (p.includes('ready') || p.includes('running') || p.includes('complete') || p.includes('active') || p.includes('bound')) return 'status-ready'
  if (p.includes('pending') || p.includes('partial') || p.includes('creating')) return 'status-pending'
  return 'status-failed'
}
function phaseClass(row) { return dotClass(row._phase) === 'status-ready' ? 'color:#67c23a' : dotClass(row._phase) === 'status-pending' ? 'color:#e6a23c' : 'color:#f56c6c' }

async function load() {
  loading.value = true
  try {
    const q = isNamespaced.value ? `?namespace=${namespace.value}` : ''
    const res = await api.get(`/resources/${kind.value}${q}`)
    kindName.value = res.kindName
    columns.value = res.columns || []
    items.value = res.items || []
    total.value = res.total || 0
  } catch (e) {} finally { loading.value = false }
}

// 详情
const detailVisible = ref(false), detailLoading = ref(false), detailYaml = ref(''), detailRow = ref(null), detailTitle = ref('')
async function showDetail(row) {
  detailRow.value = row
  detailTitle.value = `${row._name}${row._namespace ? ' @ ' + row._namespace : ''}`
  detailVisible.value = true
  detailLoading.value = true
  try {
    const ns = isNamespaced.value ? row._namespace : '_cluster'
    const res = await api.get(`/resources/${kind.value}/${ns}/${row._name}`)
    detailYaml.value = res.yaml
  } catch (e) { detailYaml.value = '加载失败' } finally { detailLoading.value = false }
}
function copyYaml() {
  navigator.clipboard.writeText(detailYaml.value).then(() => ElMessage.success('已复制')).catch(() => ElMessage.warning('复制失败'))
}
function downloadYaml() {
  const blob = new Blob([detailYaml.value], { type: 'text/yaml' })
  const a = document.createElement('a')
  a.href = URL.createObjectURL(blob)
  a.download = `${detailRow.value?._name || 'resource'}.yaml`
  a.click()
  URL.revokeObjectURL(a.href)
}

// 删除
async function doDelete(row) {
  try {
    const ns = isNamespaced.value ? row._namespace : '_cluster'
    await api.delete(`/resources/${kind.value}/${ns}/${row._name}`)
    ElMessage.success('删除成功')
    load()
  } catch (e) {}
}

// 扩缩容
const scaleVisible = ref(false), scaleRow = ref(null), scaleReplicas = ref(1)
function openScale(row) {
  scaleRow.value = row
  scaleReplicas.value = Number(row['spec.replicas'] || 0)
  scaleVisible.value = true
}
async function doScale() {
  try {
    await api.post(`/resources/${kind.value}/${scaleRow.value._namespace}/${scaleRow.value._name}/scale`, { replicas: scaleReplicas.value })
    ElMessage.success('扩缩容成功')
    scaleVisible.value = false
    load()
  } catch (e) {}
}

// 重启
async function doRestart(row) {
  try {
    await ElMessageBox.confirm(`确认重启 ${row._name}？将触发滚动更新。`, '提示', { type: 'warning' })
    await api.post(`/resources/${kind.value}/${row._namespace}/${row._name}/restart`)
    ElMessage.success('已触发滚动重启')
    load()
  } catch (e) {}
}

// 日志
const logVisible = ref(false), logPod = ref(''), logContent = ref(''), logLoading = ref(false), logTail = ref('200'), logNs = ref('')
function showLogs(row) {
  logPod.value = row._name
  logNs.value = row._namespace
  logVisible.value = true
  loadLogs()
}
async function loadLogs() {
  logLoading.value = true
  try {
    const res = await api.get(`/pods/${logNs.value}/${logPod.value}/log?tail=${logTail.value}`)
    logContent.value = res.logs
  } catch (e) { logContent.value = '日志加载失败' } finally { logLoading.value = false }
}

watch(kind, async () => {
  // 判断资源是否 namespaced：通过 registry
  try {
    const reg = await api.get('/registry')
    const def = reg.resources.find(r => r.kind === kind.value)
    isNamespaced.value = def?.namespaced ?? true
  } catch (e) { isNamespaced.value = true }
  keyword.value = ''
  load()
}, { immediate: true })

onMounted(async () => {
  try { namespaces.value = (await api.get('/namespaces')).items || [] } catch (e) {}
  const reg = await api.get('/registry')
  const def = reg.resources.find(r => r.kind === kind.value)
  isNamespaced.value = def?.namespaced ?? true
  load()
})
</script>
