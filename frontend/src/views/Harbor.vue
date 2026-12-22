<template>
  <div>
    <div class="page-header">
      <div>
        <h2>Harbor 镜像仓库</h2>
        <div class="subtitle">
          集中镜像仓库（k8s-master01:18002）· 集群内镜像统一从 Harbor 拉取，节点本地缓存兜底
          <span v-if="lastUpdated" style="color:#409eff;font-weight:500"> · 最后更新 {{ lastUpdated }}</span>
        </div>
      </div>
      <div style="display:flex;gap:8px;align-items:center">
        <el-tag :type="health.healthy ? 'success' : 'danger'" effect="plain">
          {{ health.healthy ? 'Harbor 健康' : 'Harbor 异常' }}
        </el-tag>
        <el-button :loading="loading" @click="loadAll"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
        <el-button type="primary" @click="openPull">节点拉取镜像</el-button>
      </div>
    </div>

    <!-- 说明 -->
    <div class="table-card">
      <el-alert type="success" :closable="false" show-icon
        title="Harbor 已部署并接管集群镜像分发：构建推送统一走 Harbor 分类 project，工作负载引用全部指向 192.0.2.10:18002，各节点已预拉取本地缓存（imagePullPolicy=IfNotPresent）。" />
      <el-descriptions :column="2" border size="small" style="margin-top:12px">
        <el-descriptions-item label="访问地址">
          <span style="font-family:monospace">http://192.0.2.10:18002</span>
          （凭据通过 HARBOR_USER / HARBOR_PASSWORD 环境变量注入，不在页面展示）
        </el-descriptions-item>
        <el-descriptions-item label="分类规则">
          k8s-base 系统组件 / monitoring 监控 / elk 日志 / polardbx 数据库 / devops 工具链 / infra 基础设施 / apps 自建应用 / base 通用基础镜像
        </el-descriptions-item>
        <el-descriptions-item label="containerd 配置">
          四健康节点均已配置 Harbor 拉取源（master01/02/03 走 mirrors 段、node01 走 certs.d 目录模式），crictl pull 与 kubelet 拉取可直接访问
        </el-descriptions-item>
        <el-descriptions-item label="风险提示">
          Harbor 单实例在 master01；master01 关机期间新镜像首次拉取不可用，已有本地缓存的镜像不受影响
        </el-descriptions-item>
      </el-descriptions>
    </div>

    <!-- 统计 -->
    <el-row :gutter="16" style="margin:16px 0">
      <el-col :span="6"><div class="stat-box"><div class="stat-label">分类项目</div><div class="stat-value">{{ stats.projects ?? '-' }}</div></div></el-col>
      <el-col :span="6"><div class="stat-box"><div class="stat-label">仓库数</div><div class="stat-value">{{ stats.repos ?? '-' }}</div></div></el-col>
      <el-col :span="6"><div class="stat-box"><div class="stat-label">制品（tag）数</div><div class="stat-value">{{ stats.artifacts ?? '-' }}</div></div></el-col>
      <el-col :span="6"><div class="stat-box"><div class="stat-label">存储占用</div><div class="stat-value">{{ stats.storageSize || '-' }}</div></div></el-col>
    </el-row>

    <!-- 分类项目 Tab + 仓库列表 -->
    <div class="table-card">
      <div style="display:flex;align-items:center;gap:10px;margin-bottom:12px;flex-wrap:wrap">
        <h3 style="margin:0">分类仓库</h3>
        <el-radio-group v-model="activeProject" size="small" @change="loadRepos">
          <el-radio-button v-for="p in projects" :key="p.name" :value="p.name">{{ p.name }}（{{ p.repoCount }}）</el-radio-button>
        </el-radio-group>
        <el-input v-model="keyword" size="small" clearable placeholder="搜索仓库名" style="width:220px;margin-left:auto" />
      </div>
      <el-table :data="filteredRepos" stripe size="small" v-loading="repoLoading" row-key="fullName" @expand-change="onExpand">
        <el-table-column type="expand">
          <template #default="{row}">
            <div style="padding:4px 24px">
              <div v-if="tagLoading[row.fullName]" style="color:#909399;font-size:12px">加载制品中...</div>
              <el-table v-else :data="artifacts[row.fullName] || []" size="small" border>
                <el-table-column label="Tag" min-width="180">
                  <template #default="{row:a}"><span style="font-family:monospace">{{ (a.tags || []).join(', ') || '(无 tag)' }}</span></template>
                </el-table-column>
                <el-table-column label="Digest" width="130">
                  <template #default="{row:a}"><span style="font-family:monospace;color:#909399">sha256:{{ a.digest }}</span></template>
                </el-table-column>
                <el-table-column prop="size" label="大小" width="100" />
                <el-table-column label="推送时间" width="170">
                  <template #default="{row:a}">{{ (a.pushTime || '').replace('T', ' ').slice(0, 19) }}</template>
                </el-table-column>
                <el-table-column prop="pullCount" label="拉取次数" width="90" />
                <el-table-column label="完整引用" min-width="280">
                  <template #default="{row:a}">
                    <div style="display:flex;align-items:center;gap:6px">
                      <span style="font-family:monospace;font-size:12px">{{ fullRef(row.fullName, a.tags) }}</span>
                      <el-button link size="small" type="primary" @click="copyRef(fullRef(row.fullName, a.tags))">复制</el-button>
                    </div>
                  </template>
                </el-table-column>
              </el-table>
            </div>
          </template>
        </el-table-column>
        <el-table-column prop="name" label="仓库" min-width="260" show-overflow-tooltip>
          <template #default="{row}"><span style="font-family:monospace">{{ row.name }}</span></template>
        </el-table-column>
        <el-table-column prop="artifactCount" label="制品数" width="90" />
        <el-table-column prop="pullCount" label="累计拉取" width="100" />
        <el-table-column label="最近更新" width="170">
          <template #default="{row}">{{ (row.updateTime || '').replace('T', ' ').slice(0, 19) }}</template>
        </el-table-column>
        <el-table-column label="操作" width="170" fixed="right">
          <template #default="{row}">
            <el-button link type="primary" size="small" @click="viewTags(row)">查看制品</el-button>
            <el-button link type="success" size="small" @click="fillPull(fullRef(row.fullName, null))">节点拉取</el-button>
          </template>
        </el-table-column>
      </el-table>
      <div style="margin-top:8px;font-size:12px;color:#909399">
        共 {{ filteredRepos.length }} 个仓库 · 展开「查看制品」可见 tag 与完整镜像引用
      </div>
    </div>

    <!-- 节点拉取弹窗（复用镜像仓库页的 crictl pull 能力） -->
    <el-dialog v-model="pullVisible" title="在节点拉取 Harbor 镜像（本地缓存）" width="560px">
      <el-form label-width="100px" size="small">
        <el-form-item label="目标节点">
          <el-select v-model="pullForm.node" style="width:100%">
            <el-option v-for="n in (nodes || [])" :key="n.name" :label="n.name + '（' + n.internalIP + '）'" :value="n.name" />
          </el-select>
        </el-form-item>
        <el-form-item label="镜像 REF">
          <el-input v-model="pullForm.image" placeholder="例如：192.0.2.10:18002/apps/aiops-engine:v3" />
        </el-form-item>
        <el-form-item label="说明">
          <div style="font-size:12px;color:#909399;line-height:1.6">
            通过 crictl pull 从 Harbor 拉取到节点本地 containerd（四节点已配置 Harbor mirror）。超时上限 4 分钟，仅写入节点本地缓存。
          </div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="pullVisible = false">取消</el-button>
        <el-button type="primary" :loading="pulling" @click="doPull">开始拉取</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted } from 'vue'
import { ElMessage } from 'element-plus'
import api from '../api'

const harborHost = '192.0.2.10:18002'
const health = ref({})
const stats = ref({})
const projects = ref([])
const activeProject = ref('')
const repos = ref([])
const keyword = ref('')
const repoLoading = ref(false)
const artifacts = reactive({})
const tagLoading = reactive({})
const nodes = ref([])
const lastUpdated = ref('')
const loading = ref(false)

const pullVisible = ref(false)
const pulling = ref(false)
const pullForm = ref({ node: '', image: '' })

const filteredRepos = computed(() => {
  const k = keyword.value.trim().toLowerCase()
  if (!k) return repos.value
  return repos.value.filter(r => (r.name || '').toLowerCase().includes(k))
})

function now() { return new Date().toLocaleTimeString('zh-CN', { hour12: false }) }

// fullName 已含 project 前缀（Harbor 返回的仓库名即 project/repo），直接拼 host 即为完整引用
function fullRef(fullName, tags) {
  const t = tags && tags.length ? ':' + tags[0] : ''
  return harborHost + '/' + fullName + t
}

async function copyRef(text) {
  try {
    await navigator.clipboard.writeText(text)
    ElMessage.success('已复制：' + text)
  } catch (e) {
    // 剪贴板权限受限时降级
    const inp = document.createElement('textarea')
    inp.value = text
    document.body.appendChild(inp)
    inp.select()
    document.execCommand('copy')
    document.body.removeChild(inp)
    ElMessage.success('已复制：' + text)
  }
}

// 展开行时自动加载制品（无需再点「查看制品」）
function onExpand(row, expandedList) {
  if (expandedList.find(r => r.fullName === row.fullName) && !artifacts[row.fullName]) {
    viewTags(row)
  }
}

async function loadHealthStats() {
  try {
    const h = await api.get('/harbor/health', { silent: true })
    health.value = h
  } catch (e) {
    health.value = { healthy: false }
  }
  try {
    stats.value = await api.get('/harbor/stats', { silent: true })
  } catch (e) {
    stats.value = {}
  }
}

async function loadProjects() {
  const res = await api.get('/harbor/projects', { silent: true })
  projects.value = res.items || []
  if (!activeProject.value && projects.value.length) {
    activeProject.value = projects.value[0].name
  }
}

async function loadRepos() {
  if (!activeProject.value) return
  repoLoading.value = true
  try {
    const res = await api.get('/harbor/repos', { params: { project: activeProject.value } })
    repos.value = res.items || []
  } catch (e) {
    repos.value = []
  } finally {
    repoLoading.value = false
  }
}

async function viewTags(row) {
  tagLoading[row.fullName] = true
  try {
    const res = await api.get('/harbor/tags', { params: { project: activeProject.value, repo: row.fullName } })
    artifacts[row.fullName] = res.items || []
  } catch (e) {
    artifacts[row.fullName] = []
    ElMessage.error((e && e.message) || '制品加载失败，请检查 Harbor 服务状态')
  } finally {
    tagLoading[row.fullName] = false
  }
}

function fillPull(ref) {
  pullForm.value.image = ref
  pullVisible.value = true
}

function openPull() { pullVisible.value = true }

async function doPull() {
  if (!pullForm.value.node || !pullForm.value.image) {
    ElMessage.warning('请选择节点并填写镜像 REF')
    return
  }
  pulling.value = true
  try {
    const res = await api.post('/harbor/pull', pullForm.value)
    ElMessage.success(res.message || '拉取成功')
    pullVisible.value = false
  } catch (e) {
    // 拦截器已提示
  } finally {
    pulling.value = false
  }
}

async function loadAll() {
  loading.value = true
  try {
    await loadHealthStats()
    await loadProjects()
    await loadRepos()
    if (!nodes.value.length) {
      const ov = await api.get('/imageregistry/overview', { silent: true })
      nodes.value = ov.nodes || []
      const local = nodes.value.find(n => n.local)
      pullForm.value.node = local ? local.name : (nodes.value[0]?.name || '')
    }
    lastUpdated.value = now()
  } catch (e) {
    ElMessage.error('Harbor 信息加载失败，请检查 Harbor 服务状态')
  } finally {
    loading.value = false
  }
}

onMounted(loadAll)
</script>
