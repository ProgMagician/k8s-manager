<template>
  <div>
    <div class="page-header">
      <div><h2>Web 终端</h2><div class="subtitle">快速获取集群连接命令与 Pod 登录方式</div></div>
    </div>

    <el-row :gutter="16">
      <el-col :span="12">
        <div class="table-card">
          <h3 style="font-size:15px;margin-bottom:16px">集群 kubectl 配置</h3>
          <el-alert type="info" :closable="false" style="margin-bottom:16px">
            在任意可连通集群 API 的机器上执行以下命令，即可用 kubectl 管理此集群（凭证来自 master 的 admin.conf）。
          </el-alert>
          <div class="yaml-code" style="max-height:none;font-size:12px">{{ kubectlGuide }}</div>
          <el-button size="small" style="margin-top:12px" @click="copy(kubectlGuide)"><el-icon><CopyDocument /></el-icon>&nbsp;复制命令</el-button>
        </div>
      </el-col>
      <el-col :span="12">
        <div class="table-card">
          <h3 style="font-size:15px;margin-bottom:16px">登录指定 Pod</h3>
          <el-form label-width="90px">
            <el-form-item label="命名空间">
              <el-select v-model="ns" filterable style="width:100%">
                <el-option v-for="n in namespaces" :key="n" :label="n" :value="n" />
              </el-select>
            </el-form-item>
            <el-form-item label="Pod">
              <el-select v-model="pod" filterable style="width:100%" @change="updateCmd">
                <el-option v-for="p in pods" :key="p" :label="p" :value="p" />
              </el-select>
            </el-form-item>
            <el-form-item label="容器">
              <el-input v-model="container" placeholder="留空则默认第一个容器" />
            </el-form-item>
          </el-form>
          <div class="yaml-code" style="max-height:none;font-size:12px">{{ execCmd }}</div>
          <el-button size="small" style="margin-top:12px" @click="copy(execCmd)"><el-icon><CopyDocument /></el-icon>&nbsp;复制命令</el-button>
        </div>
      </el-col>
    </el-row>

    <div class="table-card" style="margin-top:16px">
      <h3 style="font-size:15px;margin-bottom:12px">说明</h3>
      <el-alert type="warning" :closable="false">
        <p>内置 Web Shell 需要额外的 node-pty / goose 依赖与 kubeconfig 的 exec 授权。本平台采用更稳妥的方式：生成可直接执行的 kubectl 命令，你在本地终端粘贴即可获得完整交互式 Shell（含终端大小、TTY、快捷键支持）。</p>
        <p style="margin-top:8px">如需真正的浏览器内 Web Terminal，可集成 KubeSphere Web Terminal 或 ttyd，我可以继续扩展。</p>
      </el-alert>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, watch } from 'vue'
import { ElMessage } from 'element-plus'
import api from '../api'

const namespaces = ref([]), ns = ref('default'), pods = ref([]), pod = ref(''), container = ref('')
const kubectlGuide = `mkdir -p ~/.kube
# 从 master 节点复制 admin.conf 到本地：
scp root@192.0.2.10:/etc/kubernetes/admin.conf ~/.kube/config
kubectl get nodes
kubectl get pods -A`
const execCmd = computed(() => `kubectl exec -it -n ${ns.value} ${pod.value || '<pod-name>'} ${container.value ? '-c ' + container.value : ''} -- /bin/sh`)

function copy(text) {
  navigator.clipboard.writeText(text).then(() => ElMessage.success('已复制到剪贴板')).catch(() => ElMessage.warning('复制失败'))
}
function updateCmd() {}
async function loadPods() {
  try {
    const res = await api.get(`/resources/pods?namespace=${ns.value}`)
    pods.value = (res.items || []).map(p => p._name)
    if (!pods.value.includes(pod.value)) pod.value = pods.value[0] || ''
  } catch (e) {}
}
onMounted(async () => {
  try { namespaces.value = (await api.get('/namespaces')).items || [] } catch (e) {}
  loadPods()
})
watch(ns, loadPods)
</script>
