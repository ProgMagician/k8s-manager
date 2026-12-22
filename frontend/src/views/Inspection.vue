<template>
  <div class="inspection">
    <el-card shadow="never">
      <template #header>
        <div class="card-head">
          <div>
            <span class="title">一键巡检报告</span>
            <span class="sub">现场采集集群全维度数据，生成可下载的分析报告</span>
          </div>
          <div class="actions">
            <el-button type="primary" :loading="loading" @click="loadData">
              <el-icon><Refresh /></el-icon>&nbsp;刷新数据
            </el-button>
            <el-button type="success" :disabled="!data" @click="download('html')">
              <el-icon><Download /></el-icon>&nbsp;导出 HTML
            </el-button>
            <el-button :disabled="!data" @click="download('md')">
              <el-icon><Document /></el-icon>&nbsp;导出 Markdown
            </el-button>
          </div>
        </div>
      </template>

      <el-alert v-if="!data && !loading" title="点击「刷新数据」开始巡检采集" type="info" :closable="false" show-icon />

      <div v-if="data" v-loading="loading">
        <!-- 生成信息 -->
        <div class="gen-info">
          采集时间：<b>{{ data.generatedAt }}</b>　|　集群版本：<b>v{{ data.version }}</b>
          <span class="spacer"></span>
          <el-tag :type="data.nodeReady < data.nodeTotal ? 'warning' : 'success'" size="small">
            节点 {{ data.nodeReady }}/{{ data.nodeTotal }} Ready
          </el-tag>
        </div>

        <!-- 概况卡片 -->
        <el-row :gutter="14" class="stat-row">
          <el-col :span="4"><div class="stat"><div class="v">{{ data.nodeReady }}/{{ data.nodeTotal }}</div><div class="l">Ready 节点</div></div></el-col>
          <el-col :span="4"><div class="stat"><div class="v" :class="{bad:data.podAbnormal.length>0}">{{ data.podAbnormal.length }}</div><div class="l">异常 Pod</div></div></el-col>
          <el-col :span="4"><div class="stat"><div class="v" :class="{bad:data.alertReal>0}">{{ data.alertReal }}</div><div class="l">待处理告警</div></div></el-col>
          <el-col :span="4"><div class="stat"><div class="v">{{ data.workloads.length }}</div><div class="l">工作负载</div></div></el-col>
          <el-col :span="4"><div class="stat"><div class="v">{{ data.podRunning }}/{{ data.podTotal }}</div><div class="l">运行中 Pod</div></div></el-col>
          <el-col :span="4"><div class="stat"><div class="v">{{ data.targetsUp }}/{{ data.targetsUp+data.targetsDown }}</div><div class="l">采集目标 Up</div></div></el-col>
        </el-row>

        <!-- 详细数据分栏 -->
        <el-tabs>
          <el-tab-pane label="节点状态">
            <el-table :data="data.nodes" stripe size="small" style="width:100%">
              <el-table-column prop="name" label="节点" min-width="130" />
              <el-table-column label="状态" width="100">
                <template #default="{row}"><el-tag :type="row.status==='Ready'?'success':'danger'" size="small">{{ row.status }}</el-tag></template>
              </el-table-column>
              <el-table-column prop="roles" label="角色" width="100" />
              <el-table-column prop="internalIP" label="IP" width="140" />
              <el-table-column prop="kubelet" label="Kubelet" width="100" />
              <el-table-column prop="os" label="OS" min-width="160" />
              <el-table-column label="CPU 使用" width="110">
                <template #default="{row}">{{ row.hasMetrics ? row.cpuUsePct.toFixed(1)+'%' : '—' }}</template>
              </el-table-column>
              <el-table-column label="内存使用" width="110">
                <template #default="{row}">{{ row.hasMetrics ? row.memUsePct.toFixed(1)+'%' : '—' }}</template>
              </el-table-column>
            </el-table>
          </el-tab-pane>

          <el-tab-pane :label="'异常 Pod ('+data.podAbnormal.length+')'">
            <el-table :data="data.podAbnormal" stripe size="small" style="width:100%" empty-text="无异常 Pod">
              <el-table-column prop="namespace" label="命名空间" width="150" />
              <el-table-column prop="name" label="Pod" min-width="200" />
              <el-table-column prop="status" label="状态" width="120" />
              <el-table-column prop="node" label="节点" width="140" />
              <el-table-column prop="restarts" label="重启次数" width="100" />
            </el-table>
          </el-tab-pane>

          <el-tab-pane :label="'活动告警 ('+data.alertTotal+')'">
            <el-table :data="data.alerts" stripe size="small" style="width:100%" max-height="460" empty-text="无活动告警">
              <el-table-column label="状态" width="100">
                <template #default="{row}"><el-tag :type="row.silenced?'success':'warning'" size="small">{{ row.silenced?'已静默':'待处理' }}</el-tag></template>
              </el-table-column>
              <el-table-column prop="name" label="告警名称" min-width="200" />
              <el-table-column prop="severity" label="级别" width="100" />
              <el-table-column prop="instance" label="对象" min-width="160" />
              <el-table-column prop="summary" label="说明" min-width="220" show-overflow-tooltip />
            </el-table>
          </el-tab-pane>

          <el-tab-pane label="工作负载">
            <el-table :data="data.workloads" stripe size="small" style="width:100%" max-height="460">
              <el-table-column prop="kind" label="类型" width="130" />
              <el-table-column prop="namespace" label="命名空间" width="140" />
              <el-table-column prop="name" label="名称" min-width="200" />
              <el-table-column prop="replicas" label="期望副本" width="100" />
              <el-table-column label="就绪副本" width="100">
                <template #default="{row}"><span :style="{color:row.ready<row.replicas?'#e6a23c':'#67c23a'}">{{ row.ready }}</span></template>
              </el-table-column>
            </el-table>
          </el-tab-pane>

          <el-tab-pane :label="'Warning 事件 ('+data.warnings.length+')'">
            <el-table :data="data.warnings" stripe size="small" style="width:100%" max-height="460" empty-text="无 Warning 事件">
              <el-table-column prop="namespace" label="命名空间" width="140" />
              <el-table-column prop="object" label="对象" min-width="200" />
              <el-table-column prop="reason" label="原因" width="160" />
              <el-table-column prop="age" label="次数" width="90" />
              <el-table-column prop="message" label="消息" min-width="260" show-overflow-tooltip />
            </el-table>
          </el-tab-pane>
        </el-tabs>
      </div>
    </el-card>
  </div>
</template>

<script setup>
import { ref } from 'vue'
import { ElMessage } from 'element-plus'
import api from '../api'

const loading = ref(false)
const data = ref(null)

async function loadData() {
  loading.value = true
  try {
    data.value = await api.get('/report/data')
    ElMessage.success('巡检数据采集完成')
  } catch (e) {
    // 错误提示已由拦截器处理
  } finally {
    loading.value = false
  }
}

// 带 Token 下载文件：用 fetch 拿 blob，再创建临时链接触发下载
// （直接 <a href> 不会带 Authorization 头，会被后端的 JWT 中间件拦截）
async function download(format) {
  try {
    const token = localStorage.getItem('k8m_token')
    const resp = await fetch(`/api/report/export?format=${format}`, {
      headers: { Authorization: 'Bearer ' + token }
    })
    if (!resp.ok) throw new Error('导出失败 HTTP ' + resp.status)
    const blob = await resp.blob()
    const ext = format === 'md' ? 'md' : 'html'
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    const d = new Date()
    const stamp = d.getFullYear() + String(d.getMonth()+1).padStart(2,'0') + String(d.getDate()).padStart(2,'0')
    a.href = url
    a.download = `k8s-inspect-${stamp}.${ext}`
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
    URL.revokeObjectURL(url)
    ElMessage.success(`已导出 ${ext.toUpperCase()} 报告`)
  } catch (e) {
    ElMessage.error('导出失败：' + e.message)
  }
}
</script>

<style scoped>
.inspection { padding: 4px; }
.card-head { display:flex; align-items:center; justify-content:space-between; flex-wrap:wrap; gap:10px; }
.title { font-size:16px; font-weight:600; }
.sub { font-size:12px; color:#909399; margin-left:12px; }
.actions { display:flex; gap:8px; }
.gen-info { display:flex; align-items:center; gap:8px; font-size:13px; color:#606266; margin-bottom:16px; }
.spacer { flex:1; }
.stat-row { margin-bottom:18px; }
.stat { background:linear-gradient(135deg,#f8fafc,#eef3fb); border:1px solid #e8edf3; border-radius:10px; padding:16px 8px; text-align:center; }
.stat .v { font-size:24px; font-weight:700; color:#326ce5; }
.stat .v.bad { color:#f56c6c; }
.stat .l { font-size:12px; color:#909399; margin-top:6px; }
</style>
