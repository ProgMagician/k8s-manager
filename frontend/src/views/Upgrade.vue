<template>
  <div>
    <div class="page-header">
      <div>
        <h2>集群升级助手</h2>
        <div class="subtitle">版本评估 · 配置差异 · 升级/回滚方案 · 组件备份（升级命令需人工执行，平台不自动升级）</div>
      </div>
      <div style="display:flex;gap:8px">
        <el-button type="primary" :loading="assessing" @click="assess">实时评估</el-button>
        <el-button type="success" @click="exportPlan">导出升级方案</el-button>
      </div>
    </div>

    <!-- 版本选择与知识库 -->
    <div class="table-card">
      <h3>目标版本（kubeadm 不支持跳次版本：1.27 → 1.28 → 1.29 → 1.30 逐级升级）</h3>
      <el-radio-group v-model="target" style="margin:10px 0">
        <el-radio-button v-for="t in plan.targets" :key="t.version" :label="t.version" />
      </el-radio-group>
      <el-descriptions v-if="targetNote" :column="2" border size="small" style="margin-top:8px">
        <el-descriptions-item label="允许从">{{ targetNote.from }} 升级</el-descriptions-item>
        <el-descriptions-item label="etcd 要求">{{ targetNote.etcd }}</el-descriptions-item>
        <el-descriptions-item label="运行时要求">{{ targetNote.runtime }}</el-descriptions-item>
        <el-descriptions-item label="说明">{{ (targetNote.notes || []).join('；') }}</el-descriptions-item>
      </el-descriptions>
      <ul style="margin:8px 0 0 4px">
        <li v-for="ch in (targetNote ? targetNote.apiChanges : [])" :key="ch" style="margin:4px 0;font-size:13px">
          <el-tag size="small" type="warning" effect="plain" style="margin-right:6px">配置/API 变化</el-tag>{{ ch }}
        </li>
      </ul>
    </div>

    <!-- 实时评估 -->
    <div class="table-card">
      <h3>升级前实时评估</h3>
      <div v-if="assessment.summary" style="margin:6px 0">
        <el-alert :type="assessment.summary.fail > 0 ? 'error' : assessment.summary.warn > 0 ? 'warning' : 'success'"
          :closable="false" show-icon :title="'评估结论：' + assessment.summary.verdict +
            '　通过 ' + assessment.summary.pass + ' 项 ｜ 警告 ' + assessment.summary.warn + ' 项 ｜ 失败 ' + assessment.summary.fail + ' 项'" />
      </div>
      <el-table :data="assessment.items || []" size="small" stripe>
        <el-table-column prop="name" label="检查项" width="200" />
        <el-table-column prop="result" label="结果" width="90">
          <template #default="{row}">
            <el-tag size="small" :type="row.result === 'pass' ? 'success' : row.result === 'warn' ? 'warning' : 'danger'">
              {{ row.result === 'pass' ? '通过' : row.result === 'warn' ? '警告' : '失败' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="detail" label="说明" min-width="400" />
      </el-table>
    </div>

    <!-- 升级步骤与回滚 -->
    <div class="table-card">
      <el-tabs>
        <el-tab-pane label="升级步骤">
          <div v-for="s in plan.steps || []" :key="s.title" style="margin-bottom:14px">
            <h4 style="margin:8px 0 4px">{{ s.title }}</h4>
            <pre class="code-block">{{ s.detail }}</pre>
          </div>
        </el-tab-pane>
        <el-tab-pane label="回滚方案">
          <el-alert type="error" :closable="false" show-icon title="kubeadm 不支持降级！回滚 = 用升级前的备份恢复控制面，属灾难恢复操作，集群会中断。备份必须先于升级完成。"
            style="margin-bottom:10px" />
          <div v-for="s in plan.rollback || []" :key="s.title" style="margin-bottom:14px">
            <h4 style="margin:8px 0 4px">{{ s.title }}</h4>
            <pre class="code-block">{{ s.detail }}</pre>
          </div>
        </el-tab-pane>
        <el-tab-pane label="内置脚本">
          <div v-for="s in plan.scripts || []" :key="s.name" style="margin-bottom:14px">
            <h4 style="margin:8px 0 4px">{{ s.name }} —— {{ s.desc }}</h4>
            <pre class="code-block">{{ s.content }}</pre>
          </div>
        </el-tab-pane>
      </el-tabs>
    </div>

    <!-- 组件备份 -->
    <div class="table-card">
      <div style="display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:8px">
        <h3 style="margin:0">重要组件备份（etcd 快照 / 证书与配置）</h3>
        <div style="display:flex;gap:8px;align-items:center">
          <el-select v-model="backupScope" style="width:190px">
            <el-option label="全部（etcd + 证书配置）" value="all" />
            <el-option label="仅 etcd 快照" value="etcd" />
            <el-option label="仅证书/配置打包" value="certs" />
          </el-select>
          <el-button type="primary" :loading="backing" @click="runBackup">执行备份</el-button>
          <el-button @click="loadBackups">刷新列表</el-button>
          <el-button type="warning" plain :disabled="!stat.expiredCount" @click="previewCleanup">
            清理旧备份{{ stat.expiredCount ? '（' + stat.expiredCount + '）' : '' }}
          </el-button>
        </div>
      </div>

      <!-- 保留策略 -->
      <div class="retention-bar">
        <span class="retention-label">保留策略</span>
        <el-input-number v-model="policy.keepCount" :min="0" :max="100" size="small"
          controls-position="right" style="width:105px" />
        <span class="retention-unit">份以内</span>
        <el-input-number v-model="policy.keepDays" :min="0" :max="365" size="small"
          controls-position="right" style="width:105px" />
        <span class="retention-unit">天以内</span>
        <el-switch v-model="policy.autoClean" active-text="备份后自动清理" size="small" />
        <el-button size="small" type="primary" plain @click="savePolicy">保存策略</el-button>
        <span class="retention-hint">超出保留份数 <b>且</b> 超过保留天数才会被清理；某一维度填 0 表示该维度不限制</span>
      </div>

      <!-- 统计 -->
      <div class="retention-stat">
        <span>共 <b>{{ stat.totalCount }}</b> 份备份</span>
        <span>占用 <b>{{ stat.totalSize }}</b></span>
        <span>保留 <b>{{ stat.keepCount }}</b> 份</span>
        <span :class="{ warn: stat.expiredCount }">待清理 <b>{{ stat.expiredCount }}</b> 份</span>
      </div>

      <el-alert v-if="backupResults.length" type="info" :closable="false" style="margin:8px 0"
        :title="backupResults.map(r => r.name + ':' + r.status).join('　')" />
      <el-table :data="backups" size="small" stripe style="margin-top:6px">
        <el-table-column prop="file" label="备份文件" min-width="290" show-overflow-tooltip />
        <el-table-column prop="dir" label="类型" width="100">
          <template #default="{row}">
            <el-tag size="small" effect="plain">{{ row.dir === 'etcd' ? 'etcd 快照' : '证书/配置' }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="size" label="大小" width="100">
          <template #default="{row}">
            <el-tooltip :content="(row.bytes || 0) + ' 字节'" placement="top">
              <span>{{ row.size }}</span>
            </el-tooltip>
          </template>
        </el-table-column>
        <el-table-column label="保留状态" width="110">
          <template #default="{row}">
            <el-tag size="small" :type="row.keep ? 'success' : 'warning'" effect="plain">
              {{ row.keep ? '保留' : '将清理' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="age" label="天数" width="70">
          <template #default="{row}">{{ row.age }} 天</template>
        </el-table-column>
        <el-table-column prop="time" label="时间" width="145" />
      </el-table>
    </div>

    <!-- 清理预览 -->
    <el-dialog v-model="cleanupDialog" title="清理旧备份预览" width="640px">
      <el-alert type="warning" :closable="false" show-icon :title="cleanupPreview.message || ''" />
      <el-table :data="cleanupPreview.deleted || []" size="small" border style="margin-top:10px" max-height="320">
        <el-table-column prop="file" label="将被删除的文件" min-width="260" show-overflow-tooltip />
        <el-table-column prop="size" label="大小" width="100" />
        <el-table-column prop="time" label="时间" width="145" />
      </el-table>
      <template #footer>
        <el-button @click="cleanupDialog = false">取消</el-button>
        <el-button type="danger" :loading="cleaning" @click="doCleanup">确认清理</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import { ElMessage } from 'element-plus'
import api from '../api'

const plan = ref({})           // 版本知识库 + 步骤 + 回滚 + 脚本
const target = ref('v1.28')    // 当前选中的目标版本
const assessment = ref({})     // 实时评估结果
const assessing = ref(false)
const backups = ref([])        // 备份文件列表
const backupScope = ref('all')
const backing = ref(false)
const backupResults = ref([])  // 最近一次备份执行结果
const policy = ref({ keepCount: 5, keepDays: 30, autoClean: true })  // 保留策略
const stat = ref({ totalCount: 0, totalSize: '0 B', expiredCount: 0, keepCount: 0 })
const cleanupDialog = ref(false)
const cleanupPreview = ref({ deleted: [], message: '' })
const cleaning = ref(false)

// 选中版本的详情（含配置/API 变化清单）
const targetNote = computed(() => (plan.value.targets || []).find(t => t.version === target.value))

async function loadPlan() {
  try { plan.value = await api.get('/upgrade/plan') } catch (e) {}
}
async function assess() {
  assessing.value = true
  try { assessment.value = await api.get('/upgrade/assessment') }
  catch (e) { ElMessage.error('评估失败：' + (e?.message || e)) }
  finally { assessing.value = false }
}
async function loadBackups() {
  try {
    const r = await api.get('/backup/retention')
    backups.value = r.items || []
    stat.value = {
      totalCount: r.totalCount || 0,
      totalSize: r.totalSize || '0 B',
      expiredCount: (r.expired || []).length,
      keepCount: r.keepCount || 0
    }
    if (r.policy) policy.value = { ...policy.value, ...r.policy }
  } catch (e) {}
}
// 保存保留策略
async function savePolicy() {
  try {
    await api.post('/backup/retention', policy.value)
    ElMessage.success('保留策略已保存')
    loadBackups()
  } catch (e) {
    ElMessage.error('保存失败：' + (e?.response?.data?.error || e?.message))
  }
}
// 清理预览（不删除）
async function previewCleanup() {
  try {
    cleanupPreview.value = await api.post('/backup/cleanup', { dryRun: true })
    cleanupDialog.value = true
  } catch (e) {
    ElMessage.error('预览失败：' + (e?.response?.data?.error || e?.message))
  }
}
// 确认清理
async function doCleanup() {
  cleaning.value = true
  try {
    const r = await api.post('/backup/cleanup', {})
    if (r.failed && r.failed.length) {
      ElMessage.warning(`${r.message}；失败 ${r.failed.length} 项：${r.failed.map(f => f.file).join('、')}`)
    } else {
      ElMessage.success(r.message || '清理完成')
    }
    cleanupDialog.value = false
    loadBackups()
  } catch (e) {
    ElMessage.error('清理失败：' + (e?.response?.data?.error || e?.message))
  } finally {
    cleaning.value = false
  }
}
async function runBackup() {
  backing.value = true
  backupResults.value = []
  try {
    const r = await api.post('/backup/run', { scope: backupScope.value })
    backupResults.value = r.results || []
    const bad = (r.results || []).filter(x => x.status === 'error')
    if (bad.length) ElMessage.error(bad[0].name + ' 备份失败，见下方输出')
    else ElMessage.success('备份完成')
    if (r.cleanup && r.cleanup.autoCleaned && (r.cleanup.deleted || []).length) {
      ElMessage.info(`已按保留策略自动清理 ${r.cleanup.deleted.length} 份旧备份，释放 ${r.cleanup.freedSize}`)
    }
    loadBackups()
  } catch (e) { ElMessage.error('备份失败：' + (e?.message || e)) }
  finally { backing.value = false }
}
// 导出方案：带 JWT 的 fetch → 生成文件下载（window.open 无法带 token）
async function exportPlan() {
  try {
    const resp = await fetch('/api/upgrade/export?target=' + target.value, {
      headers: { Authorization: 'Bearer ' + localStorage.getItem('k8m_token') }
    })
    const blob = await resp.blob()
    const a = document.createElement('a')
    a.href = URL.createObjectURL(blob)
    a.download = 'upgrade-plan-' + target.value + '.md'
    a.click()
    URL.revokeObjectURL(a.href)
  } catch (e) { ElMessage.error('导出失败') }
}
onMounted(() => { loadPlan(); loadBackups() })
</script>

<style scoped>
.code-block {
  background: var(--el-fill-color-light);
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 6px;
  padding: 10px 12px;
  font-size: 12.5px;
  line-height: 1.6;
  white-space: pre-wrap;
  word-break: break-all;
}
.retention-bar {
  display: flex; align-items: center; gap: 8px; flex-wrap: wrap;
  margin: 10px 0 6px; padding: 10px 12px;
  background: var(--el-fill-color-lighter); border-radius: 6px;
}
.retention-label { font-size: 13px; font-weight: bold; color: #303133; }
.retention-unit { font-size: 12px; color: #606266; }
.retention-hint { font-size: 12px; color: #909399; margin-left: 4px; }
.retention-stat { display: flex; gap: 20px; flex-wrap: wrap; font-size: 12.5px; color: #606266; margin-bottom: 4px; }
.retention-stat b { font-size: 14px; color: #303133; }
.retention-stat .warn b { color: #E6A23C; }
</style>
