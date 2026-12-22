<template>
  <div>
    <div class="page-header">
      <div>
        <h2>服务拓扑与关联分析</h2>
        <div class="subtitle">
          全资源关联图 · 健康状态着色 · 点节点看运维详情 · 变更实时推送
        </div>
      </div>
      <div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap">
        <el-select v-model="ns" style="width:200px" @change="onNsChange">
          <el-option label="全部命名空间" value="" />
          <el-option v-for="n in namespaces" :key="n" :label="n" :value="n" />
        </el-select>
        <el-tooltip :content="liveTip" placement="bottom">
          <span class="live-badge" :class="liveClass">
            <i class="dot"></i>{{ liveText }}
          </span>
        </el-tooltip>
        <el-button type="primary" :loading="loading" @click="load">刷新拓扑</el-button>
        <el-button @click="exportDoc">导出架构说明</el-button>
      </div>
    </div>

    <!-- 健康概览 -->
    <div class="stat-row" v-if="topo.summary">
      <div class="stat-item clickable" style="--bar:#3b82f6" @click="quickFilter('all')">
        <span class="stat-num" style="color:#1e293b">{{ topo.nodes.length }}</span>
        <span class="stat-label">资源总数</span>
      </div>
      <div class="stat-item clickable" style="--bar:#22c55e" @click="quickFilter('healthy')">
        <span class="stat-num" style="color:#16a34a">{{ healthCount('healthy') }}</span>
        <span class="stat-label">健康</span>
      </div>
      <div class="stat-item clickable" style="--bar:#f59e0b" @click="quickFilter('warning')">
        <span class="stat-num" style="color:#d97706">{{ healthCount('warning') }}</span>
        <span class="stat-label">告警</span>
      </div>
      <div class="stat-item clickable" style="--bar:#ef4444" @click="quickFilter('critical')">
        <span class="stat-num" style="color:#dc2626">{{ healthCount('critical') }}</span>
        <span class="stat-label">严重</span>
      </div>
      <div class="stat-item clickable" style="--bar:#94a3b8" @click="quickFilter('unknown')">
        <span class="stat-num" style="color:#64748b">{{ healthCount('unknown') }}</span>
        <span class="stat-label">未知</span>
      </div>
      <div class="stat-item" style="--bar:#8b5cf6;min-width:150px">
        <span class="stat-num" style="color:#1e293b;font-size:20px">{{ generatedAt || '-' }}</span>
        <span class="stat-label">最近更新</span>
      </div>
    </div>

    <!-- 问题清单 -->
    <div class="table-card" v-if="problems.length">
      <h3>
        <span style="color:#F56C6C">⚠ 需要关注（{{ problems.length }}）</span>
        <span style="font-size:12px;color:#909399;font-weight:normal;margin-left:8px">
          点击可直接打开该资源的运维详情
        </span>
      </h3>
      <el-table :data="problems" size="small" stripe max-height="220" @row-click="openDetail">
        <el-table-column prop="kind" label="类型" width="110">
          <template #default="{row}">
            <el-tag size="small" effect="plain" :color="kindColor(row.kind)" style="color:#fff;border:none">
              {{ kindLabel(row.kind) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="namespace" label="命名空间" width="110" />
        <el-table-column prop="name" label="名称" width="220" show-overflow-tooltip />
        <el-table-column prop="statusText" label="状态" width="140">
          <template #default="{row}">
            <el-tag size="small" :type="statusTagType(row.status)" effect="dark">{{ row.statusText }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="reason" label="问题原因" min-width="280" show-overflow-tooltip />
        <el-table-column label="操作" width="80">
          <template #default="{row}">
            <el-button size="small" link type="primary" @click.stop="openDetail(row)">详情</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <!-- 架构图 -->
    <div class="table-card">
      <div style="display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:10px">
        <h3 style="margin:0">集群关联图（入口 → 服务 → 工作负载 → Pod → 节点；灰色虚线为配置/存储挂载）</h3>
        <div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap">
          <el-input v-model="search" placeholder="搜索名称/用途" clearable style="width:180px" />
          <el-select v-model="kindFilter" multiple collapse-tags collapse-tags-tooltip placeholder="资源类型"
            style="width:200px">
            <el-option v-for="k in legendKinds" :key="k" :label="kindLabel(k)" :value="k" />
          </el-select>
          <el-select v-model="relFilter" multiple collapse-tags collapse-tags-tooltip placeholder="关系类型"
            style="width:190px">
            <el-option v-for="(label, rel) in REL_LABELS" :key="rel" :label="label" :value="rel" />
          </el-select>
          <el-switch v-model="onlyProblems" active-text="仅显示异常" />
          <el-button-group>
            <el-button size="small" @click="fitWidth">适应宽度</el-button>
            <el-button size="small" @click="setZoom(zoom - 0.15)">－</el-button>
            <el-button size="small" @click="setZoom(zoom + 0.15)">＋</el-button>
          </el-button-group>
          <span style="font-size:12px;color:#909399">{{ Math.round(zoom * 100) }}%</span>
        </div>
      </div>

      <el-alert v-if="!loading && (!topo.nodes || topo.nodes.length === 0)" type="info" :closable="false"
        title="该命名空间暂无可绘制的资源" style="margin-top:10px" />
      <div v-else ref="svgWrapRef" class="svg-wrap">
        <svg :width="svgWidth * zoom" :height="svgHeight * zoom"
          :viewBox="`0 0 ${svgWidth} ${svgHeight}`" style="background:#f8fafc">
          <!-- 箭头标记：按关系类型着色 -->
          <defs>
            <marker v-for="(c, r) in REL_COLORS" :id="'arw-' + r" :key="r" viewBox="0 0 10 10"
              refX="8.5" refY="5" markerWidth="5.5" markerHeight="5.5" orient="auto">
              <path d="M 0 1 L 9 5 L 0 9 z" :fill="c" />
            </marker>
            <!-- 画布网格底纹 -->
            <pattern id="topoGrid" width="24" height="24" patternUnits="userSpaceOnUse">
              <circle cx="1.2" cy="1.2" r="1.2" fill="#dbe3ee" />
            </pattern>
          </defs>
          <rect width="100%" height="100%" fill="url(#topoGrid)" />
          <!-- 列标题（只渲染有节点的层） -->
          <g v-for="(c, i) in layerHeaders" :key="'h' + i">
            <text :x="c.x" y="18" font-size="12.5" font-weight="bold" fill="#475569">{{ c.label }}</text>
            <text :x="c.x" y="31" font-size="10" fill="#94a3b8">{{ c.kinds.map(kindLabel).join(' / ') }}</text>
            <line :x1="c.x" :y1="38" :x2="c.x" :y2="svgHeight - 8" stroke="#e2e8f0" stroke-width="1"
              stroke-dasharray="3,4" />
          </g>
          <!-- 连线 -->
          <path v-for="e in drawnEdges" :key="e.key" :d="e.d" fill="none" :stroke="relColor(e.rel)"
            :stroke-width="relWidth(e.rel)" :stroke-dasharray="relDash(e.rel)"
            :marker-end="'url(#arw-' + e.rel + ')'" stroke-linecap="round"
            :opacity="edgeOpacity(e)">
            <title>{{ relLabel(e.rel) }}</title>
          </path>
          <!-- 节点 -->
          <g v-for="nd in drawnNodes" :key="nd.id" :transform="'translate(' + nd.x + ',' + nd.y + ')'"
            @mouseenter="hoverId = nd.id" @mouseleave="hoverId = ''" @click="openDetail(nd)" style="cursor:pointer">
            <title>{{ nd.purpose }}{{ nd.reason ? '｜' + nd.reason : '' }}</title>
            <!-- 悬浮阴影 -->
            <rect x="3" y="4" :width="nodeW" height="nodeH" rx="10" fill="rgba(15,23,42,.10)" />
            <rect :width="nodeW" height="nodeH" rx="10" :fill="statusBg(nd.status)" :stroke="statusColor(nd.status)"
              :stroke-width="nd.status === 'critical' ? 2 : 1.2"
              :opacity="hoverId && hoverId !== nd.id && !isNeighborNode(nd.id) ? 0.18 : 1" />
            <rect x="0" y="0" width="4" :height="nodeH" rx="2" :fill="kindColor(nd.kind)" />
            <!-- 类型徽章 -->
            <circle cx="17" cy="nodeH/2" r="9" :fill="kindColor(nd.kind)" opacity="0.14" />
            <text x="17" :y="nodeH/2 + 4.5" font-size="10" font-weight="bold" text-anchor="middle"
              :fill="kindColor(nd.kind)">{{ kindIcon(nd.kind) }}</text>
            <!-- 名称与状态 -->
            <text x="32" y="16" font-size="12" font-weight="bold" fill="#303133">{{ trunc(nd.name, 16) }}</text>
            <rect x="32" y="21" width="8" height="8" rx="4" :fill="statusColor(nd.status)" />
            <text x="44" y="29" font-size="10" :fill="statusColor(nd.status)" font-weight="600">
              {{ trunc(nd.statusText, 11) }}
            </text>
            <text x="32" y="41" font-size="10" fill="#909399">{{ trunc(nd.detail, 23) }}</text>
            <circle v-if="nd.status === 'critical'" cx="7" cy="7" r="3" fill="#F56C6C">
              <animate attributeName="opacity" values="1;0.2;1" dur="1.2s" repeatCount="indefinite" />
            </circle>
          </g>
        </svg>
      </div>
      <div class="legend">
        <span v-for="k in legendKinds" :key="k" class="legend-item">
          <i :style="{ background: kindColor(k) }"></i>{{ kindLabel(k) }}
        </span>
        <span class="legend-sep"></span>
        <span v-for="s in statusList" :key="s" class="legend-item">
          <i class="ring" :style="{ borderColor: statusColor(s) }"></i>{{ statusLabel(s) }}
        </span>
      </div>
      <div class="legend">
        <span class="legend-title">关系</span>
        <span v-for="(label, rel) in REL_LABELS" :key="rel" class="legend-item">
          <svg width="24" height="8">
            <line x1="1" y1="4" x2="23" y2="4" :stroke="relColor(rel)" :stroke-dasharray="relDash(rel)"
              stroke-width="1.6" stroke-linecap="round" />
            <path d="M 17 1 L 23 4 L 17 7 z" :fill="relColor(rel)" />
          </svg>
          {{ label }}
        </span>
      </div>
    </div>

    <!-- 资源明细表 -->
    <div class="table-card">
      <div style="display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:8px">
        <h3 style="margin:0">资源明细（{{ filteredNodes.length }} 个）</h3>
        <div style="display:flex;gap:8px;align-items:center">
          <el-input v-model="search" placeholder="搜索名称/用途" clearable style="width:200px" />
          <el-switch v-model="onlyProblems" active-text="仅显示异常" />
        </div>
      </div>
      <el-table :data="filteredNodes" size="small" stripe style="margin-top:8px" max-height="560">
        <el-table-column prop="kind" label="类型" width="110">
          <template #default="{row}">
            <el-tag size="small" effect="plain" :color="kindColor(row.kind)" style="color:#fff;border:none">
              {{ kindLabel(row.kind) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="namespace" label="命名空间" width="110" />
        <el-table-column prop="name" label="名称" width="230" show-overflow-tooltip />
        <el-table-column label="状态" width="150">
          <template #default="{row}">
            <el-tooltip v-if="row.reason" :content="row.reason" placement="top">
              <el-tag size="small" :type="statusTagType(row.status)" effect="dark">{{ row.statusText }}</el-tag>
            </el-tooltip>
            <el-tag v-else size="small" :type="statusTagType(row.status)" effect="plain">{{ row.statusText }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="purpose" label="用途说明" min-width="240" show-overflow-tooltip />
        <el-table-column prop="detail" label="关键信息" min-width="220" show-overflow-tooltip />
        <el-table-column label="关联" width="70">
          <template #default="{row}">
            <el-button size="small" link type="primary" @click="showDeps(row)">关系</el-button>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="220">
          <template #default="{row}">
            <el-button size="small" link type="primary" @click="openDetail(row)">详情</el-button>
            <el-button size="small" link type="primary" v-if="row.kind === 'pod'"
              @click="openLogs(row)">日志</el-button>
            <el-button size="small" link type="warning" v-if="isWorkload(row.kind)"
              @click="restart(row)">重启</el-button>
            <el-button size="small" link type="warning" v-if="deletable(row)" @click="openDeletePreview(row)">
              删除分析
            </el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <!-- ============ 运维详情抽屉 ============ -->
    <el-drawer v-model="drawer" size="560px" :with-header="false" destroy-on-close>
      <div v-if="detail" class="detail-wrap">
        <div class="detail-head">
          <el-tag size="small" effect="plain" :color="kindColor(detail.kind)" style="color:#fff;border:none">
            {{ detail.kindName }}
          </el-tag>
          <span class="detail-name">{{ detail.name }}</span>
          <el-tag size="small" :type="statusTagType(detail.status)" effect="dark">{{ detail.statusText }}</el-tag>
          <el-button link style="margin-left:auto" @click="drawer = false">关闭</el-button>
        </div>
        <div class="detail-purpose">{{ detail.purpose }}</div>
        <el-alert v-if="detail.reason" type="error" :closable="false" show-icon :title="detail.reason"
          style="margin-bottom:10px" />
        <div class="detail-badges" v-if="detail.badges && detail.badges.length">
          <el-tag v-for="b in detail.badges" :key="b" size="small" type="info" effect="plain">{{ b }}</el-tag>
        </div>

        <el-collapse v-model="activePanels">
          <el-collapse-item title="概要" name="summary">
            <el-descriptions :column="1" border size="small">
              <el-descriptions-item v-for="s in detail.summary" :key="s.label" :label="s.label">
                <span :style="{ color: s.warn ? '#F56C6C' : '' }">{{ s.value }}</span>
              </el-descriptions-item>
            </el-descriptions>
          </el-collapse-item>

          <el-collapse-item title="规格 / 容器" name="spec">
            <el-descriptions v-if="detail.spec && detail.spec.length" :column="1" border size="small">
              <el-descriptions-item v-for="s in detail.spec" :key="s.label" :label="s.label">{{ s.value }}</el-descriptions-item>
            </el-descriptions>
            <el-table v-if="detail.containers && detail.containers.length" :data="detail.containers"
              size="small" border style="margin-top:8px">
              <el-table-column prop="name" label="容器" width="110" />
              <el-table-column label="镜像" min-width="170">
                <template #default="{row}">
                  {{ row.image }}<el-tag size="small" type="info" effect="plain" style="margin-left:4px">{{ row.tag }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column label="就绪" width="60">
                <template #default="{row}">
                  <el-tag size="small" :type="row.ready ? 'success' : 'danger'" effect="plain">
                    {{ row.ready ? '是' : '否' }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column prop="restarts" label="重启" width="60" />
              <el-table-column prop="state" label="状态" width="110" show-overflow-tooltip />
              <el-table-column label="requests / limits" min-width="180">
                <template #default="{row}">
                  <div>{{ qmap(row.requests) }}</div>
                  <div style="color:#909399">{{ qmap(row.limits) }}</div>
                </template>
              </el-table-column>
            </el-table>
          </el-collapse-item>

          <el-collapse-item title="状态条件" name="cond" v-if="detail.conditions && detail.conditions.length">
            <el-table :data="detail.conditions" size="small" border>
              <el-table-column prop="type" label="条件" width="140" />
              <el-table-column prop="status" label="状态" width="80" />
              <el-table-column prop="reason" label="原因" width="140" />
              <el-table-column prop="message" label="描述" min-width="200" show-overflow-tooltip />
            </el-table>
          </el-collapse-item>

          <el-collapse-item title="事件" name="events">
            <el-table v-if="detail.events && detail.events.length" :data="detail.events" size="small" border
              max-height="260">
              <el-table-column prop="type" label="类型" width="70">
                <template #default="{row}">
                  <el-tag size="small" :type="row.type === 'Warning' ? 'danger' : 'success'" effect="plain">
                    {{ row.type === 'Warning' ? '警告' : '正常' }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column prop="reason" label="原因" width="150" show-overflow-tooltip />
              <el-table-column prop="count" label="次数" width="60" />
              <el-table-column prop="last" label="最近" width="150" />
              <el-table-column prop="message" label="描述" min-width="180" show-overflow-tooltip />
            </el-table>
            <el-empty v-else description="暂无事件" :image-size="60" />
          </el-collapse-item>

          <el-collapse-item title="关联对象" name="rel" v-if="detail.relations && detail.relations.length">
            <el-table :data="detail.relations" size="small" border>
              <el-table-column prop="rel" label="关系" width="120" />
              <el-table-column prop="dir" label="方向" width="60" />
              <el-table-column prop="kind" label="类型" width="110" />
              <el-table-column label="对象" min-width="200">
                <template #default="{row}">
                  <el-button size="small" link type="primary" @click="openRelation(row)">
                    {{ row.ns ? row.ns + '/' : '' }}{{ row.name }}
                  </el-button>
                </template>
              </el-table-column>
            </el-table>
          </el-collapse-item>

          <el-collapse-item title="YAML" name="yaml">
            <pre class="yaml-box">{{ detail.yaml || '（无）' }}</pre>
          </el-collapse-item>
        </el-collapse>

        <div class="detail-actions">
          <el-button size="small" v-if="detail.kind === 'pod'" @click="openLogs(detail)">查看日志</el-button>
          <el-button size="small" type="warning" v-if="isWorkload(detail.kind)" @click="restart(detail)">
            滚动重启
          </el-button>
          <el-button size="small" type="danger" plain v-if="deletable(detail)"
            @click="openDeletePreview(detail)">删除影响分析</el-button>
        </div>
      </div>
      <div v-else class="detail-loading">
        <el-skeleton :rows="8" animated />
      </div>
    </el-drawer>

    <!-- 关系弹窗 -->
    <el-dialog v-model="depDialog" :title="'关联关系：' + depTarget.name" width="620px">
      <el-descriptions :column="1" border size="small">
        <el-descriptions-item label="用途">{{ depTarget.purpose }}</el-descriptions-item>
      </el-descriptions>
      <el-table :data="depRows" size="small" stripe style="margin-top:10px">
        <el-table-column prop="rel" label="关系" width="140">
          <template #default="{row}">{{ relLabel(row.rel) }}</template>
        </el-table-column>
        <el-table-column prop="dir" label="方向" width="90">
          <template #default="{row}">
            <el-tag size="small" :type="row.dir === '→' ? 'success' : 'warning'" effect="plain">{{ row.dir }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="对象" min-width="220">
          <template #default="{row}">
            <el-tag size="small" effect="plain" style="margin-right:6px">{{ kindLabel(nodeKind(row.id)) }}</el-tag>
            {{ nodeName(row.id) }}
          </template>
        </el-table-column>
      </el-table>
    </el-dialog>

    <!-- 日志弹窗 -->
    <el-dialog v-model="logDialog" :title="'Pod 日志 · ' + logTarget.name" width="900px" top="5vh">
      <div style="display:flex;gap:8px;align-items:center;margin-bottom:8px">
        <el-input v-model="logTail" size="small" style="width:120px">
          <template #prepend>行数</template>
        </el-input>
        <el-button size="small" @click="fetchLogs">刷新</el-button>
      </div>
      <pre class="log-box">{{ logText || '（暂无日志）' }}</pre>
    </el-dialog>

    <!-- 删除预览弹窗 -->
    <el-dialog v-model="delDialog" title="删除影响分析与级联删除" width="760px" :close-on-click-modal="false">
      <div v-if="delPreview.target">
        <el-alert type="warning" :closable="false" show-icon style="margin-bottom:10px"
          :title="'删除目标：' + kindLabel(kindOf(delPreview.target.kind)) + ' ' + delPreview.target.namespace + '/' + delPreview.target.name" />
        <el-alert v-for="(w, i) in delPreview.warnings" :key="i" type="error" :closable="false" show-icon style="margin-bottom:8px"
          :title="w" />

        <el-checkbox-group v-model="selectedRes">
          <template v-if="delPreview.cascades.length">
            <h4 style="margin:10px 0 6px;color:#F56C6C">随删除目标一起删除（强关联，建议勾选）</h4>
            <div v-for="(r, i) in delPreview.cascades" :key="'c' + i" class="del-item">
              <el-checkbox :label="resKey(r)">{{ kindLabel(kindOf(r.kind)) }}：{{ r.namespace }}/{{ r.name }}</el-checkbox>
              <span class="del-reason">{{ r.reason }} {{ r.note || '' }}</span>
            </div>
          </template>
          <template v-if="delPreview.linked.length">
            <h4 style="margin:10px 0 6px;color:#E6A23C">同链路资源（是否一起删除请确认）</h4>
            <div v-for="(r, i) in delPreview.linked" :key="'l' + i" class="del-item">
              <el-checkbox :label="resKey(r)">{{ kindLabel(kindOf(r.kind)) }}：{{ r.namespace }}/{{ r.name }}</el-checkbox>
              <span class="del-reason">{{ r.reason }} {{ r.note || '' }}</span>
            </div>
          </template>
          <template v-if="delPreview.optional.length">
            <h4 style="margin:10px 0 6px;color:#909399">共享配置/存储（默认不删，可能被其他服务使用）</h4>
            <div v-for="(r, i) in delPreview.optional" :key="'o' + i" class="del-item">
              <el-checkbox :label="resKey(r)">{{ kindLabel(kindOf(r.kind)) }}：{{ r.namespace }}/{{ r.name }}</el-checkbox>
              <span class="del-reason">{{ r.reason }} {{ r.note || '' }}</span>
            </div>
          </template>
        </el-checkbox-group>
        <el-alert v-if="!delPreview.cascades.length && !delPreview.linked.length && !delPreview.optional.length"
          type="success" :closable="false" style="margin-top:8px" title="未发现关联资源，可单独删除" />
      </div>

      <template #footer>
        <div style="display:flex;justify-content:space-between;width:100%">
          <el-button type="warning" plain @click="selectAllRes">全选关联资源（连相关服务一起删）</el-button>
          <div>
            <el-button @click="delDialog = false">取消</el-button>
            <el-button type="danger" :loading="deleting" @click="doDelete">确认删除（{{ selectedRes.length + 1 }} 项）</el-button>
          </div>
        </div>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import api from '../api'

const route = useRoute()
const router = useRouter()
const ns = ref('')
const namespaces = ref([])
const topo = ref({ nodes: [], edges: [], summary: {}, health: {}, problems: [] })
const loading = ref(false)
const search = ref('')
const hoverId = ref('')
const kindFilter = ref([])
const relFilter = ref([])
const onlyProblems = ref(false)
const generatedAt = ref('')

// 实时推送状态
const liveState = ref('connecting') // connecting / live / polling / closed
const liveText = computed(() => ({
  connecting: '连接中', live: '实时推送已连接', polling: '轮询模式', closed: '推送已断开'
})[liveState.value])
const liveTip = computed(() => ({
  connecting: '正在建立 WebSocket 实时推送连接…',
  live: 'WebSocket 已连接：集群对象发生变更时拓扑会自动刷新',
  polling: 'WebSocket 不可用，已降级为每 15 秒自动轮询',
  closed: 'WebSocket 已断开，正在重连'
})[liveState.value])
const liveClass = computed(() => 'live-' + liveState.value)

// 删除预览状态
const delDialog = ref(false)
const delPreview = ref({})
const selectedRes = ref([])
const deleting = ref(false)
// 关系弹窗
const depDialog = ref(false)
const depTarget = ref({})
// 详情抽屉
const drawer = ref(false)
const detail = ref(null)
const activePanels = ref(['summary', 'spec'])
// 日志弹窗
const logDialog = ref(false)
const logTarget = ref({})
const logText = ref('')
const logTail = ref('200')

// ---------------- 常量映射 ----------------
const KIND_COLORS = {
  ingress: '#9B59B6', service: '#E6A23C', deployment: '#409EFF', statefulset: '#3E8ED0',
  daemonset: '#5470C6', pod: '#67C23A', node: '#909399', cert: '#F56C6C',
  secret: '#B37FEB', configmap: '#8C9EAE', pvc: '#13C2C2', storageclass: '#409EFF'
}
const KIND_LABELS = {
  ingress: 'Ingress', service: 'Service', deployment: 'Deployment', statefulset: 'StatefulSet',
  daemonset: 'DaemonSet', pod: 'Pod', node: 'Node', cert: 'TLS证书', secret: 'Secret',
  configmap: 'ConfigMap', pvc: 'PVC', storageclass: 'StorageClass'
}
const STATUS_COLORS = { healthy: '#67C23A', warning: '#E6A23C', critical: '#F56C6C', unknown: '#909399' }
const STATUS_LABELS = { healthy: '健康', warning: '告警', critical: '严重', unknown: '未知' }
const REL_COLORS = {
  creates: '#409EFF', selector: '#E6A23C', backend: '#9B59B6', tls: '#F56C6C',
  mount: '#909399', env: '#909399', storage: '#13C2C2', schedule: '#67C23A', provision: '#13C2C2'
}
const REL_LABELS = {
  creates: '创建/管理', selector: 'Service 选中', backend: 'Ingress 后端', tls: 'TLS 证书引用',
  mount: '挂载配置', env: '环境变量引用', storage: '持久存储', schedule: '调度到节点', provision: '存储供应'
}
const KIND_TO_GVR = {
  deployment: 'deployments', statefulset: 'statefulsets', daemonset: 'daemonsets', pod: 'pods',
  service: 'services', ingress: 'ingresses', configmap: 'configmaps', secret: 'secrets',
  cert: 'secrets', pvc: 'persistentvolumeclaims', storageclass: 'storageclasses', node: 'nodes'
}

const kindColor = (k) => KIND_COLORS[k] || '#909399'
const kindIcon = (k) => ({
  ingress: '⇥', service: 'S', deployment: 'D', statefulset: 'S', daemonset: 'A',
  pod: 'P', node: 'N', cert: 'C', secret: 'K', configmap: 'M', pvc: 'V', storageclass: 'SC'
}[k] || '?')
const kindLabel = (k) => KIND_LABELS[k] || k
const statusColor = (s) => STATUS_COLORS[s] || '#909399'
const statusLabel = (s) => STATUS_LABELS[s] || s
const statusTagType = (s) => ({ healthy: 'success', warning: 'warning', critical: 'danger', unknown: 'info' }[s] || 'info')
const statusBg = (s) => ({
  healthy: '#f7fbf3', warning: '#fdf8ef', critical: '#fef3f2', unknown: '#f7f8fa'
}[s] || '#fff')
const relColor = (r) => REL_COLORS[r] || '#C0C4CC'
const relLabel = (r) => REL_LABELS[r] || r
const relDash = (r) => (['mount', 'env', 'storage', 'provision'].includes(r) ? '5,4' : '')
const relWidth = (r) => (['mount', 'env', 'storage', 'provision'].includes(r) ? 1.2 : 1.7)
const legendKinds = ['ingress', 'service', 'deployment', 'statefulset', 'daemonset', 'pod', 'node', 'cert', 'configmap', 'secret', 'pvc', 'storageclass']
const statusList = ['healthy', 'warning', 'critical', 'unknown']
const isWorkload = (k) => ['deployment', 'statefulset', 'daemonset'].includes(k)
const trunc = (s, n) => (s || '').length > n ? s.slice(0, n) + '…' : (s || '')
const qmap = (m) => {
  if (!m || !Object.keys(m).length) return '-'
  return Object.keys(m).map(k => k + '=' + m[k]).join('  ')
}

// ---------------- 数据加载 ----------------
async function load() {
  loading.value = true
  try {
    const r = await api.get('/topology' + (ns.value ? '?namespace=' + ns.value : ''), { timeout: 120000 })
    topo.value = r
    generatedAt.value = r.generatedAt ? new Date(r.generatedAt).toLocaleTimeString() : ''
  } catch (e) {
    ElMessage.error('加载拓扑失败: ' + (e.message || e))
  } finally {
    loading.value = false
  }
}

function onNsChange() {
  // 同步到 URL，便于分享/收藏指定命名空间的视图
  router.replace({ path: route.path, query: ns.value ? { namespace: ns.value } : {} })
  load()
  connectWatch()
}

const healthCount = (s) => (topo.value.health || {})[s] || 0

const problems = computed(() => topo.value.problems || [])

// quickFilter 点击健康卡片快速筛选
function quickFilter(level) {
  onlyProblems.value = level !== 'all' && level !== 'healthy'
  if (level === 'healthy') {
    onlyProblems.value = false
    kindFilter.value = []
  }
  if (level !== 'all' && level !== 'healthy') {
    ElMessage.info(`已筛选：${statusLabel(level)} 的资源（仅显示异常已开启）`)
  }
}

const filteredNodes = computed(() => {
  const q = search.value.toLowerCase()
  return (topo.value.nodes || []).filter(n => {
    if (kindFilter.value.length && !kindFilter.value.includes(n.kind)) return false
    if (onlyProblems.value && !['warning', 'critical'].includes(n.status)) return false
    if (!q) return true
    return n.name.toLowerCase().includes(q) || (n.purpose || '').includes(search.value) ||
      (n.statusText || '').includes(search.value)
  })
})

// ---------------- SVG 布局 ----------------
const nodeW = 210
const nodeH = 46
const gapY = 24          // 行间隙：跨层走线的水平通道
const colGap = 250
const NODE_TOP = 46      // 首行节点顶部
const ROW_STEP = nodeH + gapY
// 按「层级」分列（同一层的资源并排一列），并自动压缩空层，避免连线跨越大片空白
const LAYERS = [
  { key: 'ingress', label: '入口', kinds: ['ingress'] },
  { key: 'service', label: '服务', kinds: ['service'] },
  { key: 'workload', label: '工作负载', kinds: ['deployment', 'statefulset', 'daemonset'] },
  { key: 'pod', label: 'Pod', kinds: ['pod'] },
  { key: 'node', label: '节点', kinds: ['node'] },
  { key: 'config', label: '配置与证书', kinds: ['configmap', 'secret', 'cert'] },
  { key: 'storage', label: '存储', kinds: ['pvc'] },
  { key: 'sc', label: 'StorageClass', kinds: ['storageclass'] }
]
const layerOf = (kind) => LAYERS.findIndex(l => l.kinds.includes(kind))
const idKind = (id) => (id || '').split('/')[0]

// drawnNodes 分层 + 重心排序（barycenter）：
// 让每个节点的纵向位置靠近它在上一层的「上游」，连线交叉次数会明显下降。
const drawnNodes = computed(() => {
  const byLayer = {}
  for (const n of filteredNodes.value) {
    const l = layerOf(n.kind)
    if (l < 0) continue
    ;(byLayer[l] = byLayer[l] || []).push(n)
  }
  const layers = Object.keys(byLayer).map(Number).sort((a, b) => a - b)
  if (!layers.length) return []

  // 上游索引：边只会从左层指向右层
  const parents = {}
  for (const e of topo.value.edges || []) {
    const lf = layerOf(idKind(e.from)), lt = layerOf(idKind(e.to))
    if (lf < 0 || lt < 0 || lf >= lt) continue
    ;(parents[e.to] = parents[e.to] || []).push(e.from)
  }

  const rowOf = {}
  const syncRows = () => { for (const l of layers) byLayer[l].forEach((n, i) => { rowOf[n.id] = i }) }
  syncRows()

  // 多轮扫描，每轮按上游平均位置重排本层
  for (let sweep = 0; sweep < 4; sweep++) {
    for (const l of layers) {
      const arr = byLayer[l]
      const scored = arr.map((n, i) => {
        const ps = parents[n.id] || []
        let sum = 0, cnt = 0
        for (const p of ps) {
          if (rowOf[p] !== undefined) { sum += rowOf[p]; cnt++ }
        }
        // 没有上游的节点保持原位，避免整层乱跳
        return { n, key: cnt ? sum / cnt : (rowOf[n.id] ?? i), i }
      })
      scored.sort((a, b) => (a.key - b.key) || (a.i - b.i))
      byLayer[l] = scored.map(s => s.n)
      syncRows()
    }
  }

  // 压缩空层：只给有节点的层分配画布坐标
  const out = []
  layers.forEach((l, colIdx) => {
    byLayer[l].forEach((n, i) => {
      n.x = 20 + colIdx * colGap
      n.y = NODE_TOP + i * ROW_STEP
      out.push(n)
    })
  })
  return out
})

// layerHeaders 列标题（只渲染有节点的层）
const layerHeaders = computed(() => {
  const present = {}
  for (const n of filteredNodes.value) {
    const l = layerOf(n.kind)
    if (l < 0) continue
    ;(present[l] = present[l] || new Set()).add(n.kind)
  }
  const layers = Object.keys(present).map(Number).sort((a, b) => a - b)
  return layers.map((l, i) => ({
    x: 20 + i * colGap,
    label: LAYERS[l].label,
    kinds: Array.from(present[l])
  }))
})
const svgHeight = computed(() => {
  const counts = {}
  for (const n of topo.value.nodes || []) {
    const l = layerOf(n.kind)
    if (l < 0) continue
    counts[l] = (counts[l] || 0) + 1
  }
  const maxRows = Math.max(1, ...Object.values(counts))
  return NODE_TOP + maxRows * ROW_STEP + 18
})
const svgWidth = computed(() => Math.max(1, layerHeaders.value.length) * colGap + 40)
// 缩放：适应宽度 / 手动放大缩小
const zoom = ref(1)
const svgWrapRef = ref(null)
function setZoom(z) {
  zoom.value = Math.min(1.8, Math.max(0.3, Math.round(z * 100) / 100))
}
function fitWidth() {
  const el = svgWrapRef.value
  if (!el) return
  const w = (el.clientWidth || 1200) - 6
  setZoom(w / svgWidth.value)
}
const posOf = computed(() => {
  const m = {}
  for (const n of drawnNodes.value) m[n.id] = n
  return m
})

// drawnEdges 正交走线（正交布线）：
//   · 所有列共用同一套行网格，节点框之间天然留有「行间隙」通道
//   · 相邻层：源框右侧 → 走廊竖降 → 目标框左侧（L 形，圆角）
//   · 跨层  ：先落进「行间隙通道」水平走线，再抬升进入目标
//     这样任何一条线都不会从节点框上横穿过去，视觉上像电路图一样规整
//   · 同源/同目标的线分配不同走廊道次与纵向错位，互不重叠
const drawnEdges = computed(() => {
  const pos = posOf.value
  const edges = (topo.value.edges || []).filter(e => pos[e.from] && pos[e.to])
    .filter(e => !relFilter.value.length || relFilter.value.includes(e.rel))
  // 稳定排序：先按起点行，再按终点行，保证道次分配可复现
  const sorted = edges.slice().sort((a, b) => {
    const ya = pos[a.from].y, yb = pos[b.from].y
    if (ya !== yb) return ya - yb
    const ta = pos[a.to].y, tb = pos[b.to].y
    if (ta !== tb) return ta - tb
    return a.rel < b.rel ? -1 : a.rel > b.rel ? 1 : 0
  })

  // 统计每个节点的入/出线数量，用于「扇形收口」展开
  const tgtCount = {}, srcCount = {}
  for (const e of sorted) {
    tgtCount[e.to] = (tgtCount[e.to] || 0) + 1
    srcCount[e.from] = (srcCount[e.from] || 0) + 1
  }
  const tgtIdx = {}, srcIdx = {}
  const laneUse = {}   // 行间隙通道 → 已用道次
  const out = []
  for (const e of sorted) {
    const a = pos[e.from], b = pos[e.to]
    const rowA = Math.round((a.y - NODE_TOP) / ROW_STEP)
    const rowB = Math.round((b.y - NODE_TOP) / ROW_STEP)
    const skip = Math.max(0, layerOf(idKind(e.to)) - layerOf(idKind(e.from)))

    const x1 = a.x + nodeW
    const x2 = b.x - 4

    // 目标端：多条线在目标框左边沿上下展开，像母线一样收口
    const nIn = tgtCount[e.to]
    const i = (tgtIdx[e.to] = (tgtIdx[e.to] ?? -1) + 1)
    const inSpread = Math.min(22, (nIn - 1) * 2.5)
    const inOff = nIn > 1 ? -inSpread / 2 + i * (inSpread / (nIn - 1)) : 0
    const y2 = b.y + nodeH / 2 + inOff

    // 源端走廊道次：同一源的多条线错开竖直位置
    const nOut = srcCount[e.from]
    const j = (srcIdx[e.from] = (srcIdx[e.from] ?? -1) + 1)
    const outSpread = Math.min(18, (nOut - 1) * 5)
    const outOff = nOut > 1 ? -outSpread / 2 + j * (outSpread / (nOut - 1)) : 0
    const xm = x1 + 13 + outOff

    let pts
    if (skip <= 1) {
      // 相邻层：L 形，走廊内竖降
      pts = [{ x: x1, y: a.y + nodeH / 2 }, { x: xm, y: a.y + nodeH / 2 }, { x: xm, y: y2 }, { x: x2, y: y2 }]
    } else {
      // 跨层：落进行间隙通道，水平走线后再抬升进目标
      const rowMin = Math.min(rowA, rowB)
      const xm2 = x2 - 12
      const lane = (laneUse[rowMin] = (laneUse[rowMin] ?? -1) + 1) % 6
      const yLane = NODE_TOP + rowMin * ROW_STEP + nodeH + gapY / 2 + (lane - 2.5) * (gapY / 6)
      pts = [
        { x: x1, y: a.y + nodeH / 2 },
        { x: xm, y: a.y + nodeH / 2 },
        { x: xm, y: yLane },
        { x: xm2, y: yLane },
        { x: xm2, y: y2 },
        { x: x2, y: y2 }
      ]
    }
    out.push({ ...e, skip, key: e.from + '>' + e.to + ':' + e.rel, d: roundedPath(pts, 6) })
  }
  return out
})

// roundedPath 把折线转成带圆角的路径
function roundedPath(pts, r = 6) {
  if (!pts.length) return ''
  let d = `M ${pts[0].x} ${pts[0].y}`
  for (let i = 1; i < pts.length - 1; i++) {
    const p = pts[i], a = pts[i - 1], b = pts[i + 1]
    const v1x = p.x - a.x, v1y = p.y - a.y
    const v2x = b.x - p.x, v2y = b.y - p.y
    const l1 = Math.hypot(v1x, v1y) || 1
    const l2 = Math.hypot(v2x, v2y) || 1
    const rr = Math.min(r, l1 / 2, l2 / 2)
    const p1 = { x: p.x - v1x / l1 * rr, y: p.y - v1y / l1 * rr }
    const p2 = { x: p.x + v2x / l2 * rr, y: p.y + v2y / l2 * rr }
    d += ` L ${p1.x.toFixed(1)} ${p1.y.toFixed(1)} Q ${p.x.toFixed(1)} ${p.y.toFixed(1)} ${p2.x.toFixed(1)} ${p2.y.toFixed(1)}`
  }
  const last = pts[pts.length - 1]
  d += ` L ${last.x.toFixed(1)} ${last.y.toFixed(1)}`
  return d
}
// edgeOpacity 悬停时突出相关连线，其余淡出
function edgeOpacity(e) {
  if (hoverId.value) return isNeighbor(e) ? 1 : 0.07
  if (e.rel === 'env') return 0.3
  if (e.skip >= 2) return 0.32
  if (e.skip === 1) return 0.45
  return 0.68
}
function isNeighbor(e) { return e.from === hoverId.value || e.to === hoverId.value }
function isNeighborNode(id) {
  if (!hoverId.value) return false
  return (topo.value.edges || []).some(e =>
    (e.from === hoverId.value && e.to === id) || (e.to === hoverId.value && e.from === id))
}

// ---------------- 详情抽屉 ----------------
async function openDetail(node) {
  const kind = node.kind
  const namespace = node.namespace || ''
  const name = node.name
  drawer.value = true
  detail.value = null
  try {
    detail.value = await api.get(
      `/topology/detail?kind=${kind}&namespace=${namespace}&name=${encodeURIComponent(name)}`,
      { timeout: 120000 })
  } catch (e) {
    ElMessage.error('加载详情失败: ' + (e.response?.data?.error || e.message))
    drawer.value = false
  }
}

function openRelation(row) {
  if (!row.kindKey) return
  openDetail({ kind: row.kindKey, namespace: row.ns || '', name: row.name })
}

// ---------------- 日志 ----------------
async function openLogs(row) {
  logTarget.value = row
  logText.value = ''
  logDialog.value = true
  await fetchLogs()
}
async function fetchLogs() {
  try {
    const r = await api.get(`/pods/${logTarget.value.namespace}/${logTarget.value.name}/log?tail=${logTail.value}`,
      { timeout: 60000 })
    logText.value = r.logs || ''
  } catch (e) {
    logText.value = '日志读取失败：' + (e.response?.data?.error || e.message)
  }
}

// ---------------- 重启 ----------------
async function restart(row) {
  const gvr = KIND_TO_GVR[row.kind]
  if (!gvr) return
  try {
    await ElMessageBox.confirm(`确认对 ${row.namespace || '集群级'}/${row.name} 触发滚动重启？`, '滚动重启', { type: 'warning' })
  } catch { return }
  try {
    await api.post(`/resources/${gvr}/${row.namespace}/${row.name}/restart`, {}, { timeout: 60000 })
    ElMessage.success('已触发滚动重启')
    load()
  } catch (e) {
    ElMessage.error('重启失败: ' + (e.response?.data?.error || e.message))
  }
}

// ---------------- 关系弹窗 ----------------
function nodeKind(id) { return (id || '').split('/')[0] }
function nodeName(id) { const p = (id || '').split('/'); return p.slice(1).join('/') }
function showDeps(row) {
  depTarget.value = row
  depDialog.value = true
}
const depRows = computed(() => {
  const id = depTarget.value.kind + '/' + depTarget.value.namespace + '/' + depTarget.value.name
  const rows = []
  for (const e of topo.value.edges || []) {
    if (e.from === id) rows.push({ rel: e.rel, dir: '→', id: e.to })
    if (e.to === id) rows.push({ rel: e.rel, dir: '←', id: e.from })
  }
  return rows
})

// ---------------- 删除预览与级联删除 ----------------
function kindOf(k) {
  const map = {
    deployments: 'deployment', statefulsets: 'statefulset', daemonsets: 'daemonset', pods: 'pod',
    services: 'service', ingresses: 'ingress', configmaps: 'configmap', secrets: 'secret',
    persistentvolumeclaims: 'pvc', replicasets: 'daemonset'
  }
  return map[k] || k
}
function deletable(row) {
  return ['deployment', 'statefulset', 'daemonset', 'service', 'ingress', 'pvc', 'configmap', 'secret'].includes(row.kind) &&
    !['kube-system', 'kube-public', 'kube-node-lease'].includes(row.namespace)
}
function resKey(r) { return r.kind + '|' + r.namespace + '|' + r.name }
function selectAllRes() {
  const all = [
    ...(delPreview.value.cascades || []),
    ...(delPreview.value.linked || []),
    ...(delPreview.value.optional || [])
  ]
  selectedRes.value = all.filter(r => r.kind !== 'replicasets').map(resKey)
  ElMessage.info('已全选 ' + selectedRes.value.length + ' 项关联资源，请核对后确认删除')
}
async function openDeletePreview(row) {
  try {
    delPreview.value = await api.get(
      `/topology/preview?kind=${row.kind}&namespace=${row.namespace}&name=${encodeURIComponent(row.name)}`,
      { timeout: 120000 })
    selectedRes.value = (delPreview.value.cascades || []).filter(r => r.kind !== 'replicasets').map(resKey)
    delDialog.value = true
  } catch (e) {
    ElMessage.error(e.response?.data?.error || e.message || '预览失败')
  }
}
async function doDelete() {
  const t = delPreview.value.target
  try {
    await ElMessageBox.confirm(
      `确认删除 ${t.kind} ${t.namespace}/${t.name} 及勾选的 ${selectedRes.value.length} 项关联资源？此操作不可恢复！`,
      '高危操作确认', { type: 'error', confirmButtonText: '确认删除', cancelButtonText: '取消' })
  } catch { return }
  deleting.value = true
  try {
    const resources = selectedRes.value.map(k => {
      const [kind, namespace, name] = k.split('|')
      return { kind, namespace, name }
    }).filter(r => r.kind !== 'replicasets')
    const resp = await api.post('/topology/delete', { kind: t.kind, namespace: t.namespace, name: t.name, resources })
    const fails = (resp.results || []).filter(r => r.status === 'failed')
    const ok = (resp.results || []).filter(r => r.status === 'deleted').length
    if (fails.length) {
      ElMessage.error('部分删除失败：' + fails.map(f => f.kind + '/' + f.name + ' ' + f.reason).join('；'))
    } else {
      ElMessage.success(`已删除 ${ok} 项资源`)
    }
    delDialog.value = false
    load()
  } catch (e) {
    ElMessage.error(e.response?.data?.error || e.message || '删除失败')
  } finally {
    deleting.value = false
  }
}

// ---------------- 导出架构说明 ----------------
function exportDoc() {
  const lines = ['# 集群架构说明（' + (ns.value || '全部命名空间') + '）', '',
    '> 由 K8s 管理平台「服务拓扑」自动生成 ' + new Date().toLocaleString(), '']
  lines.push('## 健康概览', '')
  lines.push('| 健康 | 告警 | 严重 | 未知 |', '|---|---|---|---|')
  lines.push(`| ${healthCount('healthy')} | ${healthCount('warning')} | ${healthCount('critical')} | ${healthCount('unknown')} |`)
  lines.push('')
  if (problems.value.length) {
    lines.push('## 问题清单', '')
    lines.push('| 类型 | 命名空间 | 名称 | 状态 | 原因 |', '|---|---|---|---|---|')
    for (const p of problems.value) {
      lines.push(`| ${kindLabel(p.kind)} | ${p.namespace} | ${p.name} | ${p.statusText} | ${(p.reason || '').replace(/\|/g, '\\|')} |`)
    }
    lines.push('')
  }
  const byNs = {}
  for (const n of topo.value.nodes || []) (byNs[n.namespace || '集群级'] = byNs[n.namespace || '集群级'] || []).push(n)
  for (const k of Object.keys(byNs).sort()) {
    lines.push('## 命名空间：' + k, '')
    lines.push('| 类型 | 名称 | 状态 | 用途 | 关键信息 |', '|---|---|---|---|---|')
    for (const n of byNs[k]) {
      lines.push(`| ${kindLabel(n.kind)} | ${n.name} | ${n.statusText} | ${n.purpose} | ${(n.detail || '').replace(/\|/g, '\\|')} |`)
    }
    lines.push('')
  }
  lines.push('## 关联关系', '')
  lines.push('| 关系 | 起点 | 终点 |', '|---|---|---|')
  for (const e of topo.value.edges || []) {
    lines.push(`| ${relLabel(e.rel)} | ${e.from} | ${e.to} |`)
  }
  const blob = new Blob([lines.join('\n')], { type: 'text/markdown;charset=utf-8' })
  const a = document.createElement('a')
  a.href = URL.createObjectURL(blob)
  a.download = `集群架构说明-${ns.value || '全部'}-${new Date().toISOString().slice(0, 10)}.md`
  a.click()
}

// ---------------- 实时推送（WebSocket + 轮询兜底） ----------------
let ws = null
let pollTimer = null
let reconnectTimer = null

function connectWatch() {
  if (ws) { try { ws.close() } catch (e) {} ws = null }
  const token = localStorage.getItem('k8m_token')
  if (!token) return
  const proto = location.protocol === 'https:' ? 'wss://' : 'ws://'
  const url = `${proto}${location.host}/api/topology/watch?namespace=${encodeURIComponent(ns.value)}&token=${encodeURIComponent(token)}`
  liveState.value = 'connecting'
  try {
    ws = new WebSocket(url)
  } catch (e) {
    startPolling()
    return
  }
  ws.onopen = () => {
    liveState.value = 'live'
    stopPolling()
  }
  ws.onmessage = (ev) => {
    try {
      const msg = JSON.parse(ev.data)
      if (msg.type === 'topology' && msg.data) {
        topo.value = msg.data
        generatedAt.value = msg.data.generatedAt ? new Date(msg.data.generatedAt).toLocaleTimeString() : ''
      }
    } catch (e) { /* 忽略非法帧 */ }
  }
  ws.onerror = () => { /* onclose 会接管 */ }
  ws.onclose = () => {
    ws = null
    liveState.value = 'closed'
    startPolling()
    clearTimeout(reconnectTimer)
    reconnectTimer = setTimeout(connectWatch, 5000)
  }
}

function startPolling() {
  if (pollTimer) return
  pollTimer = setInterval(() => {
    if (liveState.value === 'live') return
    load()
  }, 15000)
  liveState.value = 'polling'
}
function stopPolling() {
  if (pollTimer) { clearInterval(pollTimer); pollTimer = null }
}

onMounted(async () => {
  try {
    const r = await api.get('/namespaces')
    namespaces.value = r.items || []
  } catch (e) { }
  // 必须等路由完成首次解析，否则 route.query 还没有内容
  await router.isReady()
  if (route.query.namespace) ns.value = String(route.query.namespace)
  await load()
  connectWatch()
})

// URL 上的命名空间变化（浏览器前进/后退、手工改地址栏）也要跟着生效
watch(() => route.query.namespace, (v) => {
  const v2 = v ? String(v) : ''
  if (v2 === ns.value) return
  ns.value = v2
  load()
  connectWatch()
})

onUnmounted(() => {
  if (ws) { try { ws.close() } catch (e) { } }
  stopPolling()
  clearTimeout(reconnectTimer)
})
</script>

<style scoped>
.stat-row { display: flex; flex-wrap: wrap; gap: 14px; margin: 12px 0; }
.stat-item {
  background: #fff; border-radius: 12px; padding: 14px 20px 12px; min-width: 100px;
  box-shadow: 0 1px 3px rgba(15, 23, 42, .07), 0 4px 14px rgba(15, 23, 42, .05);
  display: flex; flex-direction: column; align-items: center; position: relative; overflow: hidden;
  border: 1px solid #eef2f7;
}
.stat-item::before {
  content: ""; position: absolute; top: 0; left: 0; right: 0; height: 3px;
  background: linear-gradient(90deg, var(--bar, #3b82f6), transparent 90%);
}
.stat-item.clickable { cursor: pointer; transition: transform .15s ease, box-shadow .15s ease; }
.stat-item.clickable:hover { transform: translateY(-3px); box-shadow: 0 8px 22px rgba(15, 23, 42, .14); }
.stat-num { font-size: 26px; font-weight: 800; letter-spacing: -.5px; line-height: 1.1; }
.stat-label { font-size: 12px; color: #64748b; margin-top: 4px; font-weight: 500; }
.svg-wrap {
  overflow: auto; border: 1px solid #e2e8f0; border-radius: 12px; max-height: 620px; margin-top: 10px;
  box-shadow: inset 0 1px 4px rgba(15, 23, 42, .04);
  background: linear-gradient(180deg, #fbfdff, #f6f9fc);
}
.legend {
  display: flex; flex-wrap: wrap; gap: 8px; margin-top: 12px; align-items: center;
  background: #f8fafc; border: 1px solid #eef2f7; border-radius: 10px; padding: 8px 12px;
}
.legend-item {
  font-size: 12px; color: #475569; display: flex; align-items: center; gap: 5px;
  background: #fff; border: 1px solid #e2e8f0; border-radius: 20px; padding: 3px 10px;
}
.legend-item i { display: inline-block; width: 10px; height: 10px; border-radius: 50%; }
.legend-item i.ring { width: 10px; height: 10px; border-radius: 2px; border: 2px solid; background: transparent !important; }
.legend-sep { width: 1px; height: 14px; background: #cbd5e1; margin: 0 4px; }
.legend-title { font-size: 12px; color: #94a3b8; font-weight: bold; padding-right: 2px; }
.del-item { display: flex; align-items: center; gap: 10px; padding: 4px 0; }
.del-reason { font-size: 12px; color: #909399; }
.live-badge { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; padding: 5px 12px; border-radius: 16px; background: #f4f4f5; color: #606266; border: 1px solid #e4e7ed; }
.live-badge .dot { width: 8px; height: 8px; border-radius: 50%; background: #909399; }
.live-live { background: #f0f9eb; border-color: #e1f3d8; color: #529b2e; }
.live-live .dot { background: #67c23a; animation: pulse 1.6s infinite; }
.live-connecting { background: #fdf6ec; border-color: #faecd8; color: #b88230; }
.live-connecting .dot { background: #e6a23c; }
.live-polling { background: #fdf6ec; border-color: #faecd8; color: #b88230; }
.live-polling .dot { background: #e6a23c; }
.live-closed { background: #fef0f0; border-color: #fde2e2; color: #c45656; }
.live-closed .dot { background: #f56c6c; }
@keyframes pulse { 0% { opacity: 1 } 50% { opacity: .35 } 100% { opacity: 1 } }
.detail-wrap { padding: 4px 4px 20px; }
.detail-head { display: flex; align-items: center; gap: 8px; }
.detail-name { font-size: 16px; font-weight: bold; color: #303133; word-break: break-all; }
.detail-purpose { font-size: 12px; color: #909399; margin: 6px 0 10px; line-height: 1.6; }
.detail-badges { display: flex; flex-wrap: wrap; gap: 6px; margin-bottom: 10px; }
.detail-actions { display: flex; gap: 8px; margin-top: 14px; padding-top: 12px; border-top: 1px solid #ebeef5; }
.detail-loading { padding: 10px; }
.yaml-box { background: #1e1e1e; color: #d4d4d4; padding: 12px; border-radius: 6px; font-size: 12px; line-height: 1.55; max-height: 420px; overflow: auto; white-space: pre-wrap; word-break: break-all; }
.log-box { background: #1e1e1e; color: #d4d4d4; padding: 12px; border-radius: 6px; font-size: 12px; line-height: 1.55; max-height: 62vh; overflow: auto; white-space: pre-wrap; word-break: break-all; }
</style>
