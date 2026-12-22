<template>
  <div>
    <div class="page-header">
      <div>
        <h2>镜像仓库</h2>
        <div class="subtitle">
          当前模式：Harbor 集中仓库 + 节点本地缓存兜底 · 集群镜像统一从 Harbor 拉取
          <span v-if="lastUpdated" style="color:#409eff;font-weight:500"> · 最后更新 {{ lastUpdated }}</span>
        </div>
      </div>
      <div style="display:flex;gap:8px">
        <el-button :loading="loading" @click="loadAll"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
        <el-button type="primary" @click="openPull">拉取镜像</el-button>
        <el-button type="success" @click="openCommands">生成分发命令</el-button>
      </div>
    </div>

    <!-- 方案说明：说清楚现状，避免误以为平台会自动从仓库拉镜像 -->
    <div class="table-card">
      <el-alert type="success" :closable="false" show-icon
        title="Harbor 已部署在 k8s-master01:18002 并接管集群镜像分发。本页用于查看各节点 containerd 本地缓存镜像、按需拉取与生成分发命令；Harbor 的分类项目与制品管理请前往「Harbor 仓库」页。" />
      <el-descriptions :column="2" border size="small" style="margin-top:12px">
        <el-descriptions-item label="公共镜像">{{ ov.mode?.public || '—' }}</el-descriptions-item>
        <el-descriptions-item label="自建镜像">{{ ov.mode?.private || '—' }}</el-descriptions-item>
        <el-descriptions-item label="拉取策略">全部工作负载已统一为 <b>imagePullPolicy: IfNotPresent</b>，镜像引用指向 Harbor；各节点本地已预拉取缓存，Harbor 短暂不可用不影响存量 Pod 重启。</el-descriptions-item>
        <el-descriptions-item label="镜像加速">
          <span v-if="ov.mirrors?.length">{{ ov.mirrors.map(m => m.registry).join('、') }} 已配置 mirror</span>
          <span v-else>未读取到 mirror 配置</span>
        </el-descriptions-item>
      </el-descriptions>
      <div style="margin-top:10px">
        <div v-for="(r, i) in (ov.mode?.risks || [])" :key="i" style="font-size:13px;color:#606266;margin:4px 0">
          <el-tag size="small" type="danger" effect="plain" style="margin-right:6px">风险 {{ i + 1 }}</el-tag>{{ r }}
        </div>
      </div>
    </div>

    <!-- 统计 -->
    <el-row :gutter="16" style="margin:16px 0">
      <el-col :span="6"><div class="stat-box"><div class="stat-label">本机镜像（含 tag）</div><div class="stat-value">{{ ov.stats?.totalImages ?? '-' }}</div></div></el-col>
      <el-col :span="6"><div class="stat-box"><div class="stat-label">本地自建 / 简写</div><div class="stat-value">{{ ov.stats?.localImages ?? '-' }}</div></div></el-col>
      <el-col :span="6"><div class="stat-box"><div class="stat-label">带仓库域名</div><div class="stat-value">{{ ov.stats?.registryImages ?? '-' }}</div></div></el-col>
      <el-col :span="6"><div class="stat-box"><div class="stat-label">本机镜像占用</div><div class="stat-value">{{ ov.stats?.totalSize || '-' }}</div></div></el-col>
    </el-row>

    <!-- 镜像清单 -->
    <div class="table-card">
      <div style="display:flex;align-items:center;gap:10px;margin-bottom:12px;flex-wrap:wrap">
        <h3 style="margin:0">节点镜像清单</h3>
        <el-select v-model="selectedNode" size="small" style="width:190px" @change="loadImages">
          <el-option v-for="n in (ov.nodes || [])" :key="n.name" :label="n.name + (n.local ? '（本机）' : '')" :value="n.name" />
        </el-select>
        <el-input v-model="keyword" size="small" clearable placeholder="搜索镜像名" style="width:240px" />
        <el-tag v-if="imgError" type="danger" size="small">{{ imgError }}</el-tag>
      </div>
      <el-table :data="filteredImages" stripe size="small" v-loading="imgLoading">
        <el-table-column prop="tag" label="镜像 REF" min-width="330" show-overflow-tooltip>
          <template #default="{row}"><span style="font-family:monospace">{{ row.tag }}</span></template>
        </el-table-column>
        <el-table-column label="来源" width="130">
          <template #default="{row}">
            <el-tag size="small" :type="row.source === 'local' ? 'warning' : row.source === 'none' ? 'info' : 'success'" effect="plain">
              {{ row.source === 'local' ? '本地自建/简写' : row.source === 'none' ? '悬空镜像' : '仓库镜像' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="size" label="大小" width="110" />
        <el-table-column prop="id" label="IMAGE ID" width="100">
          <template #default="{row}"><span style="font-family:monospace;color:#909399">{{ row.id?.slice(0, 19) }}</span></template>
        </el-table-column>
        <el-table-column label="操作" width="120" fixed="right">
          <template #default="{row}">
            <el-button v-if="row.tag !== '<none>'" link type="primary" size="small" @click="fillPull(row.tag)">拉取</el-button>
            <el-button v-if="row.tag !== '<none>'" link type="success" size="small" @click="showCommands(row.tag)">分发命令</el-button>
          </template>
        </el-table-column>
      </el-table>
      <div style="margin-top:8px;font-size:12px;color:#909399">共 {{ images.length }} 条镜像记录（已过滤 digest 重复项）</div>
    </div>

    <!-- registry mirror 配置 -->
    <div class="table-card" style="margin-top:16px">
      <h3>containerd 镜像加速配置（registry.mirrors）</h3>
      <el-table :data="ov.mirrors || []" stripe size="small">
        <el-table-column prop="registry" label="原始仓库" width="220" />
        <el-table-column label="加速端点" min-width="400">
          <template #default="{row}"><span style="font-family:monospace">{{ (row.endpoints || []).join(' , ') }}</span></template>
        </el-table-column>
      </el-table>
      <div style="margin-top:8px;font-size:12px;color:#909399">该配置来自节点 /etc/containerd/config.toml，只对走 CRI 的拉取生效；ctr 命令需显式 --hosts-dir 才会使用。</div>
    </div>

    <!-- 接入 Harbor 指引 -->
    <div class="table-card" style="margin-top:16px">
      <el-collapse>
        <el-collapse-item title="如何接入 Harbor（当前未部署，以下是方向性步骤，需评估资源后执行）" name="harbor">
          <ol style="font-size:13px;color:#606266;line-height:1.9;padding-left:20px">
            <li>评估资源：Harbor 至少需 4C/8G 与独立存储；当前 4 台节点均 4G 内存、可用内存紧张，<b>不建议直接在本集群内部署</b>，可考虑宿主机独立虚拟机或外部仓库。</li>
            <li>部署后在 containerd config.toml 的 <code>registry.configs."harbor.example.com".auth</code> 配置账号，或在 <code>crictl</code> 使用镜像拉取 Secret。</li>
            <li>改造构建流水线：docker build → docker tag 为 <code>harbor.example.com/library/xxx:vN</code> → docker push；各节点不再手工 scp tar。</li>
            <li>将自建工作负载的 <code>imagePullPolicy</code> 从 Never 改为 IfNotPresent，并创建对应 imagePullSecrets。</li>
            <li>灰度验证：先在单个非关键负载上验证拉取成功，再逐批切换；保留旧镜像一段时间便于回滚。</li>
          </ol>
        </el-collapse-item>
      </el-collapse>
    </div>

    <!-- 拉取镜像弹窗 -->
    <el-dialog v-model="pullVisible" title="在节点拉取镜像" width="560px">
      <el-form label-width="100px" size="small">
        <el-form-item label="目标节点">
          <el-select v-model="pullForm.node" style="width:100%">
            <el-option v-for="n in (ov.nodes || [])" :key="n.name" :label="n.name + '（' + n.internalIP + '）'" :value="n.name" />
          </el-select>
        </el-form-item>
        <el-form-item label="镜像 REF">
          <el-input v-model="pullForm.image" placeholder="例如：nginx:1.16.0 或 harbor.example.com/library/nginx:v1" />
        </el-form-item>
        <el-form-item label="说明">
          <div style="font-size:12px;color:#909399;line-height:1.6">
            通过 crictl pull 拉取，走 containerd registry mirror；私有仓库需先在节点配置认证。超时上限 4 分钟。拉取只把镜像放到节点本地，不会自动修改工作负载。
          </div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="pullVisible = false">取消</el-button>
        <el-button type="primary" :loading="pulling" @click="doPull">开始拉取</el-button>
      </template>
    </el-dialog>

    <!-- 分发命令弹窗 -->
    <el-dialog v-model="cmdVisible" title="镜像分发命令（仅生成，不会自动执行）" width="760px">
      <el-alert type="info" :closable="false" show-icon title="以下命令请在 master01 上人工核对后执行；平台不代替你构建或推送镜像。" style="margin-bottom:10px" />
      <pre class="code-block">{{ commands }}</pre>
      <template #footer>
        <el-button @click="cmdVisible = false">关闭</el-button>
        <el-button type="primary" @click="copyCommands">复制命令</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import { ElMessage } from 'element-plus'
import api from '../api'

const ov = ref({})
const images = ref([])
const selectedNode = ref('')
const keyword = ref('')
const loading = ref(false)
const imgLoading = ref(false)
const imgError = ref('')
const lastUpdated = ref('')

const pullVisible = ref(false)
const pulling = ref(false)
const pullForm = ref({ node: '', image: '' })

const cmdVisible = ref(false)
const commands = ref('')
const cmdImage = ref('')

const filteredImages = computed(() => {
  const k = keyword.value.trim().toLowerCase()
  if (!k) return images.value
  return images.value.filter(i => (i.tag || '').toLowerCase().includes(k))
})

function now() { return new Date().toLocaleTimeString('zh-CN', { hour12: false }) }

async function loadOverview() {
  const res = await api.get('/imageregistry/overview')
  ov.value = res
  if (!selectedNode.value && res.nodes?.length) {
    const local = res.nodes.find(n => n.local)
    selectedNode.value = local ? local.name : res.nodes[0].name
  }
  if (!pullForm.value.node && res.nodes?.length) {
    const local = res.nodes.find(n => n.local)
    pullForm.value.node = local ? local.name : res.nodes[0].name
  }
}

async function loadImages() {
  if (!selectedNode.value) return
  imgLoading.value = true
  imgError.value = ''
  try {
    const res = await api.get('/imageregistry/images', { params: { node: selectedNode.value } })
    images.value = res.items || []
  } catch (e) {
    images.value = []
    imgError.value = '读取失败，请检查节点 SSH 连通性'
  } finally {
    imgLoading.value = false
  }
}

async function loadAll() {
  loading.value = true
  try {
    await loadOverview()
    await loadImages()
    lastUpdated.value = now()
  } catch (e) {
    ElMessage.error('镜像信息加载失败')
  } finally {
    loading.value = false
  }
}

function fillPull(tag) {
  pullForm.value.image = tag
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
    const res = await api.post('/imageregistry/pull', pullForm.value)
    ElMessage.success(res.message || '拉取成功')
    pullVisible.value = false
    await loadImages()
  } catch (e) {
    // api.js 拦截器已弹出具体错误，这里保留弹窗让用户修改后重试
  } finally {
    pulling.value = false
  }
}

async function showCommands(image) {
  cmdImage.value = image || pullForm.value.image || ''
  if (!cmdImage.value) {
    ElMessage.warning('请先填写镜像 REF')
    return
  }
  try {
    const res = await api.post('/imageregistry/commands', { image: cmdImage.value })
    commands.value = res.commands
    cmdVisible.value = true
  } catch (e) {}
}

function openCommands() { showCommands('') }

async function copyCommands() {
  try {
    await navigator.clipboard.writeText(commands.value)
    ElMessage.success('命令已复制')
  } catch (e) {
    ElMessage.warning('浏览器不支持自动复制，请手工选中复制')
  }
}

onMounted(loadAll)
</script>

<style scoped>
.stat-box {
  background: #fff;
  border: 1px solid #ebeef5;
  border-radius: 8px;
  padding: 16px;
}
.stat-label { font-size: 13px; color: #909399; }
.stat-value { font-size: 26px; font-weight: 600; color: #303133; margin-top: 6px; }
</style>
