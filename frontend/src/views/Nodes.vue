<template>
  <div>
    <div class="page-header">
      <div>
        <h2>节点管理</h2>
        <div class="subtitle">
          集群节点状态与资源使用 · 共 {{ nodes.length }} 个节点
          <span v-if="lastUpdated" style="color:#409eff;font-weight:500"> · 最后更新 {{ lastUpdated }}</span>
          <span v-if="loadError" style="color:#f56c6c;font-weight:500"> · {{ loadError }}</span>
        </div>
      </div>
      <div style="display:flex;align-items:center;gap:10px">
        <el-switch v-model="autoRefresh" active-text="自动刷新" inline-prompt size="small" @change="onAutoRefreshChange" />
        <el-button @click="load" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
      </div>
    </div>
    <div class="table-card">
      <el-table :data="nodes" stripe style="width:100%" v-loading="loading" size="small">
        <el-table-column prop="name" label="节点名称" min-width="150">
          <template #default="{row}"><span class="status-dot" :class="row.status==='Ready'?'status-ready':'status-failed'"></span><b>{{ row.name }}</b></template>
        </el-table-column>
        <el-table-column prop="status" label="状态" width="90">
          <template #default="{row}"><el-tag size="small" :type="row.status==='Ready'?'success':'danger'">{{ row.status }}</el-tag></template>
        </el-table-column>
        <el-table-column prop="roles" label="角色" width="120">
          <template #default="{row}"><el-tag size="small" effect="plain">{{ row.roles }}</el-tag></template>
        </el-table-column>
        <el-table-column prop="internalIP" label="内部 IP" width="130" />
        <el-table-column prop="pods" label="Pod 数" width="80" align="center" />
        <el-table-column label="CPU 使用" min-width="180">
          <template #default="{row}">
            <div class="usage-cell">
              <span>{{ row.cpuUsedStr }} / {{ row.cpuCapStr }} cores</span>
              <span class="usage-pct" :style="{ color: pctColor(row.cpuPercent) }">{{ row.cpuPercent }}%</span>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="内存使用" min-width="180">
          <template #default="{row}">
            <div class="usage-cell">
              <span>{{ row.memUsedStr }} / {{ row.memCapStr }}</span>
              <span class="usage-pct" :style="{ color: pctColor(row.memPercent) }">{{ row.memPercent }}%</span>
            </div>
          </template>
        </el-table-column>
        <!-- 磁盘使用率：node-exporter 的根分区（/），Prometheus 无数据时显示无数据 -->
        <el-table-column label="磁盘使用 (/)" min-width="180">
          <template #default="{row}">
            <div v-if="row.diskCapStr && row.diskCapStr !== '-'" class="usage-cell">
              <span>{{ row.diskUsedStr }} / {{ row.diskCapStr }}</span>
              <span class="usage-pct" :style="{ color: pctColor(row.diskPercent) }">{{ row.diskPercent }}%</span>
            </div>
            <span v-else class="usage-cell muted">无数据</span>
          </template>
        </el-table-column>
        <el-table-column prop="age" label="运行时间" width="100" />
        <el-table-column label="操作" width="230" fixed="right">
          <template #default="{row}">
            <!-- flex + align-items:center：详情(按钮)与维护(下拉)基线不同，
                 用 flex 强制垂直居中对齐 -->
            <div style="display:flex;align-items:center">
              <el-button link type="primary" size="small" @click="showInfo(row)">详情</el-button>
              <!-- trigger=click：点击才弹出，避免鼠标划过时误弹；
                   placement=bottom-end：菜单右边缘与「维护」按钮右边缘对齐 -->
              <el-dropdown trigger="click" placement="bottom-end" @command="cmd => handleAction(row, cmd)">
                <el-button link type="warning" size="small">维护 <el-icon><ArrowDown /></el-icon></el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item command="cordon">标记为不可调度</el-dropdown-item>
                    <el-dropdown-item command="uncordon">恢复调度</el-dropdown-item>
                    <el-dropdown-item command="ignore-alerts" divided>
                      {{ row.alertsIgnored ? '取消忽略告警' : '忽略该节点告警' }}
                    </el-dropdown-item>
                    <el-dropdown-item command="poweron" divided>开机节点</el-dropdown-item>
                    <el-dropdown-item command="reboot">重启节点</el-dropdown-item>
                    <el-dropdown-item command="shutdown">关机节点</el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
              <!-- 已忽略标记：提示该节点告警当前被静默 -->
              <el-tag v-if="row.alertsIgnored" size="small" type="info" effect="plain" style="margin-left:6px">已忽略</el-tag>
            </div>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-dialog v-model="infoVisible" :title="'节点详情 - ' + info.name" width="600px">
      <el-descriptions :column="1" border size="small">
        <el-descriptions-item label="节点名称">{{ info.name }}</el-descriptions-item>
        <el-descriptions-item label="状态">{{ info.status }}</el-descriptions-item>
        <el-descriptions-item label="角色">{{ info.roles }}</el-descriptions-item>
        <el-descriptions-item label="内部 IP">{{ info.internalIP }}</el-descriptions-item>
        <el-descriptions-item label="Kubelet 版本">{{ info.version }}</el-descriptions-item>
        <el-descriptions-item label="操作系统">{{ info.os }}</el-descriptions-item>
        <el-descriptions-item label="内核版本">{{ info.kernel }}</el-descriptions-item>
        <el-descriptions-item label="容器运行时">{{ info.runtime }}</el-descriptions-item>
        <el-descriptions-item label="Pod 数量">{{ info.pods }}</el-descriptions-item>
        <el-descriptions-item label="CPU 容量">{{ info.cpuCapStr }} cores</el-descriptions-item>
        <el-descriptions-item label="内存容量">{{ info.memCapStr }}</el-descriptions-item>
        <el-descriptions-item label="磁盘根分区容量">{{ info.diskCapStr && info.diskCapStr !== '-' ? info.diskCapStr : '无数据' }}</el-descriptions-item>
        <el-descriptions-item label="磁盘已用 / 可用">{{ info.diskCapStr && info.diskCapStr !== '-' ? info.diskUsedStr + ' / ' + info.diskFreeStr : '无数据' }}</el-descriptions-item>
        <el-descriptions-item label="磁盘使用率">{{ info.diskCapStr && info.diskCapStr !== '-' ? info.diskPercent + '%' : '无数据' }}</el-descriptions-item>
      </el-descriptions>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, onMounted, onUnmounted } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import api from '../api'

const nodes = ref([]), loading = ref(false), infoVisible = ref(false), info = ref({})
const autoRefresh = ref(true)      // 自动刷新开关，默认开启
const lastUpdated = ref('')        // 最近刷新时间
const loadError = ref('')          // 加载失败提示（不再静默吞异常）
let refreshTimer = null
const REFRESH_MS = 30000           // 每 30 秒自动刷新，接口抖动后可自恢复

function pctColor(v) { return v < 50 ? '#67c23a' : v < 80 ? '#e6a23c' : '#f56c6c' }
async function load() {
  loading.value = true
  try {
    nodes.value = (await api.get('/nodes')).items || []
    // 拉取各节点告警忽略状态，合并到行数据里供「已忽略」标记和菜单文案使用
    const st = (await api.get('/nodes-ignore-status')).items || {}
    nodes.value.forEach(n => { n.alertsIgnored = !!st[n.name] })
    loadError.value = ''           // 成功则清除错误提示
    lastUpdated.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  } catch (e) {
    // 不再静默吞异常：保留上一次数据，明确告知用户加载失败原因
    loadError.value = '加载失败，正在重试（' + (e?.response?.data?.error || e?.message || '网络异常') + '）'
  } finally { loading.value = false }
}

function startTimer() { stopTimer(); refreshTimer = setInterval(load, REFRESH_MS) }
function stopTimer() { if (refreshTimer) { clearInterval(refreshTimer); refreshTimer = null } }
function onAutoRefreshChange(val) { val ? startTimer() : stopTimer() }
function showInfo(row) { info.value = row; infoVisible.value = true }

// 每个维护动作对应的确认文案；关机/重启是危险操作，用 error 级别强提示
const actionText = {
  cordon: '标记为不可调度（新 Pod 不再调度到该节点）',
  uncordon: '恢复调度',
  'ignore-alerts': '忽略该节点产生的所有告警（节点恢复 Ready 后自动解除）',
  'unignore-alerts': '取消忽略，恢复该节点的告警推送',
  poweron: '开机节点（通过宿主机 VMware 唤醒已关机的虚拟机，启动后节点会自动重新加入集群）',
  reboot: '重启节点（节点上所有 Pod 将中断并漂移）',
  shutdown: '关机节点（节点将停止服务，Pod 全部不可用）'
}
async function handleAction(row, cmd) {
  const danger = cmd === 'shutdown' || cmd === 'reboot'
  try {
    await ElMessageBox.confirm(
      `确认对节点 ${row.name}（${row.internalIP}）执行「${actionText[cmd] || cmd}」？`,
      danger ? '危险操作' : '提示',
      { type: danger ? 'error' : 'warning', confirmButtonText: danger ? '确认执行' : '确定' }
    )
    // 开机走宿主机代理接口（guest 已断电无法 SSH），其余走原有节点操作
    if (cmd === 'poweron') {
      const res = await api.post('/vm/power', { vm: row.name, action: 'on' })
      ElMessage.success(res.message || `已向宿主机下发开机指令，${row.name} 将开始启动`)
    } else {
      await api.post(`/nodes/${row.name}/${cmd}`)
      ElMessage.success('操作成功')
    }
    load()
  } catch (e) {
    // api.js 拦截器已弹错误提示，这里只避免未捕获异常
  }
}
onMounted(() => { load(); if (autoRefresh.value) startTimer() })
onUnmounted(stopTimer)  // 离开页面清理定时器，避免内存泄漏
</script>

<style scoped>
/* 资源列改为单行：用量文字 + 彩色百分比徽标，去掉原来的第二行进度条，
   表格行高更紧凑；百分比颜色沿用 pctColor（绿/橙/红）。 */
.usage-cell {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  line-height: 20px;
  white-space: nowrap;
}
.usage-pct {
  font-weight: 600;
  padding: 0 5px;
  border-radius: 8px;
  background: rgba(0, 0, 0, 0.04);
}
.usage-cell.muted {
  color: #909399;
}
</style>
