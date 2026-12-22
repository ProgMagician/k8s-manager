<template>
  <div>
    <div class="page-header">
      <div><h2>创建服务</h2><div class="subtitle">通过表单快速创建工作负载与 Service，自动生成 K8s YAML</div></div>
    </div>

    <el-row :gutter="16">
      <el-col :span="16">
        <div class="table-card">
          <el-steps :active="active" finish-status="success" style="margin-bottom:24px">
            <el-step title="基本信息" /><el-step title="容器配置" /><el-step title="服务设置" /><el-step title="确认创建" />
          </el-steps>

          <!-- Step 1 -->
          <div v-show="active===0">
            <el-form :model="form" label-width="120px">
              <el-form-item label="创建类型">
                <el-radio-group v-model="form.workloadType">
                  <el-radio-button value="Deployment">Deployment</el-radio-button>
                  <el-radio-button value="StatefulSet">StatefulSet</el-radio-button>
                  <el-radio-button value="DaemonSet">DaemonSet</el-radio-button>
                </el-radio-group>
              </el-form-item>
              <el-form-item label="名称" required>
                <el-input v-model="form.name" placeholder="如 my-nginx" style="width:320px" />
              </el-form-item>
              <el-form-item label="命名空间">
                <el-select v-model="form.namespace" style="width:320px" filterable allow-create>
                  <el-option v-for="ns in namespaces" :key="ns" :label="ns" :value="ns" />
                </el-select>
              </el-form-item>
              <el-form-item label="副本数" v-if="form.workloadType!=='DaemonSet'">
                <el-input-number v-model="form.replicas" :min="0" :max="100" />
              </el-form-item>
              <el-form-item label="标签">
                <div v-for="(v,k) in form.labels" :key="k" style="display:flex;gap:8px;margin-bottom:8px">
                  <el-input v-model="form.labels[k]" :prefix-icon="''" style="width:160px" :placeholder="k" disabled />
                  <el-input v-model="form.labels[k]" style="width:200px" placeholder="值" />
                  <el-button @click="delete form.labels[k]"><el-icon><Delete /></el-icon></el-button>
                </div>
                <div style="display:flex;gap:8px">
                  <el-input v-model="newLabelKey" placeholder="键" style="width:160px" />
                  <el-input v-model="newLabelValue" placeholder="值" style="width:200px" />
                  <el-button @click="addLabel"><el-icon><Plus /></el-icon></el-button>
                </div>
              </el-form-item>
            </el-form>
          </div>

          <!-- Step 2 -->
          <div v-show="active===1">
            <el-form :model="form" label-width="120px">
              <el-form-item label="容器名称">
                <el-input v-model="form.containerName" style="width:320px" />
              </el-form-item>
              <el-form-item label="容器镜像" required>
                <el-input v-model="form.image" placeholder="如 nginx:1.25 或 registry.example.com/app:v1" style="width:400px" />
              </el-form-item>
              <el-form-item label="镜像拉取策略">
                <el-select v-model="form.imagePullPolicy" style="width:200px">
                  <el-option label="IfNotPresent（推荐）" value="IfNotPresent" />
                  <el-option label="Always" value="Always" />
                  <el-option label="Never" value="Never" />
                </el-select>
              </el-form-item>
              <el-form-item label="容器端口">
                <div v-for="(p,i) in form.ports" :key="i" style="display:flex;gap:8px;margin-bottom:8px">
                  <el-input-number v-model="p.port" :min="1" :max="65535" placeholder="容器端口" style="width:160px" />
                  <el-input v-model="p.protocol" placeholder="协议 TCP/UDP" style="width:140px" disabled />
                  <el-button @click="form.ports.splice(i,1)"><el-icon><Delete /></el-icon></el-button>
                </div>
                <el-button size="small" @click="form.ports.push({port:80,protocol:'TCP'})"><el-icon><Plus /></el-icon>&nbsp;添加端口</el-button>
              </el-form-item>
              <el-form-item label="环境变量">
                <div v-for="(e,i) in form.env" :key="i" style="display:flex;gap:8px;margin-bottom:8px">
                  <el-input v-model="e.key" placeholder="名称" style="width:180px" />
                  <el-input v-model="e.value" placeholder="值" style="width:240px" />
                  <el-button @click="form.env.splice(i,1)"><el-icon><Delete /></el-icon></el-button>
                </div>
                <el-button size="small" @click="form.env.push({key:'',value:''})"><el-icon><Plus /></el-icon>&nbsp;添加环境变量</el-button>
              </el-form-item>
              <el-form-item label="CPU 请求">
                <el-input v-model="form.cpuRequest" placeholder="如 100m" style="width:160px" />
              </el-form-item>
              <el-form-item label="内存请求">
                <el-input v-model="form.memRequest" placeholder="如 128Mi" style="width:160px" />
              </el-form-item>
            </el-form>
          </div>

          <!-- Step 3 -->
          <div v-show="active===2">
            <el-form label-width="120px">
              <el-form-item label="创建 Service">
                <el-switch v-model="form.createService" />
              </el-form-item>
              <template v-if="form.createService">
                <el-form-item label="Service 类型">
                  <el-select v-model="form.serviceType" style="width:220px">
                    <el-option label="ClusterIP（集群内）" value="ClusterIP" />
                    <el-option label="NodePort（节点端口）" value="NodePort" />
                    <el-option label="LoadBalancer" value="LoadBalancer" />
                  </el-select>
                </el-form-item>
                <el-form-item label="Service 端口">
                  <el-input-number v-model="form.servicePort" :min="1" :max="65535" />
                </el-form-item>
                <el-form-item label="目标端口">
                  <el-input-number v-model="form.targetPort" :min="1" :max="65535" />
                </el-form-item>
              </template>
            </el-form>
          </div>

          <!-- Step 4 -->
          <div v-show="active===3">
            <el-alert type="info" :closable="false" style="margin-bottom:12px">
              以下是将提交到集群的 YAML，确认无误后点击「创建」。
            </el-alert>
            <div class="yaml-code" style="max-height:50vh">{{ generatedYaml }}</div>
          </div>

          <div style="margin-top:24px;text-align:right">
            <el-button v-if="active>0" @click="active--">上一步</el-button>
            <el-button v-if="active<3" type="primary" @click="nextStep">下一步</el-button>
            <el-button v-else type="success" :loading="submitting" @click="submit">创建</el-button>
          </div>
        </div>
      </el-col>
      <el-col :span="8">
        <div class="table-card">
          <h3 style="font-size:15px;margin-bottom:12px">快捷模板</h3>
          <div v-for="tpl in templates" :key="tpl.name" style="margin-bottom:10px">
            <el-button text style="width:100%;text-align:left;justify-content:flex-start" @click="applyTemplate(tpl)">
              <el-icon><Box /></el-icon>&nbsp;{{ tpl.name }}
              <div style="font-size:11px;color:#909399;margin-left:8px">{{ tpl.image }}</div>
            </el-button>
          </div>
        </div>
      </el-col>
    </el-row>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import api from '../api'

const router = useRouter()
const active = ref(0)
const submitting = ref(false)
const namespaces = ref(['default'])
const newLabelKey = ref(''), newLabelValue = ref('')

const form = ref({
  workloadType: 'Deployment', name: '', namespace: 'default', replicas: 1,
  labels: { app: '' }, containerName: 'main', image: '', imagePullPolicy: 'IfNotPresent',
  ports: [{ port: 80, protocol: 'TCP' }], env: [], cpuRequest: '', memRequest: '',
  createService: true, serviceType: 'ClusterIP', servicePort: 80, targetPort: 80
})

const templates = [
  { name: 'Nginx Web', image: 'nginx:1.25', ports: [80], cpu: '100m', mem: '128Mi' },
  { name: 'Redis 缓存', image: 'redis:7-alpine', ports: [6379], cpu: '100m', mem: '256Mi' },
  { name: 'BusyBox 测试', image: 'busybox:latest', ports: [], cpu: '50m', mem: '64Mi' },
  { name: 'Nginx 1.16（离线可用）', image: 'nginx:1.16.0', ports: [80], cpu: '100m', mem: '128Mi' }
]
function applyTemplate(tpl) {
  form.value.image = tpl.image
  form.value.ports = tpl.ports.map(p => ({ port: p, protocol: 'TCP' }))
  form.value.cpuRequest = tpl.cpu
  form.value.memRequest = tpl.mem
  if (!form.value.name) form.value.name = tpl.name.split(' ')[0].toLowerCase()
  form.value.targetPort = tpl.ports[0] || 80
  form.value.servicePort = tpl.ports[0] || 80
  ElMessage.success('已应用模板：' + tpl.name)
}
function addLabel() {
  if (newLabelKey.value && newLabelValue.value) {
    form.value.labels[newLabelKey.value] = newLabelValue.value
    newLabelKey.value = ''; newLabelValue.value = ''
  }
}
function nextStep() {
  if (active.value === 0) {
    if (!form.value.name) { ElMessage.warning('请输入名称'); return }
    const appLabel = form.value.labels.app || form.value.name
    form.value.labels.app = appLabel
  }
  if (active.value === 1 && !form.value.image) { ElMessage.warning('请输入容器镜像'); return }
  active.value++
}

const generatedYaml = computed(() => {
  const f = form.value
  const labels = { ...f.labels, app: f.labels.app || f.name }
  const containers = [{
    name: f.containerName, image: f.image, imagePullPolicy: f.imagePullPolicy,
    ports: f.ports.filter(p => p.port).map(p => ({ containerPort: Number(p.port), protocol: p.protocol })),
    env: f.env.filter(e => e.key).map(e => ({ name: e.key, value: e.value })),
    resources: {}
  }]
  if (f.cpuRequest || f.memRequest) {
    containers[0].resources.requests = {}
    if (f.cpuRequest) containers[0].resources.requests.cpu = f.cpuRequest
    if (f.memRequest) containers[0].resources.requests.memory = f.memRequest
  }
  if (!containers[0].ports.length) delete containers[0].ports
  if (!containers[0].env.length) delete containers[0].env
  if (!Object.keys(containers[0].resources).length) delete containers[0].resources

  let yaml = `apiVersion: apps/v1
kind: ${f.workloadType}
metadata:
  name: ${f.name}
  namespace: ${f.namespace}
  labels:
    app: ${labels.app}
spec:
  replicas: ${f.replicas}
  selector:
    matchLabels:
      app: ${labels.app}
  template:
    metadata:
      labels:
        app: ${labels.app}
    spec:
      containers:
${yamlArr(containers, 6)}
`
  if (f.createService) {
    yaml += `---
apiVersion: v1
kind: Service
metadata:
  name: ${f.name}-svc
  namespace: ${f.namespace}
spec:
  type: ${f.serviceType}
  selector:
    app: ${labels.app}
  ports:
  - port: ${f.servicePort}
    targetPort: ${f.targetPort}
    protocol: TCP
`
  }
  return yaml
})

// 简易对象数组 -> YAML 字符串（处理本表单有限结构）
function yamlArr(arr, indent) {
  const sp = ' '.repeat(indent)
  return arr.map(item => {
    let s = sp + '- name: ' + item.name + '\n'
    s += ' '.repeat(indent + 2) + 'image: ' + item.image + '\n'
    s += ' '.repeat(indent + 2) + 'imagePullPolicy: ' + item.imagePullPolicy + '\n'
    if (item.ports) {
      s += ' '.repeat(indent + 2) + 'ports:\n'
      item.ports.forEach(p => {
        s += ' '.repeat(indent + 4) + '- containerPort: ' + p.port + '\n'
        s += ' '.repeat(indent + 6) + 'protocol: ' + p.protocol + '\n'
      })
    }
    if (item.env) {
      s += ' '.repeat(indent + 2) + 'env:\n'
      item.env.forEach(e => {
        s += ' '.repeat(indent + 4) + '- name: ' + e.key + '\n'
        s += ' '.repeat(indent + 6) + 'value: "' + String(e.value).replace(/"/g, '\\"') + '"\n'
      })
    }
    if (item.resources) {
      s += ' '.repeat(indent + 2) + 'resources:\n'
      s += ' '.repeat(indent + 4) + 'requests:\n'
      Object.entries(item.resources.requests).forEach(([k, v]) => {
        s += ' '.repeat(indent + 6) + k + ': ' + v + '\n'
      })
    }
    return s.replace(/\n$/, '')
  }).join('\n')
}

async function submit() {
  submitting.value = true
  try {
    // 后端支持接收含 --- 的多文档 YAML；逐个文档提交
    const docs = generatedYaml.value.split(/\n---\n/).filter(d => d.trim())
    for (const doc of docs) {
      await api.post('/resources', doc, { headers: { 'Content-Type': 'text/plain' } })
    }
    ElMessage.success('创建成功！')
    router.push('/resource/' + (form.value.workloadType === 'Deployment' ? 'deployments' : form.value.workloadType.toLowerCase() + 's'))
  } catch (e) {} finally { submitting.value = false }
}

onMounted(async () => {
  try { namespaces.value = (await api.get('/namespaces')).items || [] } catch (e) {}
})
</script>
