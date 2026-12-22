<template>
  <div class="aiops">
    <el-card shadow="never">
      <template #header>
        <div class="card-head">
          <div>
            <span class="title">AIOps 智能运维</span>
            <span class="sub">根因定位 · 容量预测 · 动态基线 · 自愈剧本 · ChatOps</span>
          </div>
          <div class="actions">
            <el-tag :type="engineOk ? 'success' : 'danger'" size="small">
              {{ engineOk ? '● 引擎在线' : '● 引擎离线' }}
            </el-tag>
            <el-button type="primary" :loading="loading" @click="load">
              <el-icon><Refresh /></el-icon>&nbsp;刷新分析
            </el-button>
          </div>
        </div>
      </template>

      <el-tabs v-model="tab">
        <!-- ============ Tab 1 总览 ============ -->
        <el-tab-pane label="健康总览" name="overview">
      <el-alert v-if="!data && !loading" title="点击「刷新分析」运行 AIOps 引擎（结果缓存 60 秒）" type="info" :closable="false" show-icon />

      <div v-if="data" v-loading="loading">
        <!-- 健康评分 -->
        <el-row :gutter="16" class="score-row">
          <el-col :span="6">
            <div class="score-card">
              <div class="score-num" :class="scoreClass">{{ data.score.total }}</div>
              <div class="score-label">集群健康分 · {{ data.score.level }}</div>
              <el-progress :percentage="data.score.total" :color="scoreColor" :show-text="false" style="margin-top:10px" />
            </div>
          </el-col>
          <el-col :span="18">
            <el-descriptions :column="2" border size="small">
              <el-descriptions-item label="节点维度"><span class="dim">{{ data.score.nodeScore }}/30</span></el-descriptions-item>
              <el-descriptions-item label="告警维度"><span class="dim">{{ data.score.alertScore }}/30</span></el-descriptions-item>
              <el-descriptions-item label="负载维度"><span class="dim">{{ data.score.loadScore }}/20</span></el-descriptions-item>
              <el-descriptions-item label="工作负载维度"><span class="dim">{{ data.score.podScore }}/20</span></el-descriptions-item>
              <el-descriptions-item label="告警压缩" :span="2">
                {{ data.rawAlertCount }} 条原始告警 → {{ data.compressedTo }} 个事件
                <el-tag v-if="data.rawAlertCount>data.compressedTo" type="success" size="small" style="margin-left:8px">
                  降噪 {{ Math.round((1-data.compressedTo/Math.max(data.rawAlertCount,1))*100) }}%
                </el-tag>
              </el-descriptions-item>
            </el-descriptions>
            <div class="summary">{{ data.score.summary }}</div>
          </el-col>
        </el-row>

        <el-row :gutter="16" class="main-row">
          <!-- 异常检测 -->
          <el-col :span="10">
            <el-card shadow="never" class="panel">
              <template #header><span class="panel-title">🔍 智能异常检测（{{ data.anomalies.length }}）</span></template>
              <el-table :data="data.anomalies" stripe size="small" empty-text="未检测到明显异常 ✓" max-height="420">
                <el-table-column prop="resource" label="资源" width="90" />
                <el-table-column prop="metric" label="指标" width="110" />
                <el-table-column label="当前/基线" width="120">
                  <template #default="{row}">{{ row.value }}% / {{ row.baseline }}%</template>
                </el-table-column>
                <el-table-column label="级别" width="90">
                  <template #default="{row}"><el-tag :type="row.level==='critical'?'danger':'warning'" size="small">{{ row.level }}</el-tag></template>
                </el-table-column>
                <el-table-column prop="message" label="说明" min-width="200" show-overflow-tooltip />
              </el-table>
            </el-card>
          </el-col>

          <!-- 告警聚合 + 根因分析 -->
          <el-col :span="14">
            <el-card shadow="never" class="panel">
              <template #header><span class="panel-title">🧠 告警聚合与根因分析（{{ data.incidents.length }} 个事件）</span></template>
              <div class="incidents">
                <div v-for="inc in data.incidents" :key="inc.id" class="incident">
                  <div class="inc-head">
                    <span class="inc-title">{{ inc.title }}</span>
                    <el-tag :type="inc.severity==='critical'?'danger':inc.severity==='warning'?'warning':'info'" size="small">
                      {{ inc.count }} 条告警
                    </el-tag>
                  </div>
                  <div class="inc-body">
                    <div class="inc-row"><span class="inc-label">根因：</span>{{ inc.rootCause }}</div>
                    <div class="inc-row advice"><span class="inc-label">建议：</span>{{ inc.advice }}</div>
                    <div class="inc-alerts"><el-tag v-for="n in inc.alerts.slice(0,6)" :key="n" size="small" effect="plain" style="margin:3px 5px 0 0">{{ n }}</el-tag><span v-if="inc.alerts.length>6" style="font-size:11px;color:#909399">等 {{ inc.alerts.length }} 条</span></div>
                  </div>
                </div>
                <el-empty v-if="data.incidents.length===0" description="当前无活动告警 ✓" :image-size="60" />
              </div>
            </el-card>
          </el-col>
        </el-row>

        <div class="foot">
          分析时间：{{ data.generatedAt }}　|　AIOps 引擎部署于 K8s 集群 aiops 命名空间（2 副本高可用）
          <span class="spacer"></span>
          <span style="color:#909399">数据源：Prometheus + K8s Events · 结果缓存 60 秒</span>
        </div>
      </div>
        </el-tab-pane>

        <!-- ============ Tab 2 根因定位 ============ -->
        <el-tab-pane label="根因定位" name="rca">
          <div style="padding:4px">
            <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px">
              <span class="panel-title">🔎 根因定位（时间线 + 衍生抑制 + 变更关联）</span>
              <el-button size="small" :loading="rcaLoading" @click="loadRca">重新分析</el-button>
            </div>
            <el-alert v-for="(c, i) in rca.rootCauses" :key="i" type="error" :closable="false" show-icon style="margin-bottom:8px" :title="'疑似根因：' + c" />
            <el-alert v-if="rca.changeNote" :type="rca.recentChanges && rca.recentChanges.length ? 'warning' : 'success'" :closable="false" show-icon style="margin-bottom:10px" :title="rca.changeNote" />

            <el-row :gutter="16">
              <el-col :span="12">
                <el-card shadow="never">
                  <template #header><span class="panel-title">⏱ 告警时间线（最早 = 源头嫌疑）</span></template>
                  <el-timeline>
                    <el-timeline-item v-for="(t, i) in rca.timeline" :key="i"
                      :timestamp="t.startsAt + '（+' + t.afterSec + 's）'"
                      :type="t.suspect ? 'danger' : 'info'" :hollow="!t.suspect">
                      <b :style="t.suspect ? 'color:#f56c6c' : ''">{{ t.alertName }}</b>
                      <div style="font-size:12px;color:#909399">{{ t.labels }}</div>
                    </el-timeline-item>
                  </el-timeline>
                  <el-empty v-if="!rca.timeline || !rca.timeline.length" description="当前无告警" :image-size="60" />
                </el-card>
              </el-col>
              <el-col :span="12">
                <el-card shadow="never">
                  <template #header><span class="panel-title">🕐 最近 30 分钟变更事件（{{ (rca.recentChanges || []).length }}）</span></template>
                  <el-table :data="rca.recentChanges || []" size="small" stripe max-height="430">
                    <el-table-column prop="time" label="时间" width="80" />
                    <el-table-column prop="kind" label="对象" width="90" />
                    <el-table-column label="位置" min-width="170" show-overflow-tooltip>
                      <template #default="{row}">{{ row.namespace }}/{{ row.name }}</template>
                    </el-table-column>
                    <el-table-column prop="reason" label="原因" width="120" />
                    <el-table-column prop="message" label="详情" min-width="160" show-overflow-tooltip />
                  </el-table>
                </el-card>
              </el-col>
            </el-row>
            <el-alert v-if="derivedList.length" type="info" :closable="false" style="margin-top:10px"
              :title="'已识别 ' + derivedList.length + ' 条衍生告警（可安全忽略）：' + derivedList.join('、')" />
          </div>
        </el-tab-pane>

        <!-- ============ Tab 3 容量预测 ============ -->
        <el-tab-pane label="容量预测" name="forecast">
          <div style="padding:4px">
            <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px">
              <span class="panel-title">📈 容量预测（最小二乘回归 · 7 天外推）</span>
              <el-button size="small" :loading="fcLoading" @click="loadForecast">重新预测</el-button>
            </div>
            <el-alert v-if="forecastHasUrgent" type="error" :closable="false" show-icon style="margin-bottom:10px"
              title="存在高风险容量指标，请查看下方表格并尽快处理" />
            <el-table :data="forecast.items || []" size="small" stripe>
              <el-table-column prop="target" label="节点" width="100" />
              <el-table-column prop="metric" label="指标" width="110" />
              <el-table-column label="当前" width="80">
                <template #default="{row}">{{ row.current }}%</template>
              </el-table-column>
              <el-table-column label="峰值" width="80">
                <template #default="{row}">{{ row.max }}%</template>
              </el-table-column>
              <el-table-column label="斜率" width="100">
                <template #default="{row}">
                  <span :style="row.slope > 0.1 ? 'color:#f56c6c;font-weight:600' : ''">{{ row.slope }}%/h</span>
                </template>
              </el-table-column>
              <el-table-column label="7 天后" width="90">
                <template #default="{row}">{{ row.forecast7d }}%</template>
              </el-table-column>
              <el-table-column label="预计满" width="120">
                <template #default="{row}">{{ row.exhaustIn || '—' }}</template>
              </el-table-column>
              <el-table-column label="风险" width="90">
                <template #default="{row}">
                  <el-tag size="small" :type="row.risk === 'high' ? 'danger' : row.risk === 'medium' ? 'warning' : row.risk === 'stable' ? 'info' : 'success'">
                    {{ row.risk === 'high' ? '高' : row.risk === 'medium' ? '中' : row.risk === 'stable' ? '平稳' : '低' }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column prop="advice" label="建议" min-width="260" show-overflow-tooltip />
            </el-table>
          </div>
        </el-tab-pane>

        <!-- ============ Tab 4 动态基线 ============ -->
        <el-tab-pane label="动态基线" name="baseline">
          <div style="padding:4px">
            <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px">
              <span class="panel-title">📊 动态基线（{{ baseline.windows }}）</span>
              <el-button size="small" :loading="baseLoading" @click="loadBaseline">重新学习</el-button>
            </div>
            <el-alert v-if="baseline.note" type="info" :closable="false" style="margin-bottom:10px" :title="baseline.note" />
            <el-collapse>
              <el-collapse-item v-for="n in baseline.nodes || []" :key="n.node + n.metric"
                :title="n.node + ' · ' + (n.metric === 'cpu' ? 'CPU' : '内存') + ' —— 当前 ' + n.current + '% [' + baselineStatus(n.status) + ']'"
                :name="n.node + n.metric">
                <el-table :data="n.series" size="small" stripe max-height="320">
                  <el-table-column prop="hour" label="时段" width="90">
                    <template #default="{row}">{{ String(row.hour).padStart(2, '0') }}:00</template>
                  </el-table-column>
                  <el-table-column prop="mean" label="均值" width="80" />
                  <el-table-column prop="std" label="σ" width="80" />
                  <el-table-column label="3σ 上界" width="90">
                    <template #default="{row}">{{ row.upper }}%</template>
                  </el-table-column>
                  <el-table-column label="当前" width="90">
                    <template #default="{row}">{{ row.hour === currentHour ? row.current : '—' }}</template>
                  </el-table-column>
                  <el-table-column label="偏离 z" width="90">
                    <template #default="{row}">{{ row.hour === currentHour && row.zScore ? row.zScore + 'σ' : '—' }}</template>
                  </el-table-column>
                  <el-table-column label="状态" width="100">
                    <template #default="{row}">
                      <el-tag v-if="row.hour === currentHour" size="small" :type="row.status === 'anomaly' ? 'danger' : row.status === 'watch' ? 'warning' : 'success'">
                        {{ baselineStatus(row.status) }}
                      </el-tag>
                    </template>
                  </el-table-column>
                </el-table>
              </el-collapse-item>
            </el-collapse>
          </div>
        </el-tab-pane>

        <!-- ============ Tab 5 自愈剧本 ============ -->
        <el-tab-pane label="自愈剧本" name="runbook">
          <div style="padding:4px">
            <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px">
              <span class="panel-title">🛠 自愈剧本（检测 → 建议 → 人工确认 → 执行 → 自动验证）</span>
              <el-button size="small" :loading="rbLoading" @click="loadRunbook">刷新剧本</el-button>
            </div>
            <el-alert v-if="runbook.note" type="info" :closable="false" style="margin-bottom:10px" :title="runbook.note" />
            <el-table :data="runbook.actions || []" size="small" stripe empty-text="当前无待执行动作 ✓">
              <el-table-column label="风险" width="80">
                <template #default="{row}">
                  <el-tag size="small" :type="row.level === 'low' ? 'success' : 'danger'">{{ row.level === 'low' ? '低风险' : '高风险' }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column prop="script" label="剧本" width="130" />
              <el-table-column label="目标" min-width="200" show-overflow-tooltip>
                <template #default="{row}">{{ row.namespace ? row.namespace + '/' : '' }}{{ row.name }}</template>
              </el-table-column>
              <el-table-column prop="reason" label="触发原因" min-width="260" show-overflow-tooltip />
              <el-table-column prop="command" label="等效命令" min-width="200" show-overflow-tooltip />
              <el-table-column label="操作" width="110">
                <template #default="{row}">
                  <el-popconfirm v-if="row.level === 'low'" title="确认执行该自愈动作？" width="220" @confirm="execAction(row)">
                    <template #reference><el-button size="small" type="warning" :loading="execId === row.id">执行</el-button></template>
                  </el-popconfirm>
                  <el-tag v-else size="small" type="info">仅人工</el-tag>
                </template>
              </el-table-column>
            </el-table>
            <el-divider content-position="left">执行历史</el-divider>
            <el-table :data="runbook.history || []" size="small" stripe empty-text="暂无执行记录">
              <el-table-column prop="time" label="时间" width="120" />
              <el-table-column prop="action" label="动作" width="110" />
              <el-table-column prop="target" label="目标" min-width="200" />
              <el-table-column label="状态" width="110">
                <template #default="{row}">
                  <el-tag size="small" :type="row.status.includes('ok') || row.status === 'success' ? 'success' : row.status === 'failed' ? 'danger' : 'warning'">{{ row.status }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column prop="detail" label="详情" min-width="240" show-overflow-tooltip />
            </el-table>
          </div>
        </el-tab-pane>

        <!-- ============ Tab 6 ChatOps ============ -->
        <el-tab-pane label="ChatOps 问答" name="chat">
          <div style="padding:4px">
            <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px;flex-wrap:wrap;gap:8px">
              <div class="panel-title">💬 运维问答（AI 大模型 + 排障知识库 + 实时集群状态）</div>
              <div style="display:flex;gap:8px;align-items:center">
                <el-select v-model="chatModel" size="small" style="width:190px" :disabled="!llmEnabled" @change="onModelChange">
                  <el-option v-for="m in chatModels" :key="m" :label="m" :value="m" />
                </el-select>
                <el-tag size="small" :type="llmEnabled ? 'success' : 'info'">{{ llmEnabled ? '🤖 AI 模型已接入' : '规则库模式' }}</el-tag>
                <el-button size="small" @click="openLLMConfig">⚙ 模型配置</el-button>
              </div>
            </div>
            <div class="chat-box">
              <div v-for="(m, i) in chatMsgs" :key="i" :class="m.role === 'user' ? 'msg-user' : 'msg-bot'">
                <div class="msg-bubble"><pre class="msg-text">{{ m.text }}</pre>
                  <div v-if="m.model" class="msg-model">🤖 {{ m.model }}<span v-if="m.source === 'rules'" style="color:#e6a23c">（AI 调用失败，已回退规则库）</span></div>
                </div>
              </div>
              <div v-if="chatLoading" class="msg-bot"><div class="msg-bubble"><pre class="msg-text">AI 正在结合实时集群数据分析中…</pre></div></div>
            </div>
            <div style="display:flex;gap:8px;margin-top:10px">
              <el-input v-model="chatQ" placeholder="随便问集群的事：现在哪里有风险 / 磁盘快满了怎么清理 / 帮我分析这条告警…" @keyup.enter="sendChat" clearable />
              <el-button type="primary" :loading="chatLoading" @click="sendChat">发送</el-button>
            </div>
            <div class="quick-asks">
              <el-button v-for="q in quickAsks" :key="q" size="small" plain @click="chatQ = q; sendChat()">{{ q }}</el-button>
            </div>
          </div>
        </el-tab-pane>
      </el-tabs>
    </el-card>

    <!-- 大模型配置弹窗 -->
    <el-dialog v-model="llmCfgVisible" title="大模型配置（ChatOps）" width="540px">
      <el-alert v-if="llmCfg.enabled" type="success" :closable="false" style="margin-bottom:12px"
        :title="'当前已接入：' + (llmCfg.model || '默认模型') + '（Key ' + (llmCfg.key_masked || '已配置') + '）'"
        description="修改后立即生效，并自动持久化到集群 Secret（aiops-llm），Pod 重启不丢失。" />
      <el-alert v-else type="warning" :closable="false" style="margin-bottom:12px"
        title="当前未配置 API Key，问答走内置规则库"
        description="填入智谱 BigModel（open.bigmodel.cn）等 OpenAI 兼容 API 的 Key 即可接入 AI 问答，保存后立即生效。" />
      <el-form label-width="110px" style="margin-top:6px">
        <el-form-item label="API Key" required>
          <el-input v-model="llmCfgForm.api_key" placeholder="粘贴新的 API Key（已有 Key 可只改下面字段）" show-password />
        </el-form-item>
        <el-form-item label="API 地址">
          <el-input v-model="llmCfgForm.base_url" placeholder="默认 https://open.bigmodel.cn/api/paas/v4" />
        </el-form-item>
        <el-form-item label="默认模型">
          <el-input v-model="llmCfgForm.model" placeholder="默认 glm-4.7-flash" />
        </el-form-item>
        <el-form-item label="模型白名单">
          <el-input v-model="llmCfgForm.models" placeholder="逗号分隔，默认 glm-4.7-flash" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="llmCfgVisible = false">取消</el-button>
        <el-button type="primary" :loading="llmCfgSaving" @click="saveLLMConfig">保存并生效</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import { ElMessage } from 'element-plus'
import api from '../api'

const loading = ref(false)
const data = ref(null)
const engineOk = ref(false)
const tab = ref('overview')

// —— 根因定位 ——
const rca = ref({})
const rcaLoading = ref(false)
const derivedList = computed(() => rca.value.derived || [])
// —— 容量预测 ——
const forecast = ref({})
const fcLoading = ref(false)
const forecastHasUrgent = computed(() => (forecast.value.items || []).some(i => i.risk === 'high'))
// —— 动态基线 ——
const baseline = ref({})
const baseLoading = ref(false)
const currentHour = new Date().getHours()
// —— 自愈剧本 ——
const runbook = ref({})
const rbLoading = ref(false)
const execId = ref('')
// —— ChatOps ——
const chatQ = ref('')
const chatMsgs = ref([{ role: 'bot', welcome: true, text: '您好！我是 AIOps 运维助手。可以问我：\n· 现在集群状态怎么样\n· 有什么告警 / 根因是什么\n· 容量还能撑多久\n· 节点 NotReady 怎么排查\n· OOM / 磁盘 / 证书 / etcd 问题怎么处理' }])
const chatLoading = ref(false)
const quickAsks = ['现在集群状态怎么样', '有什么告警', '容量还能撑多久', '节点 NotReady 怎么排查', 'OOM 怎么处理', '磁盘满了怎么办']
// —— AI 模型接入 ——
const chatModel = ref('')
const chatModels = ref([])
const llmEnabled = ref(false)

async function loadChatModels() {
  try {
    const r = await api.get('/aiops/chat/models', { timeout: 10000 })
    if (r.enabled) {
      llmEnabled.value = true
      chatModels.value = r.models || []
      chatModel.value = r.default || (r.models || [])[0] || ''
    }
  } catch (e) {}
}
function onModelChange() {
  chatMsgs.value.push({ role: 'bot', text: '已切换到模型 ' + chatModel.value + '，请继续提问。' })
}

// —— 大模型配置（在线换 Key）——
const llmCfgVisible = ref(false)
const llmCfg = ref({ enabled: false, base_url: '', model: '', models: [], key_masked: '' })
const llmCfgForm = ref({ api_key: '', base_url: '', model: '', models: '' })
const llmCfgSaving = ref(false)

async function openLLMConfig() {
  llmCfgForm.value = { api_key: '', base_url: '', model: '', models: '' }
  llmCfgVisible.value = true
  try {
    const r = await api.get('/aiops/chat/config', { timeout: 10000 })
    llmCfg.value = r || {}
    llmCfgForm.value.base_url = r.base_url || ''
    llmCfgForm.value.model = r.model || ''
    llmCfgForm.value.models = (r.models || []).join(',')
  } catch (e) {
    ElMessage.error('读取模型配置失败：' + (e.response?.data?.error || e.message))
  }
}

async function saveLLMConfig() {
  if (!llmCfgForm.value.api_key) return ElMessage.warning('请填写新的 API Key')
  llmCfgSaving.value = true
  try {
    const r = await api.post('/aiops/chat/config', llmCfgForm.value, { timeout: 15000 })
    if (r.ok) {
      llmCfg.value = r.config || llmCfg.value
      if (r.persisted) {
        ElMessage.success('已保存并生效，配置已持久化到集群 Secret')
      } else {
        ElMessage.warning('已生效，但 Secret 持久化失败：' + (r.persist_error || '未知原因') + '（引擎重启后需重新配置）')
      }
      llmCfgVisible.value = false
      loadChatModels()
      chatMsgs.value.push({ role: 'bot', text: '✅ 大模型配置已更新（' + (r.config?.model || '默认模型') + '），现在可以直接提问了。' })
    }
  } catch (e) {
    ElMessage.error('保存失败：' + (e.response?.data?.error || e.message))
  } finally {
    llmCfgSaving.value = false
  }
}

const scoreClass = computed(() => {
  const t = data.value?.score?.total ?? 0
  return t >= 90 ? 'excellent' : t >= 75 ? 'good' : t >= 60 ? 'warn' : 'bad'
})
const scoreColor = computed(() => {
  const t = data.value?.score?.total ?? 0
  return t >= 90 ? '#67c23a' : t >= 75 ? '#409eff' : t >= 60 ? '#e6a23c' : '#f56c6c'
})
const baselineStatus = (s) => s === 'anomaly' ? '异常' : s === 'watch' ? '注意' : '正常'

onMounted(async () => {
  try {
    const h = await api.get('/aiops/health')
    engineOk.value = h.ok
  } catch (e) {}
  loadChatModels()
  load()
})

async function load() {
  loading.value = true
  try {
    data.value = await api.get('/aiops/analysis')
    engineOk.value = true
  } catch (e) {
    engineOk.value = false
  } finally {
    loading.value = false
  }
}

async function loadRca() {
  rcaLoading.value = true
  try { rca.value = await api.get('/aiops/rca', { timeout: 120000 }) } catch (e) {}
  finally { rcaLoading.value = false }
}
async function loadForecast() {
  fcLoading.value = true
  try { forecast.value = await api.get('/aiops/forecast', { timeout: 120000 }) } catch (e) {}
  finally { fcLoading.value = false }
}
async function loadBaseline() {
  baseLoading.value = true
  try { baseline.value = await api.get('/aiops/baseline', { timeout: 120000 }) } catch (e) {}
  finally { baseLoading.value = false }
}
async function loadRunbook() {
  rbLoading.value = true
  try { runbook.value = await api.get('/aiops/runbook', { timeout: 120000 }) } catch (e) {}
  finally { rbLoading.value = false }
}
async function execAction(row) {
  execId.value = row.id
  try {
    const resp = await api.post('/aiops/runbook/execute', { id: row.id }, { timeout: 60000 })
    ElMessage.success('已执行：' + (resp.detail || resp.status))
    loadRunbook()
  } catch (e) {
    ElMessage.error(e.response?.data?.error || e.message || '执行失败')
  } finally { execId.value = '' }
}
async function sendChat() {
  const q = chatQ.value.trim()
  if (!q || chatLoading.value) return
  // 携带最近几轮对话上下文（排除欢迎语），让 AI 能理解追问
  const history = chatMsgs.value.filter(m => !m.welcome).slice(-6)
    .map(m => ({ role: m.role === 'user' ? 'user' : 'assistant', content: m.text }))
  chatMsgs.value.push({ role: 'user', text: q })
  chatQ.value = ''
  chatLoading.value = true
  try {
    const resp = await api.get('/aiops/chat', { params: { q, model: chatModel.value || undefined, history: JSON.stringify(history) }, timeout: 120000 })
    chatMsgs.value.push({ role: 'bot', text: resp.answer || '（无回答）', source: resp.source, model: resp.model })
  } catch (e) {
    chatMsgs.value.push({ role: 'bot', text: '查询失败：' + (e.response?.data?.error || e.message) })
  } finally {
    chatLoading.value = false
    setTimeout(() => {
      const box = document.querySelector('.chat-box')
      if (box) box.scrollTop = box.scrollHeight
    }, 100)
  }
}

// tab 懒加载：切到对应页签才拉数据
import { watch } from 'vue'
watch(tab, (t) => {
  if (t === 'rca' && !rca.value.generatedAt) loadRca()
  if (t === 'forecast' && !forecast.value.generatedAt) loadForecast()
  if (t === 'baseline' && !baseline.value.generatedAt) loadBaseline()
  if (t === 'runbook' && !runbook.value.generated) loadRunbook()
})
</script>

<style scoped>
.aiops { padding: 4px; }
.card-head { display:flex; align-items:center; justify-content:space-between; flex-wrap:wrap; gap:10px; }
.title { font-size:16px; font-weight:600; }
.sub { font-size:12px; color:#909399; margin-left:12px; }
.actions { display:flex; gap:10px; align-items:center; }
.score-row { margin-bottom:16px; }
.score-card { background:linear-gradient(135deg,#f8fafc,#eef3fb); border:1px solid #e8edf3; border-radius:12px; padding:20px; text-align:center; height:100%; }
.score-num { font-size:52px; font-weight:700; line-height:1.1; }
.score-num.excellent { color:#67c23a } .score-num.good { color:#409eff } .score-num.warn { color:#e6a23c } .score-num.bad { color:#f56c6c }
.score-label { color:#909399; font-size:13px; margin-top:6px; }
.dim { font-weight:600; color:#326ce5; }
.summary { margin-top:10px; font-size:13px; color:#606266; line-height:1.6; }
.main-row { margin-bottom:8px; }
.panel :deep(.el-card__header) { padding:12px 16px; }
.panel-title { font-size:14px; font-weight:600; }
.incidents { max-height:420px; overflow-y:auto; }
.incident { border:1px solid #e8edf3; border-radius:8px; padding:12px 14px; margin-bottom:10px; background:#fafbfd; }
.inc-head { display:flex; justify-content:space-between; align-items:center; }
.inc-title { font-weight:600; font-size:14px; }
.inc-body { margin-top:8px; }
.inc-row { font-size:13px; color:#606266; line-height:1.7; }
.inc-row.advice { color:#67c23a; }
.inc-label { color:#909399; }
.inc-alerts { margin-top:4px; }
.foot { display:flex; align-items:center; gap:8px; font-size:12px; color:#909399; margin-top:16px; padding-top:12px; border-top:1px solid #e8edf3; }
.spacer { flex:1; }
/* ChatOps */
.chat-box { height:360px; overflow-y:auto; border:1px solid #e8edf3; border-radius:8px; padding:12px; background:#fafbfd; }
.msg-user { display:flex; justify-content:flex-end; margin:8px 0; }
.msg-bot { display:flex; justify-content:flex-start; margin:8px 0; }
.msg-bubble { max-width:82%; border-radius:10px; padding:8px 12px; }
.msg-user .msg-bubble { background:#409eff; color:#fff; }
.msg-bot .msg-bubble { background:#fff; border:1px solid #e8edf3; }
.msg-text { margin:0; font-family:inherit; font-size:13px; white-space:pre-wrap; word-break:break-word; }
.msg-model { font-size:11px; color:#909399; margin-top:4px; border-top:1px dashed #e8edf3; padding-top:3px; }
.quick-asks { display:flex; flex-wrap:wrap; gap:8px; margin-top:10px; }
</style>
