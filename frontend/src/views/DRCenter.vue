<template>
  <div class="dr-page">
    <div class="page-header">
      <div>
        <h2>六层业务连续性中心</h2>
        <div class="subtitle">平台/数据/应用/服务/发布/网络六层模型 · 实测信号取自集群，RTO/RPO 与 VIP 为文档规划值</div>
      </div>
      <el-button size="small" @click="load" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
    </div>

    <div class="center-grid">
      <div v-for="center in data.centers || []" :key="center.id" class="table-card center-card">
        <div class="center-head">
          <span class="center-name">{{ center.name }}</span>
          <el-tag size="small" :type="center.role.includes('规划') ? 'info' : center.role.includes('边缘') ? 'warning' : 'success'">{{ center.role }}</el-tag>
        </div>
        <div class="center-row"><span>网络</span><b>{{ center.network }}</b></div>
        <div class="center-row"><span>入口</span><b>{{ center.vip }}</b></div>
        <div class="center-row">
          <span>目标 RTO/RPO</span><b>{{ center.rtoMinutes }} min / {{ center.rpoMinutes }} min</b>
        </div>
        <div class="center-row"><span>依据</span><b>{{ center.docRef }}</b></div>
        <div class="center-note">{{ center.note }}</div>
      </div>
    </div>

    <div class="stat-grid">
      <div class="stat-card"><div class="icon-box" style="background:#326ce5"><el-icon><Folder /></el-icon></div><div><div class="label">etcd 可达</div><div class="value">{{ data.etcd?.reachable ?? '-' }}<small>/{{ data.etcd?.members ?? '-' }}</small></div><div class="trend">Key {{ data.etcd?.keys ?? '-' }} · 最大占用 {{ Number(data.etcd?.maxUsedPercent || 0).toFixed(1) }}%</div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#13a8a8"><el-icon><Box /></el-icon></div><div><div class="label">Harbor 镜像仓库</div><div class="value status-text" :class="data.harbor?.healthy ? 'ok' : 'bad'">{{ data.harbor?.healthy ? 'healthy' : (data.harbor?.status || '-') }}</div><div class="trend">{{ data.harbor?.url || '-' }} · 备仓库未建设</div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#e6a23c"><el-icon><Files /></el-icon></div><div><div class="label">本地备份</div><div class="value">{{ data.backupTotal ?? '-' }}</div><div class="trend">来源 /opt/cluster-backups</div></div></div>
      <div class="stat-card"><div class="icon-box" style="background:#67c23a"><el-icon><Stamp /></el-icon></div><div><div class="label">已登记演练</div><div class="value">{{ (data.activities || []).filter(a => a.action === '容灾演练登记').length }}</div><div class="trend">仅登记，不执行真实切换</div></div></div>
    </div>

    <div class="table-card">
      <div class="section-header">六层容灾态势 <span>「实测信号」来自集群，「恢复目标」来自文档</span></div>
      <el-table :data="data.layers || []" size="small" stripe border>
        <el-table-column prop="name" label="层级" width="90" />
        <el-table-column prop="target" label="文档恢复目标" min-width="300" show-overflow-tooltip />
        <el-table-column prop="signal" label="实测信号源" width="150" />
        <el-table-column prop="measured" label="当前实测值" width="130" />
        <el-table-column prop="docRef" label="出处" width="190" show-overflow-tooltip />
        <el-table-column label="口径" width="80"><template #default><el-tag size="small" type="success" effect="plain">实测</el-tag></template></el-table-column>
      </el-table>
    </div>

    <div class="bottom-grid">
      <div class="table-card">
        <div class="section-header">备份记录 <span>最近 12 份，路径可直接回溯</span></div>
        <el-table :data="data.backups || []" size="small" stripe height="280" empty-text="未采集到备份文件">
          <el-table-column prop="time" label="时间" width="110" />
          <el-table-column prop="dir" label="类别" width="70" />
          <el-table-column prop="file" label="文件名" min-width="170" show-overflow-tooltip />
          <el-table-column prop="size" label="大小" width="80" />
          <el-table-column prop="path" label="完整路径" min-width="200" show-overflow-tooltip />
        </el-table>
      </div>
      <div class="table-card">
        <div class="section-header">演练与操作留痕</div>
        <el-alert type="info" :closable="false" show-icon title="演练登记只写日志，不执行主备切换"
          description="每次登记同时写入平台审计 audit.jsonl 与融合活动 fusion-activities.jsonl，可在下方列表及「审计日志」页面核对。" />
        <div class="form-row">
          <el-input v-model="form.title" placeholder="演练主题，如：Harbor 主备切换桌面推演" size="small" maxlength="120" />
          <el-input v-model="form.scope" placeholder="范围（可选）" size="small" style="width:140px" />
        </div>
        <div class="form-row">
          <el-input v-model="form.result" placeholder="结论/备注（可选）" size="small" />
          <el-button type="primary" size="small" :loading="submitting" @click="submitDrill">登记演练</el-button>
        </div>
        <div v-if="lastRecord" class="last-record">
          已登记：<b>{{ lastRecord.id }}</b> · 活动文件 {{ lastRecord.activityFile }} · 审计文件 {{ lastRecord.auditFile }}
        </div>
        <el-table :data="(data.activities || []).filter(a => a.action === '容灾演练登记')" size="small" height="150" empty-text="暂无演练记录">
          <el-table-column prop="time" label="时间" width="150" />
          <el-table-column prop="target" label="主题" min-width="140" show-overflow-tooltip />
          <el-table-column prop="username" label="操作人" width="80" />
        </el-table>
      </div>
    </div>

    <!-- 低频信息收进默认折叠面板：边界说明与配置路径 -->
    <el-collapse class="more-collapse">
      <el-collapse-item name="more">
        <template #title><el-icon><InfoFilled /></el-icon>&nbsp;现场边界说明与配置依据（低频信息，点击展开）</template>
        <ul class="notes"><li v-for="n in data.notes || []" :key="n">{{ n }}</li></ul>
        <div class="path-note">配置 {{ data.configPath || '-' }} · 留痕 {{ data.activityFile || '-' }}</div>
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
const lastRecord = ref(null)
const form = reactive({ title: '', scope: '', result: '' })

async function load() {
  loading.value = true
  try { data.value = await api.get('/fusion/dr', { silent: true }) } finally { loading.value = false }
}

async function submitDrill() {
  if (!form.title.trim()) { ElMessage.warning('请填写演练主题'); return }
  submitting.value = true
  try {
    lastRecord.value = await api.post('/fusion/dr/drill', form)
    ElMessage.success('演练已登记并留痕')
    form.title = ''; form.scope = ''; form.result = ''
    await load()
  } finally { submitting.value = false }
}

onMounted(load)
</script>

<style scoped>
.dr-page{display:flex;flex-direction:column;gap:16px;}
.center-grid{display:grid;grid-template-columns:repeat(3,1fr);gap:16px}
.center-card .center-head{display:flex;justify-content:space-between;align-items:center;gap:8px;margin-bottom:10px}
.center-name{font-weight:600;font-size:14px;color:var(--text-title,#1a2b4a)}
.center-row{display:flex;justify-content:space-between;gap:10px;font-size:12px;padding:5px 0;border-bottom:1px solid #ebeef5}
.center-row span{color:#909399}.center-row b{text-align:right;color:#303133;font-weight:400}
.center-note{font-size:11px;color:#909399;margin-top:10px;line-height:1.5}
.stat-card .value small{font-size:13px;color:#909399;font-weight:400}
.stat-card .value.status-text{font-size:17px;line-height:32px}
.stat-card .value.ok{color:#67c23a}.stat-card .value.bad{color:#f56c6c}
.section-header{font-size:15px;font-weight:600;color:var(--text-title,#1a2b4a);margin-bottom:12px}
.section-header span{font-size:11px;color:#909399;font-weight:400;margin-left:8px}
.bottom-grid{display:grid;grid-template-columns:1.2fr 1fr;gap:16px}
.form-row{display:flex;gap:8px;margin-top:10px}
.last-record{font-size:12px;color:#67c23a;margin-top:8px;word-break:break-all}
.notes{margin:0;padding-left:20px;font-size:12px;color:#606266;line-height:1.9}
.more-collapse{border:1px solid #e4e7ed;border-radius:8px;background:var(--card-bg,#fff);padding:0 16px;}
.more-collapse :deep(.el-collapse-item__header){font-size:13px;color:#606266;border-bottom:none;}
.more-collapse :deep(.el-collapse-item__wrap){border-bottom:none;}
.path-note{font-size:11px;color:#909399;margin-top:8px;font-family:monospace;word-break:break-all}
@media(max-width:1200px){.center-grid,.bottom-grid{grid-template-columns:1fr;}}
</style>
