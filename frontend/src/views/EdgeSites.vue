<template>
  <div class="edge-page">
    <div class="page-header">
      <div>
        <h2>云边站点统一纳管</h2>
        <div class="subtitle">云边协同、边缘自治、应用批量下发、适配 Internet/专线/VPN/WireGuard 多组网 · 下发计划可追溯，不自动执行</div>
      </div>
      <el-button size="small" @click="load" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
    </div>

    <div class="site-grid">
      <div v-for="site in data.sites || []" :key="site.id" class="table-card site-card" :class="{ planned: site.kind === '规划中' }">
        <div class="site-head">
          <span class="site-name">{{ site.name }}</span>
          <el-tag size="small" :type="site.kind === '规划中' ? 'info' : site.kind === '中心集群' ? 'success' : 'warning'">{{ site.kind }}</el-tag>
        </div>
        <div class="site-metric">
          <b>{{ site.ready }}/{{ site.total }}</b><span>节点 Ready</span>
          <el-progress v-if="site.total" :percentage="Math.round(site.ready / site.total * 100)" :stroke-width="6" :show-text="false" style="flex:1;margin-left:12px" />
        </div>
        <div class="site-row"><span>区域</span><b>{{ site.region }}</b></div>
        <div class="site-row"><span>组网</span><b>{{ site.network }}</b></div>
        <div class="site-row"><span>模式</span><b>{{ site.mode }}</b></div>
        <div class="site-note">{{ site.note }}（{{ site.docRef }}）</div>
      </div>
    </div>

    <div class="bottom-grid">
      <div class="table-card">
        <div class="section-header">纳管节点 <span>实测自 Kubernetes Node API</span></div>
        <el-table :data="data.nodes || []" size="small" stripe height="330">
          <el-table-column prop="name" label="节点" min-width="130" />
          <el-table-column prop="internalIP" label="内部 IP" width="130" />
          <el-table-column prop="role" label="角色" width="110">
            <template #default="{ row }"><el-tag size="small" :type="row.role === 'control-plane' ? 'primary' : 'info'">{{ row.role }}</el-tag></template>
          </el-table-column>
          <el-table-column prop="arch" label="架构" width="80" />
          <el-table-column prop="zone" label="区域" width="100" />
          <el-table-column prop="pods" label="Pod" width="60" align="center" />
          <el-table-column label="状态" width="90">
            <template #default="{ row }"><span class="status" :class="row.status.toLowerCase()">{{ row.status }}</span></template>
          </el-table-column>
        </el-table>
      </div>

      <div class="table-card">
        <div class="section-header">应用批量下发计划 <span>生成命令清单 + 双留痕，不执行变更</span></div>
        <div class="form-grid">
          <el-select v-model="form.siteId" size="small" placeholder="目标站点">
            <el-option v-for="s in data.sites || []" :key="s.id" :label="s.name" :value="s.id" :disabled="s.kind === '规划中'" />
          </el-select>
          <el-input v-model="form.chart" size="small" placeholder="应用名（Chart）" />
          <el-input v-model="form.namespace" size="small" placeholder="命名空间" />
          <el-input v-model="form.imageTag" size="small" placeholder="镜像全路径:Tag" />
          <el-input-number v-model="form.replicas" size="small" :min="0" :max="100" controls-position="right" />
          <el-button type="primary" size="small" :loading="submitting" @click="submitBatch">生成计划</el-button>
        </div>
        <el-input v-model="form.note" size="small" placeholder="备注（可选）" style="margin-top:8px" />
        <div v-if="plan" class="plan-box">
          <div class="plan-head">计划 {{ plan.id }} · 站点 {{ plan.site }} · 留痕 {{ plan.activityFile }}</div>
          <pre>{{ plan.commands.join('\n') }}</pre>
          <div class="plan-warning">{{ plan.warning }}</div>
        </div>
        <div class="plan-list-title">历史下发计划</div>
        <el-table :data="data.batchPlans || []" size="small" height="120" empty-text="暂无计划">
          <el-table-column prop="time" label="时间" width="150" />
          <el-table-column prop="id" label="计划号" width="140" />
          <el-table-column prop="detail" label="内容" min-width="160" show-overflow-tooltip />
        </el-table>
      </div>
    </div>

    <!-- 低频信息收进默认折叠面板：能力对照与配置路径 -->
    <el-collapse class="more-collapse">
      <el-collapse-item name="more">
        <template #title><el-icon><InfoFilled /></el-icon>&nbsp;云边协同能力对照与配置依据（低频信息，点击展开）</template>
        <el-table :data="data.capabilities || []" size="small" stripe>
          <el-table-column prop="name" label="能力" min-width="220" />
          <el-table-column prop="source" label="来源/现状" min-width="320" />
          <el-table-column label="状态" width="100">
            <template #default="{ row }"><el-tag size="small" :type="row.status === 'planned' ? 'info' : 'warning'">{{ row.status === 'planned' ? '规划中' : '部分具备' }}</el-tag></template>
          </el-table-column>
        </el-table>
        <div class="path-note">配置 {{ data.configPath || '-' }} · 活动留痕 {{ data.activityFile || '-' }}</div>
      </el-collapse-item>
    </el-collapse>
  </div>
</template>

<script setup>
import { ref, reactive, onMounted } from 'vue'
import { ElMessage } from 'element-plus'
import api from '../api'

const data = ref({})
const loading = ref(false)
const submitting = ref(false)
const plan = ref(null)
const form = reactive({ siteId: 'cloud-edge', chart: '', namespace: 'default', imageTag: '192.0.2.10:18002/apps/demo:latest', replicas: 1, note: '' })

async function load() {
  loading.value = true
  try {
    data.value = await api.get('/fusion/edge', { silent: true })
    if (!form.siteId && (data.value.sites || []).length) form.siteId = data.value.sites[0].id
  } finally { loading.value = false }
}

async function submitBatch() {
  if (!form.siteId || !form.chart.trim()) { ElMessage.warning('请选择站点并填写应用名'); return }
  submitting.value = true
  try {
    plan.value = await api.post('/fusion/edge/batch', form)
    ElMessage.success('下发计划已生成并留痕')
    await load()
  } finally { submitting.value = false }
}

onMounted(load)
</script>

<style scoped>
.edge-page{display:flex;flex-direction:column;gap:16px}
.site-grid{display:grid;grid-template-columns:repeat(3,1fr);gap:16px}
.site-card.planned{opacity:.75}
.site-head{display:flex;justify-content:space-between;align-items:center;margin-bottom:10px}
.site-name{font-weight:600;font-size:14px;color:var(--text-title,#1a2b4a)}
.site-metric{display:flex;align-items:center;gap:6px;margin-bottom:10px;font-size:12px;color:#909399}
.site-metric b{font-size:20px;color:#1a2b4a}
.site-row{display:flex;justify-content:space-between;gap:8px;font-size:12px;padding:5px 0;border-bottom:1px solid #ebeef5}
.site-row span{color:#909399;white-space:nowrap}.site-row b{text-align:right;font-weight:400;color:#303133}
.site-note{font-size:11px;color:#909399;margin-top:10px;line-height:1.5}
.bottom-grid{display:grid;grid-template-columns:1.15fr 1fr;gap:16px}
.section-header{font-size:15px;font-weight:600;color:var(--text-title,#1a2b4a);margin-bottom:12px}
.section-header span{font-size:11px;color:#909399;font-weight:400;margin-left:8px}
.status{font-size:12px;font-weight:400}.status.ready{color:#67c23a}.status.notready{color:#f56c6c}
.form-grid{display:grid;grid-template-columns:1fr 1fr;gap:8px}
.plan-box{margin-top:12px;background:#f5f7fa;border:1px solid #e4e7ed;border-radius:8px;padding:10px}
.plan-head{font-size:11px;color:#326ce5;margin-bottom:6px;word-break:break-all}
.plan-box pre{margin:0;font-size:11px;line-height:1.65;white-space:pre-wrap;word-break:break-all;color:#303133}
.plan-warning{font-size:11px;color:#e6a23c;margin-top:6px}
.plan-list-title{font-size:12px;color:#909399;margin:12px 0 6px}
.more-collapse{border:1px solid #e4e7ed;border-radius:8px;background:var(--card-bg,#fff);padding:0 16px;}
.more-collapse :deep(.el-collapse-item__header){font-size:13px;color:#606266;border-bottom:none;}
.more-collapse :deep(.el-collapse-item__wrap){border-bottom:none;}
.path-note{font-size:11px;color:#909399;margin-top:10px;font-family:monospace;word-break:break-all}
@media(max-width:1200px){.site-grid,.bottom-grid{grid-template-columns:1fr}}
</style>
