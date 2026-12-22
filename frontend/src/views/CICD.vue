<template>
  <div>
    <div class="page-header">
      <div>
        <h2>CI/CD 流水线</h2>
        <div class="subtitle">
          持续集成与交付（Jenkins :30040）· Checkout→Gitleaks→SAST→编译→构建镜像→推送 Harbor→Trivy→SBOM→部署
          <span v-if="lastUpdated" style="color:#409eff;font-weight:500"> · 最后更新 {{ lastUpdated }}</span>
        </div>
      </div>
      <div style="display:flex;gap:8px;align-items:center">
        <el-tag :type="health.ok ? 'success' : 'danger'" effect="plain">
          {{ health.ok ? 'Jenkins 在线' + (health.version ? ' v' + health.version : '') : 'Jenkins 不可达' }}
        </el-tag>
        <el-button :loading="loading" @click="loadAll"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
      </div>
    </div>

    <!-- 概览统计 -->
    <el-row :gutter="16" style="margin:16px 0">
      <el-col :span="6"><div class="stat-box"><div class="stat-label">流水线任务</div><div class="stat-value">{{ jobs.length }}</div></div></el-col>
      <el-col :span="6"><div class="stat-box"><div class="stat-label">累计构建次数</div><div class="stat-value">{{ totalBuilds }}</div></div></el-col>
      <el-col :span="6"><div class="stat-box"><div class="stat-label">最近结果</div><div class="stat-value" :style="{color: lastResultColor}">{{ lastResultText }}</div></div></el-col>
      <el-col :span="6"><div class="stat-box"><div class="stat-label">构建中</div><div class="stat-value">{{ buildingCount }}</div></div></el-col>
    </el-row>

    <!-- 流水线任务表 -->
    <div class="table-card">
      <div style="display:flex;align-items:center;gap:10px;margin-bottom:12px">
        <h3 style="margin:0">流水线任务</h3>
        <span style="font-size:12px;color:#909399">来自 Jenkins /api/json 实时数据 · 触发构建走平台后端代理（自动处理 CSRF crumb）</span>
        <el-input v-model="keyword" size="small" clearable placeholder="搜索任务名" style="width:220px;margin-left:auto" />
      </div>
      <el-table :data="filteredJobs" stripe size="small" v-loading="loading">
        <el-table-column label="任务" min-width="220">
          <template #default="{row}">
            <span style="font-family:monospace;font-weight:600">{{ row.name }}</span>
          </template>
        </el-table-column>
        <el-table-column label="状态" width="130">
          <template #default="{row}">
            <el-tag :type="statusTag(row)" effect="plain" size="small">{{ statusText(row) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="最近构建" width="110">
          <template #default="{row}">{{ row.lastBuild ? '#' + row.lastBuild.number : '-' }}</template>
        </el-table-column>
        <el-table-column label="最近耗时" width="110">
          <template #default="{row}">{{ row.lastBuild ? fmtDuration(row.lastBuild.duration) : '-' }}</template>
        </el-table-column>
        <el-table-column label="开始时间" width="170">
          <template #default="{row}">{{ row.lastBuild ? fmtTime(row.lastBuild.timestamp) : '-' }}</template>
        </el-table-column>
        <el-table-column label="参数" width="90">
          <template #default="{row}">
            <el-tag v-if="(row.parameters || []).length" size="small" type="info" effect="plain">{{ row.parameters.length }} 个</el-tag>
            <span v-else style="color:#c0c4cc">-</span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="230" fixed="right">
          <template #default="{row}">
            <el-button link type="primary" size="small" :disabled="row.building" @click="openTrigger(row)">触发构建</el-button>
            <el-button link type="success" size="small" @click="openHistory(row)">构建历史</el-button>
            <el-button link size="small" :disabled="!row.lastBuild" @click="openLog(row, row.lastBuild)">日志</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <!-- 构建历史抽屉 -->
    <el-drawer v-model="historyVisible" :title="'构建历史 · ' + (historyJob ? historyJob.name : '')" size="62%">
      <el-table :data="historyBuilds" stripe size="small" v-loading="historyLoading">
        <el-table-column label="构建号" width="90">
          <template #default="{row}">#{{ row.number }}</template>
        </el-table-column>
        <el-table-column label="结果" width="110">
          <template #default="{row}">
            <el-tag :type="resultTag(row)" size="small" effect="plain">{{ resultText(row) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="开始时间" width="170">
          <template #default="{row}">{{ fmtTime(row.timestamp) }}</template>
        </el-table-column>
        <el-table-column label="耗时" width="110">
          <template #default="{row}">{{ fmtDuration(row.duration) }}</template>
        </el-table-column>
        <el-table-column label="操作" min-width="180">
          <template #default="{row}">
            <el-button link type="primary" size="small" @click="toggleStages(row)">阶段视图</el-button>
            <el-button link size="small" @click="openLog(historyJob, row)">日志</el-button>
          </template>
        </el-table-column>
      </el-table>
      <!-- 展开的阶段视图 -->
      <div v-for="b in expandedStages" :key="b.num" style="margin-top:14px">
        <div style="font-size:13px;font-weight:600;margin-bottom:6px">#{{ b.num }} 阶段流水（{{ b.stages.length }} 个阶段）</div>
        <div style="display:flex;flex-wrap:wrap;gap:6px">
          <el-tag v-for="(s, i) in b.stages" :key="i" size="small" :type="stageTag(s.status)" effect="plain">
            {{ i + 1 }}. {{ s.name }}（{{ fmtDuration(s.durationMillis) }}）
          </el-tag>
          <span v-if="!b.stages.length && !b.loading" style="color:#909399;font-size:12px">无阶段数据（非 Pipeline 任务）</span>
        </div>
      </div>
    </el-drawer>

    <!-- 日志弹窗 -->
    <el-dialog v-model="logVisible" :title="'控制台日志 · ' + logTitle" width="72%" top="5vh">
      <div style="display:flex;gap:10px;align-items:center;margin-bottom:8px">
        <el-checkbox v-model="logAuto" size="small">自动刷新（5s，构建中实时跟进）</el-checkbox>
        <el-button size="small" @click="loadLog">手动刷新</el-button>
        <span style="font-size:12px;color:#909399;margin-left:auto">共 {{ logLines }} 行</span>
      </div>
      <pre class="cicd-log">{{ logText || '（暂无日志）' }}</pre>
    </el-dialog>

    <!-- 触发构建弹窗 -->
    <el-dialog v-model="triggerVisible" :title="'触发构建 · ' + (triggerJob ? triggerJob.name : '')" width="560px">
      <template v-if="triggerParams.length">
        <el-form label-width="140px" size="small">
          <el-form-item v-for="p in triggerParams" :key="p.name" :label="p.name">
            <el-select v-if="p.choices && p.choices.length" v-model="triggerForm[p.name]" style="width:100%">
              <el-option v-for="ch in p.choices" :key="ch" :label="ch" :value="ch" />
            </el-select>
            <el-switch v-else-if="p.type === 'BooleanParameterDefinition'" v-model="triggerForm[p.name]" />
            <el-input v-else v-model="triggerForm[p.name]" :placeholder="p.description || '参数值'" />
          </el-form-item>
        </el-form>
      </template>
      <div v-else style="font-size:13px;color:#606266;line-height:1.8">
        该任务无构建参数，确认后直接触发。构建由 Jenkins 在 master01 构建机执行：源码同步 → 密钥扫描 → SAST → 编译 → 镜像构建 → 推送 Harbor → 扫描 → SBOM → 部署，全程约 1 分钟。
      </div>
      <template #footer>
        <el-button @click="triggerVisible = false">取消</el-button>
        <el-button type="primary" :loading="triggering" @click="doTrigger">确认触发</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted, onUnmounted } from 'vue'
import { ElMessage } from 'element-plus'
import api from '../api'

const health = ref({})
const jobs = ref([])
const keyword = ref('')
const loading = ref(false)
const lastUpdated = ref('')

// 构建历史
const historyVisible = ref(false)
const historyJob = ref(null)
const historyBuilds = ref([])
const historyLoading = ref(false)
const expandedStages = reactive([])  // [{num, stages, loading}]

// 日志
const logVisible = ref(false)
const logTitle = ref('')
const logText = ref('')
const logAuto = ref(false)
const logLines = ref(0)
let logTimer = null

// 触发
const triggerVisible = ref(false)
const triggerJob = ref(null)
const triggerParams = ref([])
const triggerForm = reactive({})
const triggering = ref(false)

const filteredJobs = computed(() => {
  const k = keyword.value.trim().toLowerCase()
  if (!k) return jobs.value
  return jobs.value.filter(j => (j.name || '').toLowerCase().includes(k))
})

const totalBuilds = computed(() => jobs.value.reduce((s, j) => s + (j.lastBuild?.number || 0), 0))
const buildingCount = computed(() => jobs.value.filter(j => j.building).length)
const lastResultText = computed(() => {
  const withBuild = jobs.value.filter(j => j.lastBuild)
  if (!withBuild.length) return '-'
  const latest = withBuild.sort((a, b) => b.lastBuild.timestamp - a.lastBuild.timestamp)[0]
  return latest.lastBuild.building ? '进行中' : (latest.lastBuild.result || '成功')
})
const lastResultColor = computed(() => {
  const t = lastResultText.value
  return t === 'SUCCESS' || t === '成功' ? '#67c23a' : (t === '进行中' ? '#409eff' : '#f56c6c')
})

function now() { return new Date().toLocaleTimeString('zh-CN', { hour12: false }) }

function fmtDuration(ms) {
  if (!ms && ms !== 0) return '-'
  if (ms < 1000) return ms + 'ms'
  const s = Math.round(ms / 1000)
  if (s < 60) return s + 's'
  return Math.floor(s / 60) + 'm' + (s % 60) + 's'
}

function fmtTime(ts) {
  if (!ts) return '-'
  const d = new Date(ts)
  const p = n => String(n).padStart(2, '0')
  return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + ' ' + p(d.getHours()) + ':' + p(d.getMinutes()) + ':' + p(d.getSeconds())
}

function isBuilding(j) { return !!j.building }

function statusTag(j) {
  if (isBuilding(j)) return 'primary'
  const r = j.lastBuild?.result
  if (!r) return j.color === 'notbuilt' ? 'info' : 'success'
  return r === 'SUCCESS' ? 'success' : (r === 'UNSTABLE' ? 'warning' : 'danger')
}

function statusText(j) {
  if (isBuilding(j)) return '构建中'
  if (j.color === 'disabled') return '已禁用'
  const r = j.lastBuild?.result
  if (!r) return j.color === 'notbuilt' ? '未构建' : '成功'
  return r === 'SUCCESS' ? '成功' : (r === 'UNSTABLE' ? '不稳定' : (r === 'FAILURE' ? '失败' : r))
}

function resultTag(row) {
  if (row.building) return 'primary'
  return row.result === 'SUCCESS' ? 'success' : (row.result === 'UNSTABLE' ? 'warning' : (row.result ? 'danger' : 'primary'))
}

function resultText(row) {
  if (row.building) return '构建中'
  return row.result === 'SUCCESS' ? '成功' : (row.result === 'UNSTABLE' ? '不稳定' : (row.result === 'FAILURE' ? '失败' : (row.result || '进行中')))
}

function stageTag(status) {
  return status === 'SUCCESS' ? 'success' : (status === 'UNSTABLE' ? 'warning' : (status === 'RUNNING' ? 'primary' : 'danger'))
}

async function loadAll() {
  loading.value = true
  try {
    try {
      health.value = await api.get('/cicd/health', { silent: true })
    } catch (e) { health.value = { ok: false } }
    const res = await api.get('/cicd/jobs')
    jobs.value = res.items || []
    lastUpdated.value = now()
  } catch (e) {
    ElMessage.error('Jenkins 数据加载失败，请确认 Jenkins 服务在线')
  } finally {
    loading.value = false
  }
}

// ---- 构建历史 ----
async function openHistory(job) {
  historyJob.value = job
  historyVisible.value = true
  expandedStages.splice(0)
  historyLoading.value = true
  try {
    const res = await api.get('/cicd/job/' + encodeURIComponent(job.name) + '/builds')
    historyBuilds.value = res.items || []
  } catch (e) {
    historyBuilds.value = []
  } finally {
    historyLoading.value = false
  }
}

async function toggleStages(build) {
  const exist = expandedStages.find(x => x.num === build.number)
  if (exist) {
    expandedStages.splice(expandedStages.indexOf(exist), 1)
    return
  }
  const item = { num: build.number, stages: [], loading: true }
  expandedStages.push(item)
  try {
    const res = await api.get('/cicd/job/' + encodeURIComponent(historyJob.value.name) + '/build/' + build.number + '/stages')
    item.stages = res.stages || []
  } catch (e) {
    item.stages = []
  } finally {
    item.loading = false
  }
}

// ---- 日志 ----
function openLog(job, build) {
  if (!job || !build) return
  logTitle.value = job.name + ' #' + build.number
  logText.value = ''
  logVisible.value = true
  loadLog()
  clearInterval(logTimer)
  logTimer = null
  // 构建中的自动跟进；结束后停止
  if (build.building) logAuto.value = true
  else logAuto.value = false
  watchLog()
}

function watchLog() {
  clearInterval(logTimer)
  logTimer = setInterval(() => {
    if (!logVisible.value || !logAuto.value) { clearInterval(logTimer); logTimer = null; return }
    loadLog()
  }, 5000)
}

async function loadLog() {
  const job = historyJob.value
  // 从日志标题解析任务与构建号（历史与最近构建共用）
  const m = logTitle.value.match(/^(.+) #(\d+)$/)
  if (!m) return
  try {
    const res = await api.get('/cicd/job/' + encodeURIComponent(m[1]) + '/build/' + m[2] + '/log', {
      responseType: 'text',
      transformResponse: [d => d],
      silent: true
    })
    logText.value = typeof res === 'string' ? res : String(res)
    logLines.value = logText.value ? logText.value.split('\n').length : 0
    // 构建结束后自动停止刷新
    if (/Finished: (SUCCESS|FAILURE|UNSTABLE|ABORTED)/.test(logText.value)) logAuto.value = false
  } catch (e) {
    logText.value = '日志加载失败：' + ((e && e.message) || '未知错误')
  }
}

onUnmounted(() => { clearInterval(logTimer) })

// ---- 触发构建 ----
function openTrigger(job) {
  triggerJob.value = job
  triggerParams.value = job.parameters || []
  Object.keys(triggerForm).forEach(k => delete triggerForm[k])
  // 预填默认值
  for (const p of triggerParams.value) {
    triggerForm[p.name] = p.type === 'BooleanParameterDefinition'
      ? (p.defaultParameterValue?.value === 'true' || p.defaultParameterValue?.value === true)
      : (p.defaultParameterValue?.value ?? (p.choices && p.choices[0]) ?? '')
  }
  triggerVisible.value = true
}

async function doTrigger() {
  if (!triggerJob.value) return
  triggering.value = true
  try {
    const payload = { parameters: {} }
    for (const p of triggerParams.value) {
      payload.parameters[p.name] = String(triggerForm[p.name])
    }
    const res = await api.post('/cicd/job/' + encodeURIComponent(triggerJob.value.name) + '/build', payload)
    ElMessage.success(res.message || '已触发构建')
    triggerVisible.value = false
    setTimeout(loadAll, 3000)
  } catch (e) {
    // 拦截器已提示
  } finally {
    triggering.value = false
  }
}

onMounted(loadAll)
</script>

<style scoped>
.cicd-log {
  background: #1e1e1e;
  color: #d4d4d4;
  padding: 12px 14px;
  border-radius: 6px;
  font-family: 'JetBrains Mono', Consolas, monospace;
  font-size: 12px;
  line-height: 1.55;
  max-height: 60vh;
  overflow: auto;
  white-space: pre-wrap;
  word-break: break-all;
  margin: 0;
}
</style>
