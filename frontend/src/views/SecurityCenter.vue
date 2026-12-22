<template>
  <div class="security-page">
    <div class="page-header">
      <div>
        <h2>SSH 安全防御中心</h2>
        <div class="subtitle">阿里云 ECS {{ data.data?.host || '198.51.100.10' }} · SSH 暴力破解审计监测 / 攻击时段分析 / SRE 防护预案 · 数字为采集实测，预案为人工配置</div>
      </div>
      <el-button size="small" @click="load" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
    </div>

    <div class="toolbar">
      <span class="status-dot" :class="data.stale ? 'status-warn' : 'status-ready'"></span>
      <span>{{ data.stale ? '尚无采集数据，等待采集器落盘（不会编造数字）' : '采集时间 ' + data.data?.collectedAt }}</span>
      <div class="spacer"></div>
      <span class="path-hint">数据文件：{{ data.sourceFile }}</span>
    </div>

    <el-alert v-if="unknownSuccessCount > 0" type="error" :closable="false" show-icon
      :title="`有 ${unknownSuccessCount} 个未登记来源 IP 曾成功登录`"
      description="非白名单成功登录可能是失陷信号，请立即人工核实 IP 归属；本页数字来自日志实测。" />

    <div class="range-bar">
      <span class="range-label">统计时间段</span>
      <el-radio-group v-model="range" size="small">
        <el-radio-button v-for="o in winOptions" :key="o.value" :label="o.value"
          :disabled="o.value !== 'all' && !hasWindows">{{ o.label }}</el-radio-button>
      </el-radio-group>
      <span class="range-hint">按日志时间戳实算 · 采集器每 10 分钟采集一次 · 本页每 60 秒自动刷新</span>
    </div>

    <div class="stat-grid">
      <div class="stat-card"><div class="icon-box" style="background:#f56c6c"><el-icon><Warning /></el-icon></div><div><div class="label">失败登录（爆破试探）· {{ rangeLabel }}</div><div class="value">{{ curStat.failed }}</div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#67c23a"><el-icon><CircleCheck /></el-icon></div><div><div class="label">成功登录 · {{ rangeLabel }}</div><div class="value">{{ curStat.success }}<small v-if="curStat.selfLogins > 0" class="self-note">净人工 {{ curStat.humanSuccess }}（采集器自身 {{ curStat.selfLogins }} 次）</small></div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#e6a23c"><el-icon><User /></el-icon></div><div><div class="label">攻击来源 IP · {{ rangeLabel }}</div><div class="value">{{ curStat.uniqueIps }}</div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#909399"><el-icon><Clock /></el-icon></div><div><div class="label">最近一次攻击</div><div class="value text-value">{{ curStat.lastAttackAt || (range === 'all' ? '-' : '该时段无攻击') }}</div></div></div>
    </div>

    <div class="panel">
      <div class="panel-title">攻击时段分布 <span class="panel-hint">红色柱为峰值时段 · 数据源自 /var/log/secure 解析</span></div>
      <div ref="chart" class="chart"></div>
    </div>

    <div class="panel">
      <div class="panel-title">动态加固建议 <span class="panel-hint">由实测数据自动生成，非编造</span></div>
      <el-table :data="data.advice || []" size="small" stripe border>
        <el-table-column prop="id" label="编号" width="70" />
        <el-table-column label="级别" width="80">
          <template #default="{ row }"><el-tag size="small" :type="levelTag(row.level)">{{ row.level }}</el-tag></template>
        </el-table-column>
        <el-table-column prop="title" label="风险点" width="220" />
        <el-table-column prop="evidence" label="实测证据" min-width="260" show-overflow-tooltip />
        <el-table-column prop="action" label="建议动作" min-width="320" show-overflow-tooltip />
      </el-table>
      <div v-if="!(data.advice || []).length" class="empty-tip">暂无攻击信号，或尚未采集到数据</div>
    </div>

    <div class="main-grid">
      <div class="panel">
        <div class="panel-title">攻击来源 IP 画像 <span class="panel-hint">归属地人工核实，次数为实测</span></div>
        <el-table :data="data.data?.topAttackIps || []" size="small" stripe border height="340">
          <el-table-column prop="ip" label="来源 IP" width="140" />
          <el-table-column prop="geo" label="归属地" min-width="180" show-overflow-tooltip />
          <el-table-column prop="count" label="失败次数" width="100" sortable />
        </el-table>
      </div>
      <div class="panel">
        <div class="panel-title">成功登录基线 <span class="panel-hint">可信 IP 为已知网络，其余需人工核实</span></div>
        <el-table :data="data.data?.successIps || []" size="small" stripe border height="340">
          <el-table-column prop="ip" label="来源 IP" width="140" />
          <el-table-column label="判定" width="100">
            <template #default="{ row }"><el-tag size="small" :type="row.trusted ? 'success' : 'danger'">{{ row.trusted ? '可信' : '未登记' }}</el-tag></template>
          </el-table-column>
          <el-table-column prop="label" label="说明" min-width="180" show-overflow-tooltip />
          <el-table-column prop="count" label="成功次数" width="100" />
        </el-table>
      </div>
    </div>

    <div class="panel">
      <div class="panel-title">SRE 防护预案 <span class="panel-hint">预案版本 {{ data.version }} · 配置 {{ data.configFile || 'config/security-config.json' }}</span></div>
      <el-tabs type="border-card">
        <el-tab-pane label="加固清单">
          <el-table :data="data.hardening || []" size="small" stripe border>
            <el-table-column prop="id" label="编号" width="60" />
            <el-table-column label="优先级" width="80">
              <template #default="{ row }"><el-tag size="small" :type="row.priority === 'P0' ? 'danger' : row.priority === 'P1' ? 'warning' : 'info'">{{ row.priority }}</el-tag></template>
            </el-table-column>
            <el-table-column prop="title" label="加固项" width="220" />
            <el-table-column prop="risk" label="风险说明" min-width="260" show-overflow-tooltip />
            <el-table-column prop="command" label="操作要点（预案文本，不自动执行）" min-width="320" show-overflow-tooltip />
            <el-table-column label="动作" width="120">
              <template #default="{ row }">
                <el-button size="small" type="primary" plain @click="openHarden(row)">登记</el-button>
              </template>
            </el-table-column>
          </el-table>
        </el-tab-pane>
        <el-tab-pane label="应急响应 SOP">
          <el-table :data="data.playbook || []" size="small" stripe border>
            <el-table-column prop="phase" label="阶段" width="110" />
            <el-table-column prop="action" label="动作" min-width="260" show-overflow-tooltip />
            <el-table-column prop="detail" label="要点" min-width="360" show-overflow-tooltip />
            <el-table-column prop="owner" label="责任人" width="120" />
          </el-table>
        </el-tab-pane>
        <el-tab-pane label="用户名试探 TOP">
          <el-table :data="data.data?.topUsernames || []" size="small" stripe border height="340">
            <el-table-column prop="user" label="试探用户名" width="200" />
            <el-table-column prop="count" label="次数" width="120" sortable />
          </el-table>
        </el-tab-pane>
      </el-tabs>
    </div>

    <!-- 日志取证分析：排查过程 / 根因分析 / 预防措施 / 原始日志证据 -->
    <div class="panel">
      <div class="panel-title">日志取证分析 <span class="panel-hint">排查过程与根因链由人工研判，所有数字来自 /var/log/secure 实测，措辞模板在 {{ analysis.configFile || 'config/security-config.json' }}</span></div>
      <el-tabs type="border-card">
        <el-tab-pane label="排查过程">
          <div class="analysis-note">{{ analysis.evidenceNote }}</div>
          <el-timeline>
            <el-timeline-item v-for="s in analysis.investigation || []" :key="s.id"
              :timestamp="s.id" placement="top" color="#409eff">
              <div class="analysis-step">
                <div class="step-title">{{ s.title }}</div>
                <div class="step-method"><b>方法：</b>{{ s.method }}</div>
                <div class="step-evidence"><b>实测证据：</b>{{ s.evidence }}</div>
                <div class="step-conclusion"><b>研判：</b>{{ s.conclusion }}</div>
              </div>
            </el-timeline-item>
          </el-timeline>
          <div v-if="!(analysis.investigation || []).length" class="empty-tip">暂无排查步骤配置</div>
        </el-tab-pane>
        <el-tab-pane label="根因分析">
          <div class="analysis-note">根因链分层推进：直接原因 → 放大因素 → 检测滞后 → 凭据风险；「确定性」列区分实测推断与人工研判。</div>
          <el-table :data="analysis.rootCause || []" size="small" stripe border>
            <el-table-column prop="id" label="编号" width="60" />
            <el-table-column prop="layer" label="层次" width="100" />
            <el-table-column prop="finding" label="发现" min-width="260" show-overflow-tooltip />
            <el-table-column prop="evidence" label="实测证据" min-width="240" show-overflow-tooltip />
            <el-table-column prop="certainty" label="确定性" width="100">
              <template #default="{ row }"><el-tag size="small" :type="row.certainty === '实测推断' ? 'success' : 'info'">{{ row.certainty }}</el-tag></template>
            </el-table-column>
            <el-table-column prop="conclusion" label="研判结论" min-width="300" show-overflow-tooltip />
          </el-table>
          <div v-if="!(analysis.rootCause || []).length" class="empty-tip">暂无根因配置</div>
        </el-tab-pane>
        <el-tab-pane label="预防措施">
          <div class="analysis-note">与上方「SRE 防护预案 → 加固清单」同源，按 P0/P1/P2 排序；「验证方式」用于人工实施后自检。</div>
          <el-table :data="analysis.prevention || []" size="small" stripe border>
            <el-table-column prop="id" label="编号" width="60" />
            <el-table-column label="优先级" width="80">
              <template #default="{ row }"><el-tag size="small" :type="row.priority === 'P0' ? 'danger' : row.priority === 'P1' ? 'warning' : 'info'">{{ row.priority }}</el-tag></template>
            </el-table-column>
            <el-table-column prop="title" label="措施" min-width="220" show-overflow-tooltip />
            <el-table-column prop="risk" label="对应风险" min-width="260" show-overflow-tooltip />
            <el-table-column prop="command" label="操作要点" min-width="320" show-overflow-tooltip />
            <el-table-column prop="verify" label="验证方式" min-width="220" show-overflow-tooltip />
          </el-table>
          <div v-if="!(analysis.prevention || []).length" class="empty-tip">暂无预防措施配置</div>
        </el-tab-pane>
        <el-tab-pane label="原始日志证据">
          <div class="analysis-note">原始日志经字段白名单重组，只保留时间/类型/用户名/IP/端口，<b>不含口令明文</b>；展示条数受限，仅作证据样本。</div>
          <el-table :data="analysis.evidence?.failed || []" size="small" stripe border height="230">
            <el-table-column prop="time" label="时间" width="130" />
            <el-table-column label="类型" width="120">
              <template #default="{ row }"><el-tag size="small" :type="row.invalidUser ? 'warning' : 'danger'">失败{{ row.invalidUser ? '·无效用户' : '' }}</el-tag></template>
            </el-table-column>
            <el-table-column prop="user" label="用户名" width="120" />
            <el-table-column prop="ip" label="来源 IP" width="140" />
            <el-table-column prop="line" label="重组日志行" min-width="360" show-overflow-tooltip />
          </el-table>
          <div class="evidence-subtitle">成功登录样本（与可信基线比对）</div>
          <el-table :data="analysis.evidence?.success || []" size="small" stripe border height="180">
            <el-table-column prop="time" label="时间" width="130" />
            <el-table-column prop="type" label="认证方式" width="140" />
            <el-table-column prop="user" label="用户名" width="100" />
            <el-table-column prop="ip" label="来源 IP" width="140" />
            <el-table-column prop="line" label="重组日志行" min-width="360" show-overflow-tooltip />
          </el-table>
          <div v-if="!(analysis.evidence?.failed || []).length && !(analysis.evidence?.success || []).length" class="empty-tip">等待采集器落盘日志证据</div>
        </el-tab-pane>
      </el-tabs>
    </div>

    <div class="panel">
      <div class="panel-title">采集与留痕 <span class="panel-hint">本页只读；加固动作仅登记，不执行任何系统变更</span></div>
      <div class="trace-grid">
        <div><span>采集命令</span><code>{{ data.collectCommand }}</code></div>
        <div><span>取证数据</span><code>{{ analysis.sourceFile || '等待采集器落盘' }}</code></div>
        <div><span>活动留痕</span><code>{{ data.activityFile }}</code></div>
        <div><span>平台审计</span><code>{{ data.auditFile }}</code></div>
      </div>
    </div>

    <el-dialog v-model="hardenVisible" title="登记加固措施" width="480px">
      <div class="harden-info" v-if="hardenItem">
        <div><b>{{ hardenItem.id }} · {{ hardenItem.title }}</b></div>
        <div class="harden-risk">风险：{{ hardenItem.risk }}</div>
        <div class="harden-risk">操作要点：{{ hardenItem.command }}</div>
      </div>
      <el-input v-model="hardenNote" type="textarea" :rows="3" placeholder="备注：何时由谁实施、实施结果（仅登记，系统不自动执行）" />
      <template #footer>
        <el-button size="small" @click="hardenVisible = false">取消</el-button>
        <el-button size="small" type="primary" :loading="submitting" @click="submitHarden">确认登记</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted, nextTick } from 'vue'
import * as echarts from 'echarts'
import api from '../api'
import { ElMessage } from 'element-plus'

const data = ref({})
const analysis = ref({})
const playbook = ref({})
const loading = ref(false)
const submitting = ref(false)
const chart = ref(null)
let chartIns = null

const unknownSuccessCount = computed(() =>
  (data.value.data?.successIps || []).filter(i => !i.trusted).length)

// —— 统计时间段切换：窗口值由采集器按日志时间戳实算，「全部累计」用总数字段兜底 ——
const range = ref('today')
const winOptions = [
  { value: '1h', label: '最近1小时' },
  { value: 'today', label: '今日' },
  { value: '24h', label: '最近24小时' },
  { value: '7d', label: '最近7天' },
  { value: 'all', label: '全部累计' }
]
const hasWindows = computed(() => !!(data.value.data?.windows))
const rangeLabel = computed(() => (winOptions.find(o => o.value === range.value) || {}).label || '')
const curStat = computed(() => {
  const d = data.value.data || {}
  if (range.value === 'all' || !d.windows) {
    return {
      failed: d.totalFailed ?? '-',
      success: d.totalSuccess ?? '-',
      uniqueIps: (d.topAttackIps || []).length || '-',
      lastAttackAt: d.lastAttackAt || ''
    }
  }
  const w = d.windows[range.value] || {}
  return {
    failed: w.failed ?? '-',
    success: w.success ?? '-',
    selfLogins: w.selfLogins ?? 0,
    humanSuccess: w.humanSuccess ?? 0,
    uniqueIps: w.uniqueIps ?? '-',
    lastAttackAt: w.lastAttackAt || ''
  }
})
const peakHour = computed(() => {
  const arr = data.value.data?.hourly || []
  if (!arr.length) return '-'
  const top = arr.reduce((a, b) => (b.count > a.count ? b : a), arr[0])
  return top.count > 0 ? top.hour + ':00' : '-'
})
const peakCount = computed(() => {
  const arr = data.value.data?.hourly || []
  return arr.length ? Math.max(...arr.map(i => i.count)) : 0
})

function levelTag(level) {
  return level === '紧急' ? 'danger' : level === '高' ? 'warning' : 'info'
}

function renderChart() {
  if (!chart.value) return
  if (!chartIns) chartIns = echarts.init(chart.value)
  const arr = data.value.data?.hourly || []
  chartIns.setOption({
    tooltip: { trigger: 'axis' },
    grid: { left: 40, right: 16, top: 20, bottom: 28 },
    xAxis: { type: 'category', data: arr.map(i => i.hour + ':00'), axisLabel: { fontSize: 11 } },
    yAxis: { type: 'value', name: '失败次数' },
    series: [{
      type: 'bar',
      data: arr.map(i => ({
        value: i.count,
        itemStyle: { color: i.count === peakCount.value && i.count > 0 ? '#f56c6c' : '#409eff' }
      })),
      barMaxWidth: 24
    }]
  }, true)
}

async function load(silent = false) {
  if (!silent) loading.value = true
  try {
    const [ssh, pb, an] = await Promise.all([
      api.get('/security/ssh', { silent: true }),
      api.get('/security/playbook', { silent: true }),
      api.get('/security/analysis', { silent: true })
    ])
    data.value = Object.assign({}, ssh, pb)
    analysis.value = an || {}
    await nextTick()
    renderChart()
  } catch (e) {
    if (!silent) ElMessage.error('安全数据加载失败：' + (e.message || '未知错误'))
  } finally {
    loading.value = false
  }
}

const hardenVisible = ref(false)
const hardenItem = ref(null)
const hardenNote = ref('')
function openHarden(row) {
  hardenItem.value = row
  hardenNote.value = ''
  hardenVisible.value = true
}
async function submitHarden() {
  submitting.value = true
  try {
    await api.post('/security/harden', {
      hardeningId: hardenItem.value.id,
      note: hardenNote.value
    })
    ElMessage.success('已登记（留痕已写入审计与安全活动日志）；请按预案人工实施')
    hardenVisible.value = false
  } catch (e) {
    ElMessage.error('登记失败：' + (e.message || '未知错误'))
  } finally {
    submitting.value = false
  }
}

function onResize() { if (chartIns) chartIns.resize() }
// 自动刷新：60 秒静默拉一次（采集器每 10 分钟落盘一次，静默刷新不闪 loading）
let refreshTimer = null
onMounted(() => {
  load()
  refreshTimer = setInterval(() => load(true), 60000)
  window.addEventListener('resize', onResize)
})
onUnmounted(() => {
  if (refreshTimer) clearInterval(refreshTimer)
  window.removeEventListener('resize', onResize); if (chartIns) chartIns.dispose()
})
</script>

<style scoped>
.range-bar { display: flex; align-items: center; gap: 12px; margin-bottom: 14px; flex-wrap: wrap; }
.range-label { font-size: 13px; color: var(--text-regular, #606266); font-weight: 600; }
.range-hint { font-size: 12px; color: var(--text-muted, #909399); }
.self-note { display: block; font-size: 11px; color: var(--text-muted, #909399); font-weight: 400; margin-top: 2px; }
.toolbar { display: flex; align-items: center; gap: 8px; padding: 8px 12px; background: #fff; border: 1px solid var(--border); border-radius: 4px; font-size: 13px; color: var(--text-muted); margin-bottom: 16px; }
.toolbar .spacer { flex: 1; }
.path-hint { font-family: monospace; font-size: 12px; }
.main-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; }
.chart { height: 260px; width: 100%; }
.trace-grid { display: grid; gap: 8px; font-size: 13px; }
.trace-grid > div { display: flex; gap: 12px; align-items: baseline; }
.trace-grid span { color: var(--text-muted); min-width: 80px; }
.harden-info { background: #f5f7fa; border: 1px solid var(--border); border-radius: 4px; padding: 12px; margin-bottom: 12px; font-size: 13px; line-height: 1.8; }
.harden-risk { color: var(--text-muted); }
.analysis-note { font-size: 12px; color: var(--text-muted); line-height: 1.7; margin-bottom: 12px; padding: 8px 10px; background: #f5f7fa; border-radius: 4px; }
.analysis-step { font-size: 13px; line-height: 1.9; }
.analysis-step .step-title { font-weight: 600; color: var(--text-primary); }
.analysis-step .step-method, .analysis-step .step-evidence, .analysis-step .step-conclusion { color: var(--text-regular); }
.analysis-step .step-evidence { color: #409eff; }
.evidence-subtitle { font-size: 13px; font-weight: 600; margin: 14px 0 8px; color: var(--text-primary); }
@media (max-width: 900px) { .main-grid { grid-template-columns: 1fr; } }
</style>
