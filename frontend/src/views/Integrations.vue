<template>
  <div>
    <div class="page-header">
      <div>
        <h2>工具链集成中心</h2>
        <div class="subtitle">集中查看监控、日志、镜像仓库、AIOps 与虚拟机电源代理的健康状态；对应截图中的工具链/流水线/服务集成入口</div>
      </div>
      <el-button @click="load" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;检测</el-button>
    </div>

    <div class="integration-grid">
      <div v-for="item in integrations" :key="item.key" class="integration-card" @click="go(item.route)">
        <div class="card-head">
          <span class="card-icon">{{ item.icon }}</span>
          <span class="card-title">{{ item.name }}</span>
          <el-tag :type="item.health ? 'success' : 'danger'" size="small" effect="dark">{{ item.health ? '正常' : '异常' }}</el-tag>
        </div>
        <div class="card-desc">{{ item.description }}</div>
        <div class="card-detail">{{ item.detail || '点击查看详情 →' }}</div>
      </div>
    </div>

    <div class="panel">
      <div class="panel-title">应用交付与流水线说明</div>
      <el-alert type="info" :closable="false" show-icon
        title="本平台当前采用 Git push → 服务器端 post-receive hook → 原子切换版本目录 → systemd 重启的轻量 CI/CD 流程；不是内嵌 Tekton/Jenkins 流水线。" />
      <div class="flow">
        <div class="flow-step"><b>1. 提交</b><span>本地 git push 到服务器裸仓库</span></div>
        <div class="flow-arrow">→</div>
        <div class="flow-step"><b>2. 构建</b><span>Go 编译 + Vite 前端构建</span></div>
        <div class="flow-arrow">→</div>
        <div class="flow-step"><b>3. 发布</b><span>版本目录原子切换软链</span></div>
        <div class="flow-arrow">→</div>
        <div class="flow-step"><b>4. 验证</b><span>健康检查失败自动回滚</span></div>
      </div>
      <div class="panel-actions">
        <el-button size="small" @click="$router.push('/create')">创建服务</el-button>
        <el-button size="small" @click="$router.push('/harbor')">镜像仓库</el-button>
        <el-button size="small" @click="$router.push('/topology')">服务拓扑</el-button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import api from '../api'

const router = useRouter()
const loading = ref(false)
const integrations = ref([
  { key: 'monitor', name: '监控中心', icon: '📈', route: '/monitoring', endpoint: '/monitor/health', description: 'Prometheus + Alertmanager + node-exporter', detail: '', health: false },
  { key: 'elk', name: '日志中心', icon: '📄', route: '/logs', endpoint: '/elk/health', description: 'Elasticsearch + Filebeat 日志检索', detail: '', health: false },
  { key: 'harbor', name: 'Harbor 镜像仓库', icon: '📦', route: '/harbor', endpoint: '/harbor/health', description: '私有镜像仓库与制品管理', detail: '', health: false },
  { key: 'aiops', name: 'AIOps 引擎', icon: '🤖', route: '/aiops', endpoint: '/aiops/health', description: '健康分、根因定位、预测与自愈剧本', detail: '', health: false },
  { key: 'vm', name: '虚拟机电源代理', icon: '🖥️', route: '/nodes', endpoint: '/vm/health', description: '宿主机 vmrun 代理，节点断电开机入口', detail: '', health: false }
])

function brief(res) {
  if (!res) return ''
  if (typeof res === 'string') return res.slice(0, 80)
  return JSON.stringify(res).slice(0, 100)
}
async function load() {
  loading.value = true
  try {
    await Promise.all(integrations.value.map(async item => {
      try {
        const res = await api.get(item.endpoint, { silent: true })
        item.health = true
        item.detail = brief(res)
      } catch (e) {
        item.health = false
        item.detail = '接口不可用，请检查组件服务'
      }
    }))
  } finally { loading.value = false }
}
function go(route) { router.push(route) }
onMounted(load)
</script>

<style scoped>
.integration-grid { display:grid; grid-template-columns:repeat(3,1fr); gap:14px; margin-bottom:16px; }
.integration-card { background:var(--card-bg,#fff); border:1px solid var(--border-color,#e4e7ed); border-radius:10px; padding:16px; cursor:pointer; transition:.2s; }
.integration-card:hover { box-shadow:0 6px 18px rgba(50,108,229,.14); transform:translateY(-2px); }
.card-head { display:flex; align-items:center; gap:8px; }
.card-icon { font-size:20px; }
.card-title { font-weight:600; flex:1; }
.card-desc { font-size:12px; color:#606266; margin-top:10px; }
.card-detail { font-size:11px; color:#909399; margin-top:8px; font-family:monospace; white-space:nowrap; overflow:hidden; text-overflow:ellipsis; }
.panel { background:var(--card-bg,#fff); border:1px solid var(--border-color,#e4e7ed); border-radius:10px; padding:16px; }
.panel-title { font-weight:600; margin-bottom:12px; }
.flow { display:flex; align-items:center; gap:10px; margin:18px 0; flex-wrap:wrap; }
.flow-step { background:#f4f7fd; border-radius:8px; padding:10px 14px; display:flex; flex-direction:column; gap:4px; font-size:12px; color:#606266; }
.flow-step b { color:#1a2b4a; }
.flow-arrow { color:#409eff; font-size:18px; }
.panel-actions { display:flex; gap:8px; }
@media (max-width:1100px) { .integration-grid { grid-template-columns:1fr; } }
</style>
