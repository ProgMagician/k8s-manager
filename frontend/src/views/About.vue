<template>
  <div>
    <div class="page-header"><div><h2>系统信息</h2><div class="subtitle">平台与集群信息</div></div></div>
    <el-row :gutter="16">
      <el-col :span="12">
        <div class="table-card">
          <h3 style="font-size:15px;margin-bottom:16px">集群信息</h3>
          <el-descriptions :column="1" border size="small">
            <el-descriptions-item label="Kubernetes 版本">{{ info.version }}</el-descriptions-item>
            <el-descriptions-item label="节点数">{{ info.nodes }}（{{ info.readyNodes }} Ready）</el-descriptions-item>
            <el-descriptions-item label="Pod 数">{{ info.pods }}</el-descriptions-item>
            <el-descriptions-item label="命名空间数">{{ info.namespaces }}</el-descriptions-item>
            <el-descriptions-item label="CPU 容量">{{ info.cpuCapacityStr }}</el-descriptions-item>
            <el-descriptions-item label="内存容量">{{ info.memCapacityStr }}</el-descriptions-item>
            <el-descriptions-item label="指标来源">{{ info.metricsMode === 'metrics-server' ? 'Metrics Server（真实用量）' : '资源请求估算' }}</el-descriptions-item>
          </el-descriptions>
        </div>
      </el-col>
      <el-col :span="12">
        <div class="table-card">
          <h3 style="font-size:15px;margin-bottom:16px">平台信息</h3>
          <el-descriptions :column="1" border size="small">
            <el-descriptions-item label="平台名称">K8S 集群管理平台</el-descriptions-item>
            <el-descriptions-item label="版本">v1.0.0</el-descriptions-item>
            <el-descriptions-item label="后端">Go 1.22 + Gin + client-go v0.27</el-descriptions-item>
            <el-descriptions-item label="前端">Vue 3 + Vite + Element Plus + ECharts</el-descriptions-item>
            <el-descriptions-item label="认证方式">JWT（8 小时有效期）</el-descriptions-item>
            <el-descriptions-item label="支持资源">Deployment / StatefulSet / DaemonSet / ReplicaSet / Pod / Job / CronJob / Service / Ingress / ConfigMap / Secret / Namespace / PV / PVC / StorageClass / Event</el-descriptions-item>
          </el-descriptions>
          <el-alert type="warning" :closable="false" style="margin-top:16px">
            安全提示：生产环境请通过 ADMIN_USER / ADMIN_PASSWORD / JWT_SECRET 环境变量修改默认凭据，并限制平台网络访问范围。
          </el-alert>
        </div>
      </el-col>
    </el-row>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import api from '../api'
const info = ref({ version: '-', nodes: '-', readyNodes: '-', pods: '-', namespaces: '-', cpuCapacityStr: '-', memCapacityStr: '-', metricsMode: '' })
onMounted(async () => { try { info.value = await api.get('/overview') } catch (e) {} })
</script>
