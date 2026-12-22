<template>
  <div>
    <div class="page-header">
      <div>
        <h2>监控中心</h2>
        <div class="subtitle">Prometheus · node-exporter · 告警规则与模板 · 数据每 15 秒刷新</div>
      </div>
      <div style="display:flex;gap:8px">
        <el-button @click="loadAll()" :loading="loading"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
        <el-button type="primary" plain @click="openGrafana"><el-icon><Link /></el-icon>&nbsp;打开 Grafana</el-button>
      </div>
    </div>

    <!-- 降级提示：部分数据源暂不可用（如 master01 关机期间），已加载的数据照常显示，15 秒后自动重试 -->
    <el-alert v-if="degraded > 0" type="warning" :closable="false" show-icon style="margin-bottom:14px"
              :title="`部分监控数据暂不可用（${degraded} 项），通常是因为数据源所在节点正在维护或重启；可用数据已正常显示，系统会自动重试恢复`">
      <template #default>
        <span style="font-size:12px">若持续不可用，请检查 master01 节点或对应服务的健康状态；历史数据不会丢失，恢复后自动补齐。</span>
      </template>
    </el-alert>

    <!-- 组件健康条 -->
    <div class="health-bar" v-if="health">
      <span class="health-item"><span class="status-dot" :class="dot(health.prometheus)"></span>Prometheus {{ healthText(health.prometheus) }}</span>
      <span class="health-item"><span class="status-dot" :class="dot(health.grafana)"></span>Grafana {{ healthText(health.grafana) }}</span>
      <span class="health-item"><span class="status-dot" :class="dot(health.alertmanager)"></span>Alertmanager {{ healthText(health.alertmanager) }}</span>
      <span class="health-item" style="margin-left:auto;color:#909399">地址来自服务端配置，可环境变量覆盖</span>
    </div>

    <!-- 概览统计 -->
    <div class="stat-grid">
      <div class="stat-card">
        <div class="icon-box" style="background:#13a8a8"><el-icon><Monitor /></el-icon></div>
        <div><div class="label">node-exporter 在线</div><div class="value">{{ ov.nodeExporterUp }} / {{ ov.nodeExporterTotal }}</div><div class="trend">节点指标采集目标</div></div>
      </div>
      <div class="stat-card">
        <div class="icon-box" style="background:#e6a23c"><el-icon><Bell /></el-icon></div>
        <div><div class="label">告警规则总数</div><div class="value">{{ ov.alertRules }}</div><div class="trend">含内置 + 教学模板</div></div>
      </div>
      <div class="stat-card">
        <div class="icon-box" :style="{background: ov.firing>0?'#f56c6c':'#67c23a'}"><el-icon><WarningFilled /></el-icon></div>
        <div><div class="label">正在触发</div><div class="value">{{ ov.firing }}</div><div class="trend">{{ realAlertCount>0 ? (realAlertCount+' 条待处理') : (silencedCount>0 ? '均为已静默预期告警' : '当前无告警') }}</div></div>
      </div>
      <div class="stat-card">
        <div class="icon-box" style="background:#326ce5"><el-icon><Document /></el-icon></div>
        <div><div class="label">监控模板</div><div class="value">{{ templates.length }}</div><div class="trend">可在线查看</div></div>
      </div>
      <div class="stat-card">
        <div class="icon-box" :style="{background: traffic.abnormal > 0 ? '#e6a23c' : '#13a8a8'}"><el-icon><Connection /></el-icon></div>
        <div>
          <div class="label">异常流量节点</div>
          <div class="value">{{ traffic.abnormal }} / {{ traffic.total }}</div>
          <div class="trend">{{ traffic.abnormal > 0 ? '存在流量或连接异常' : '各节点流量平稳' }}</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="icon-box" :style="{background: attackLevelColor}"><el-icon><Lock /></el-icon></div>
        <div>
          <div class="label">攻击态势</div>
          <div class="value" :style="{color: attackLevelColor, fontSize:'22px'}">{{ attackLevelText }}</div>
          <div class="trend">本小时失败登录 {{ attack.recentFailed || 0 }} 次</div>
        </div>
      </div>
    </div>

    <el-tabs v-model="activeTab" type="border-card" class="monitor-tabs">
      <!-- Tab 1：告警中心 -->
      <el-tab-pane name="alerts">
        <template #label><span><el-icon><Bell /></el-icon>&nbsp;告警中心 ({{ realAlertCount }} 待处理 / {{ alerts.length }} 规则)</span></template>
        <div class="toolbar">
          <el-radio-group v-model="alertView" size="small">
            <el-radio-button value="rules">规则状态 ({{ alerts.length }})</el-radio-button>
            <el-radio-button value="active">活动告警 ({{ activeAlerts.length }})</el-radio-button>
          </el-radio-group>
          <el-input v-model="alertFilter" placeholder="搜索告警名称 / 说明" size="small" clearable style="width:240px" />
          <el-select v-model="stateFilter" size="small" style="width:140px" v-if="alertView==='rules'">
            <el-option label="全部状态" value="" />
            <el-option label="触发中 firing" value="firing" />
            <el-option label="正常 inactive" value="inactive" />
            <el-option label="已挂起 pending" value="pending" />
          </el-select>
          <div class="spacer"></div>
          <span style="color:#909399;font-size:12px" v-if="alertView==='rules'">{{ filteredAlerts.length }} 条规则</span>
          <span v-else style="font-size:12px">
            <b style="color:#f56c6c">{{ realAlertCount }} 条待处理</b>
            <span style="color:#67c23a" v-if="silencedCount>0"> · {{ silencedCount }} 条已静默（预期）</span>
          </span>
        </div>
        <!-- 活动告警实例表 -->
        <el-table v-if="alertView==='active'" :data="filteredActive" stripe size="small" style="width:100%" max-height="520">
          <el-table-column label="状态" width="110">
            <template #default="{row}">
              <el-tag :type="row.silenced?'success':'danger'" size="small" effect="dark">
                {{ row.silenced ? '已静默' : '待处理' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="级别" width="100">
            <template #default="{row}"><el-tag :type="sevTag(row.severity)" size="small" effect="plain">{{ row.severity||'info' }}</el-tag></template>
          </el-table-column>
          <el-table-column prop="name" label="告警名称" min-width="210" />
          <el-table-column prop="instance" label="实例 / 命名空间" min-width="200" show-overflow-tooltip />
          <el-table-column prop="summary" label="说明" min-width="280" show-overflow-tooltip />
          <el-table-column label="开始时间" min-width="180">
            <template #default="{row}">{{ fmtTime(row.startsAt) }}</template>
          </el-table-column>
          <template #empty><div class="empty-tip">当前无活动告警，集群一切正常</div></template>
        </el-table>
        <!-- 规则状态表 -->
        <el-table v-else :data="filteredAlerts" stripe size="small" style="width:100%" max-height="520">
          <el-table-column label="状态" width="110">
            <template #default="{row}">
              <el-tag :type="stateTag(row.state)" size="small">{{ stateText(row.state) }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="name" label="规则名称" min-width="180" />
          <el-table-column label="级别" width="100">
            <template #default="{row}">
              <el-tag :type="sevTag(row.severity)" size="small" effect="plain">{{ row.severity }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="summary" label="说明" min-width="220" show-overflow-tooltip />
          <el-table-column prop="group" label="规则组" min-width="180" show-overflow-tooltip />
          <el-table-column label="操作" width="130" fixed="right">
            <template #default="{row}">
              <el-button link type="primary" size="small" @click="showAlertDetail(row)">详情</el-button>
              <el-button link type="primary" size="small" @click="openHandle(row.name)">处置</el-button>
            </template>
          </el-table-column>
        </el-table>
      </el-tab-pane>

      <!-- Tab 2：节点指标 -->
      <el-tab-pane name="nodes">
        <template #label><span><el-icon><DataLine /></el-icon>&nbsp;节点指标</span></template>
        <div class="chart-grid">
          <div class="chart-card">
            <h3>各节点 CPU 使用率 (%)</h3>
            <div ref="cpuBar" class="chart-box"></div>
          </div>
          <div class="chart-card">
            <h3>各节点内存使用率 (%)</h3>
            <div ref="memBar" class="chart-box"></div>
          </div>
        </div>
        <div class="table-card">
          <el-table :data="nodeMetrics" stripe size="small" style="width:100%">
            <el-table-column label="节点" min-width="160">
              <template #default="{row}"><span class="status-dot" :class="row.up?'status-ready':'status-failed'"></span>{{ row.nodeName }}</template>
            </el-table-column>
            <el-table-column prop="ip" label="IP" width="140" />
            <el-table-column label="CPU" min-width="150">
              <template #default="{row}"><el-progress :percentage="round(row.cpu)" :stroke-width="8" :color="pctColor(row.cpu)" /></template>
            </el-table-column>
            <el-table-column label="内存" min-width="150">
              <template #default="{row}"><el-progress :percentage="round(row.mem)" :stroke-width="8" :color="pctColor(row.mem)" /></template>
            </el-table-column>
            <el-table-column label="根分区磁盘" min-width="150">
              <template #default="{row}"><el-progress :percentage="round(row.disk)" :stroke-width="8" :color="pctColor(row.disk)" /></template>
            </el-table-column>
            <el-table-column label="负载/核" width="100" align="center">
              <template #default="{row}">{{ row.load.toFixed(2) }}</template>
            </el-table-column>
          </el-table>
        </div>
      </el-tab-pane>

      <!-- Tab 3：异常流量 -->
      <el-tab-pane name="traffic">
        <template #label>
          <span><el-icon><Connection /></el-icon>&nbsp;异常流量
            <el-tag v-if="traffic.abnormal > 0" type="warning" size="small" effect="dark" style="margin-left:4px">{{ traffic.abnormal }}</el-tag>
          </span>
        </template>
        <div class="toolbar">
          <span style="color:#606266;font-size:13px">判定基线：{{ traffic.baseline || '当前 5 分钟速率对比前 1 小时均值' }}</span>
          <div class="spacer"></div>
          <span style="font-size:12px;color:#909399">
            入口合计 <b>{{ fmtBps(traffic.totalRxBps) }}</b> · 出口合计 <b>{{ fmtBps(traffic.totalTxBps) }}</b>
          </span>
        </div>
        <div class="chart-card" style="margin-bottom:14px">
          <h3>各节点网络速率（入向 / 出向）</h3>
          <div ref="trafficChart" class="chart-box"></div>
        </div>
        <el-table :data="traffic.items" stripe size="small" style="width:100%" max-height="440">
          <el-table-column label="等级" width="90">
            <template #default="{row}"><el-tag :type="levelTag(row.level)" size="small" effect="dark">{{ levelText(row.level) }}</el-tag></template>
          </el-table-column>
          <el-table-column label="节点" min-width="190">
            <template #default="{row}">
              <span class="status-dot" :class="!row.online ? 'status-offline' : (row.level==='ok' ? 'status-ready' : 'status-failed')"></span>
              {{ row.nodeName }}
              <el-tag v-if="!row.online" size="small" type="info" style="margin-left:6px">离线</el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="ip" label="IP" width="130" />
          <el-table-column label="入向" width="110" align="right"><template #default="{row}">{{ fmtBps(row.rxBps) }}</template></el-table-column>
          <el-table-column label="出向" width="110" align="right"><template #default="{row}">{{ fmtBps(row.txBps) }}</template></el-table-column>
          <el-table-column label="突增倍数" width="100" align="right">
            <template #default="{row}"><span :style="{color: row.spikeRatio>=3?'#e6a23c':'inherit'}">{{ row.spikeRatio > 0 ? row.spikeRatio.toFixed(1) + 'x' : '-' }}</span></template>
          </el-table-column>
          <el-table-column label="错误包" width="90" align="right"><template #default="{row}">{{ (row.rxErrPct||0).toFixed(2) }}%</template></el-table-column>
          <el-table-column label="TCP 连接" width="100" align="right"><template #default="{row}">{{ Math.round(row.tcpEstab||0) }}</template></el-table-column>
          <el-table-column label="重传率" width="90" align="right"><template #default="{row}">{{ (row.retransPct||0).toFixed(2) }}%</template></el-table-column>
          <el-table-column label="IO 饱和度" width="100" align="right"><template #default="{row}">{{ (row.ioUtil||0).toFixed(0) }}%</template></el-table-column>
          <el-table-column label="磁盘读" width="100" align="right"><template #default="{row}">{{ fmtBps(row.diskReadBps||0) }}</template></el-table-column>
          <el-table-column label="磁盘写" width="100" align="right"><template #default="{row}">{{ fmtBps(row.diskWriteBps||0) }}</template></el-table-column>
          <el-table-column label="异常原因" min-width="260">
            <template #default="{row}">
              <span v-if="!row.reasons || !row.reasons.length" style="color:#c0c4cc">—</span>
              <el-tag v-for="(r,i) in row.reasons" :key="i" size="small" type="warning" effect="plain" style="margin:2px 4px 2px 0">{{ r }}</el-tag>
            </template>
          </el-table-column>
        </el-table>
        <div class="tip-box">
          流量数据来自 node-exporter 的 <code>node_network_*</code> 与 <code>node_netstat_Tcp*</code> 指标，已排除 cali/veth 等虚拟网卡；
          “突增倍数”为当前 5 分钟速率 ÷ 前 1 小时基线。<b>突增判定需同时满足：倍数 ≥3x 且入向 ≥512KB/s</b>，
          低流量场景的倍数波动属正常，不报警。其余阈值：错误包 1% 警告、TCP 重传率 1% 警告、TCP 连接 2000 警告 / 5000 严重。
          磁盘读/写为全盘吞吐速率，配合 IO 饱和度定位“IO 忙在读写什么”。
          主动关机的节点显示“离线”，不计入异常节点数。
        </div>
      </el-tab-pane>

      <!-- Tab 4：攻击态势 -->
      <el-tab-pane name="attack">
        <template #label><span><el-icon><Lock /></el-icon>&nbsp;攻击态势</span></template>
        <div class="attack-summary">
          <div class="attack-card" :class="'lv-' + attack.level">
            <div class="attack-card-label">综合态势</div>
            <div class="attack-card-value">{{ attackLevelText }}</div>
            <div class="attack-card-sub">{{ attack.collectedAt ? ('采集于 ' + fmtTime(attack.collectedAt)) : '等待采集' }}</div>
          </div>
          <div class="attack-card">
            <div class="attack-card-label">本小时失败登录</div>
            <div class="attack-card-value">{{ attack.recentFailed || 0 }}</div>
            <div class="attack-card-sub">来自 /var/log/secure 实测</div>
          </div>
          <div class="attack-card">
            <div class="attack-card-label">累计失败 / 成功</div>
            <div class="attack-card-value">{{ attack.totalFailed || 0 }} <span style="font-size:16px;color:#c0c4cc">/</span> {{ attack.totalSuccess || 0 }}</div>
            <div class="attack-card-sub">成功不代表失陷，需核对来源</div>
          </div>
          <div class="attack-card">
            <div class="attack-card-label">处置动作</div>
            <div style="margin-top:10px;display:flex;gap:8px;flex-wrap:wrap">
              <el-button size="small" type="primary" plain @click="openHandle('攻击态势')">登记处置</el-button>
              <el-button size="small" @click="loadAll()">刷新数据</el-button>
            </div>
            <div class="attack-card-sub" style="margin-top:8px">只登记留痕，不执行封禁</div>
          </div>
        </div>

        <el-table :data="attack.signals" stripe size="small" style="width:100%;margin-bottom:14px" max-height="320">
          <el-table-column label="状态" width="90">
            <template #default="{row}"><el-tag :type="levelTag(row.level)" size="small">{{ levelText(row.level) }}</el-tag></template>
          </el-table-column>
          <el-table-column prop="name" label="检测信号" min-width="180" />
          <el-table-column prop="value" label="实测值" min-width="200" show-overflow-tooltip />
          <el-table-column prop="detail" label="说明" min-width="340" show-overflow-tooltip />
          <template #empty><div class="empty-tip">暂无检测信号，等待采集器与 Prometheus 数据</div></template>
        </el-table>

        <div class="chart-grid">
          <div class="chart-card">
            <h3>已建立 TCP 连接数（按节点）</h3>
            <div ref="tcpChart" class="chart-box"></div>
          </div>
          <div class="chart-card">
            <h3>SSH 失败登录时段分布（24 小时）</h3>
            <div ref="hourChart" class="chart-box"></div>
          </div>
        </div>

        <!-- 15 分钟历史快照趋势：每 15 分钟落一条记录，直观看到数据在随时间变化 -->
        <div class="chart-card" style="margin-top:14px">
          <h3>15 分钟历史趋势
            <span class="hist-meta">每 {{ snapInterval }} 分钟记录一次 · 已有 {{ snapshots.length }} 条 · 最后记录 {{ fmtTime(snapLastAt) }}</span>
          </h3>
          <div ref="historyChart" class="chart-history-box"></div>
          <div class="hist-empty" v-if="!snapshots.length">暂无历史记录，采集器运行后自动出现（首次可在上方点「刷新数据」）</div>
        </div>

        <div class="table-card" style="margin-top:14px" v-if="attack.topIps && attack.topIps.length">
          <el-table :data="attack.topIps" stripe size="small" style="width:100%">
            <el-table-column prop="ip" label="攻击源 IP" min-width="170" />
            <el-table-column prop="geo" label="归属地（人工核实标签）" min-width="230" />
            <el-table-column label="失败次数" width="120" align="right">
              <template #default="{row}">{{ row.count }}</template>
            </el-table-column>
          </el-table>
        </div>
        <div class="tip-box">
          本页只做“看得见 + 留得下”：SSH 数据来自采集器落盘的 <code>ssh-audit.json</code>（每 10 分钟采集），
          网络层信号来自 <code>node_netstat_TcpExt_*</code>（SYN Cookie / Accept 队列溢出）。
          上方「15 分钟历史趋势」由快照采集器每 15 分钟落一条记录到 <code>monitor-snapshots.jsonl</code>
          （保留 7 天），柱状为相邻两次的失败登录增量、折线为 TCP 连接总数——短期累计值不动时看这里即可判断变化趋势。
          是否封禁、是否改 SSH 配置由人工按预案执行，本系统不自动动手。
        </div>
      </el-tab-pane>

      <!-- Tab 5：操作留痕 -->
      <el-tab-pane name="events">
        <template #label><span><el-icon><Document /></el-icon>&nbsp;操作留痕 ({{ events.length }})</span></template>
        <div class="toolbar">
          <el-radio-group v-model="eventType" size="small">
            <el-radio-button value="">全部</el-radio-button>
            <el-radio-button value="告警">告警</el-radio-button>
            <el-radio-button value="安全加固">安全加固</el-radio-button>
            <el-radio-button value="监控处置">监控处置</el-radio-button>
            <el-radio-button value="平台操作">平台操作</el-radio-button>
          </el-radio-group>
          <div class="spacer"></div>
          <span style="font-size:12px;color:#909399">按时间倒序，最多 200 条</span>
        </div>
        <el-table :data="filteredEvents" stripe size="small" style="width:100%" max-height="520">
          <el-table-column label="时间" width="180"><template #default="{row}">{{ fmtTime(row.time) }}</template></el-table-column>
          <el-table-column label="类型" width="110">
            <template #default="{row}"><el-tag size="small" :type="eventTag(row.type)" effect="plain">{{ row.type }}</el-tag></template>
          </el-table-column>
          <el-table-column label="操作人" width="120">
            <template #default="{row}">{{ row.actor || '-' }}</template>
          </el-table-column>
          <el-table-column prop="target" label="对象" min-width="180" show-overflow-tooltip />
          <el-table-column prop="detail" label="详情" min-width="360" show-overflow-tooltip />
          <template #empty><div class="empty-tip">暂无留痕记录</div></template>
        </el-table>
        <div class="tip-box">
          留痕文件：<code>{{ eventFiles.audit }}</code>（平台审计）、<code>{{ eventFiles.security }}</code>（安全加固）、
          <code>{{ eventFiles.monitor }}</code>（监控处置）。本页只读展示，所有写操作都会实时进审计。
        </div>
      </el-tab-pane>

      <!-- Tab 2b：etcd 存储监控 -->
      <el-tab-pane name="etcd">
        <template #label><span><el-icon><Coin /></el-icon>&nbsp;etcd 存储</span></template>

        <div class="etcd-summary" v-if="etcd.members && etcd.members.length">
          <div class="etcd-metric">
            <div class="etcd-metric-label">存储配额（quota）</div>
            <div class="etcd-metric-value">{{ fmtBytes(etcd.quotaBytes) }}</div>
            <div class="etcd-metric-sub">{{ etcd.defaultQuota ? 'etcd 3.5 默认值' : '自定义配额' }}</div>
          </div>
          <div class="etcd-metric">
            <div class="etcd-metric-label">最高使用率</div>
            <div class="etcd-metric-value" :style="{color: etcdPctColor(etcd.maxUsedPercent)}">{{ etcd.maxUsedPercent }}%</div>
            <div class="etcd-metric-sub">阈值 75% 警告 / 90% 危险</div>
          </div>
          <div class="etcd-metric">
            <div class="etcd-metric-label">健康成员</div>
            <div class="etcd-metric-value">{{ etcd.healthyCount }} / {{ etcd.memberCount }}</div>
            <div class="etcd-metric-sub">状态正常（使用率 &lt; 75%）</div>
          </div>
          <div class="etcd-metric">
            <div class="etcd-metric-label">当前 Leader</div>
            <div class="etcd-metric-value" style="font-size:20px">{{ etcd.leader || '-' }}</div>
            <div class="etcd-metric-sub">主节点承担写请求</div>
          </div>
        </div>

        <el-table v-if="etcd.members && etcd.members.length" :data="etcd.members" stripe size="small" style="width:100%">
          <el-table-column prop="name" label="成员节点" min-width="150" />
          <el-table-column prop="endpoint" label="metrics 地址" min-width="230" show-overflow-tooltip />
          <el-table-column label="配额" width="110">
            <template #default="{row}">{{ row.reachable ? fmtBytes(row.quotaBytes) : '-' }}</template>
          </el-table-column>
          <el-table-column label="已用" width="110">
            <template #default="{row}">{{ row.reachable ? fmtBytes(row.dbSizeBytes) : '-' }}</template>
          </el-table-column>
          <el-table-column label="使用率" min-width="200">
            <template #default="{row}">
              <el-progress v-if="row.reachable" :percentage="Math.round(row.usedPercent)" :stroke-width="10"
                           :color="etcdPctColor(row.usedPercent)" :format="p => p + '%'" />
              <span v-else style="color:#f56c6c">不可达</span>
            </template>
          </el-table-column>
          <el-table-column label="Key 数" width="100" align="right">
            <template #default="{row}">{{ row.reachable ? row.keys.toLocaleString() : '-' }}</template>
          </el-table-column>
          <el-table-column label="Leader" width="90" align="center">
            <template #default="{row}">
              <el-tag v-if="row.isLeader" type="success" size="small">是</el-tag>
              <span v-else style="color:#c0c4cc">否</span>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="90" align="center">
            <template #default="{row}">
              <el-tag :type="etcdTag(row.level)" size="small">{{ etcdLevelText(row.level) }}</el-tag>
            </template>
          </el-table-column>
        </el-table>

        <div class="tip-box">
          <b>关于 etcd 存储：</b>本集群 etcd 3.5.7 的 backend 配额默认为 <code>2GiB</code>（manifest 未显式设置
          <code>--quota-backend-bytes</code>）。当占用达到配额时，etcd 会触发 <code>NOSPACE</code> 告警并拒绝写入，
          整个集群将无法创建/更新资源。<br>
          本页直接从各 master 的 <code>:2381/metrics</code> 抓取
          <code>etcd_server_quota_backend_bytes</code> 与 <code>etcd_mvcc_db_total_size_in_bytes</code> 计算使用率，
          每 30 秒随页面刷新。阈值：<b style="color:#e6a23c">≥75% 警告</b>、<b style="color:#f56c6c">≥90% 危险</b>。<br>
          <b>扩容方法：</b>在 <code>/etc/kubernetes/manifests/etcd.yaml</code> 加
          <code>--quota-backend-bytes=8589934592</code>（8GiB）后 kubelet 会自动重启 etcd Pod；
          占用过高时先 <code>etcdctl compact</code> + <code>etcdctl defrag</code> 回收空间。
        </div>
      </el-tab-pane>

      <!-- Tab 3：采集目标 -->
      <el-tab-pane name="targets">
        <template #label><span><el-icon><Connection /></el-icon>&nbsp;采集目标 ({{ targets.length }})</span></template>
        <el-table :data="targets" stripe size="small" style="width:100%">
          <el-table-column label="健康" width="110">
            <template #default="{row}"><el-tag :type="row.health==='up'?'success':'danger'" size="small">{{ row.health }}</el-tag></template>
          </el-table-column>
          <el-table-column prop="instance" label="实例" min-width="200" />
          <el-table-column prop="endpoint" label="抓取地址" min-width="260" show-overflow-tooltip />
          <el-table-column prop="lastScrape" label="上次抓取" min-width="200" show-overflow-tooltip />
          <el-table-column label="错误" min-width="180">
            <template #default="{row}"><span :style="row.lastError?'color:#f56c6c':'color:#c0c4cc'">{{ row.lastError || '无' }}</span></template>
          </el-table-column>
        </el-table>
        <div class="tip-box">采集目标来自 Prometheus <code>job="node-exporter"</code>，每 15 秒抓取一次；关机节点会显示为 down。</div>
      </el-tab-pane>

      <!-- Tab 4：模板库（内置只读 + 自定义可导入/删除） -->
      <el-tab-pane name="templates">
        <template #label><span><el-icon><Files /></el-icon>&nbsp;模板库 ({{ templates.length }})</span></template>
        <div class="toolbar">
          <span style="color:#606266;font-size:13px">内置目录：<code>{{ tplDir }}</code><template v-if="tplCustomDir">&nbsp;｜&nbsp;自定义目录：<code>{{ tplCustomDir }}</code></template></span>
          <div class="spacer"></div>
          <el-tag size="small" type="info" effect="plain">内置 {{ tplBuiltin }}</el-tag>
          <el-tag size="small" type="success" effect="plain" style="margin-left:8px">自定义 {{ tplCustomN }}</el-tag>
          <el-button type="primary" size="small" style="margin-left:12px" @click="openTplUpload"><el-icon><Upload /></el-icon>&nbsp;上传模板</el-button>
          <el-button size="small" @click="guideVisible = !guideVisible">{{ guideVisible ? '收起导入说明' : '导入说明' }}</el-button>
        </div>

        <!-- 导入说明：四步 + 各类型生效命令示例 -->
        <div v-if="guideVisible" class="tpl-guide">
          <div class="tpl-guide-step"><b>① 准备文件</b><span>支持 Prometheus 告警规则(.yaml)、采集配置 ServiceMonitor(.yaml)、Grafana 面板(.json)、运维脚本(.sh)，单文件 ≤ 2MB；JSON 上传时做真实解析校验，YAML 自动识别类型标注。</span></div>
          <div class="tpl-guide-step"><b>② 上传保存</b><span>点「上传模板」，选择本地文件或直接粘贴内容；保存到服务器自定义目录，与内置模板隔离，同名重复上传为覆盖更新；导入动作自动写入操作留痕。</span></div>
          <div class="tpl-guide-step"><b>③ 让模板生效</b><span>上传只是存档，<b>不会自动生效</b>。按类型执行对应命令（见下表）使配置进入集群或 Grafana。</span></div>
          <el-table :data="tplExamples" size="small" border style="margin:8px 0 8px 0">
            <el-table-column prop="type" label="模板类型" width="180" />
            <el-table-column prop="cmd" label="生效命令 / 操作">
              <template #default="{row}"><pre class="tpl-guide-cmd">{{ row.cmd }}</pre></template>
            </el-table-column>
          </el-table>
          <div class="tpl-guide-step"><b>④ 验证与回退</b><span>告警规则到 Prometheus Alerts 页确认；采集目标回本页「采集目标」Tab 看 health=up；面板到 Grafana 打开。删除自定义模板只删文件，不影响已 apply 进集群的配置。</span></div>
        </div>

        <el-table :data="templates" stripe size="small" style="width:100%">
          <el-table-column label="来源" width="90">
            <template #default="{row}"><el-tag size="small" :type="row.custom ? 'success' : 'info'" effect="plain">{{ row.custom ? '自定义' : '内置' }}</el-tag></template>
          </el-table-column>
          <el-table-column prop="name" label="文件名" min-width="240" />
          <el-table-column prop="desc" label="说明" min-width="320" show-overflow-tooltip />
          <el-table-column label="大小" width="90" align="right">
            <template #default="{row}">{{ formatSize(row.size) }}</template>
          </el-table-column>
          <el-table-column label="更新时间" width="130">
            <template #default="{row}">{{ row.modTime || '—' }}</template>
          </el-table-column>
          <el-table-column label="操作" width="150" fixed="right">
            <template #default="{row}">
              <el-button link type="primary" size="small" @click="viewTemplate(row)">查看</el-button>
              <el-button link type="primary" size="small" @click="downloadTemplate(row)">下载</el-button>
              <el-button v-if="row.custom" link type="danger" size="small" @click="deleteTemplate(row)">删除</el-button>
            </template>
          </el-table-column>
        </el-table>
        <div class="tip-box">内置模板是服务器 <code>/opt/node-monitor/</code> 的真实文件，只读可查看/下载；自定义模板保存在 <code>custom/</code> 子目录，可上传、覆盖、删除，全部操作自动留痕。</div>
      </el-tab-pane>

      <!-- Tab 5：面板清单 -->
      <el-tab-pane name="dashboards">
        <template #label><span><el-icon><DataLine /></el-icon>&nbsp;面板图表 ({{ panels.length }})</span></template>
        <div class="toolbar">
          <div><b>{{ dash.title }}</b> <el-tag size="small" type="info">UID {{ dash.uid }}</el-tag></div>
          <div class="spacer"></div>
          <el-button type="primary" size="small" @click="openGrafana">在 Grafana 打开完整面板</el-button>
        </div>
        <div class="panel-grid">
          <div v-for="(p,i) in panels" :key="i" class="panel-item">
            <el-icon><TrendCharts /></el-icon><span>{{ p.title }}</span>
          </div>
        </div>
        <div class="tip-box">完整交互面板（含时间筛选、节点下拉、曲线图）请在 Grafana 中打开；此处仅列出图表清单。Grafana 登录账号见部署文档。</div>
      </el-tab-pane>
    </el-tabs>

    <!-- 告警详情弹窗 -->
    <el-dialog v-model="alertDialog" title="告警规则详情" width="700px">
      <template v-if="curAlert">
        <el-descriptions :column="1" border size="small">
          <el-descriptions-item label="规则名称">{{ curAlert.name }}</el-descriptions-item>
          <el-descriptions-item label="状态"><el-tag :type="stateTag(curAlert.state)" size="small">{{ stateText(curAlert.state) }}</el-tag></el-descriptions-item>
          <el-descriptions-item label="级别">{{ curAlert.severity }}</el-descriptions-item>
          <el-descriptions-item label="摘要">{{ curAlert.summary }}</el-descriptions-item>
          <el-descriptions-item label="描述">{{ curAlert.description }}</el-descriptions-item>
          <el-descriptions-item label="规则组">{{ curAlert.group }}</el-descriptions-item>
        </el-descriptions>
        <div style="margin-top:14px;color:#606266;font-size:13px">PromQL 表达式：</div>
        <pre class="log-viewer" style="max-height:200px;margin-top:6px">{{ curAlert.expr }}</pre>
      </template>
    </el-dialog>

    <!-- 模板内容弹窗 -->
    <el-dialog v-model="tplDialog" :title="curTpl.name || '模板内容'" width="860px" class="yaml-dialog">
      <div class="tip-box" v-if="curTpl.desc" style="margin:0 0 12px">{{ curTpl.desc }}</div>
      <pre class="yaml-code">{{ tplContent }}</pre>
      <template #footer>
        <el-button @click="tplDialog=false">关闭</el-button>
        <el-button type="primary" @click="downloadTemplate(curTpl)">下载文件</el-button>
      </template>
    </el-dialog>

    <!-- 自定义模板上传弹窗 -->
    <el-dialog v-model="tplUploadVisible" title="上传自定义模板" width="780px">
      <el-alert type="info" :closable="false" show-icon style="margin-bottom:12px"
        title="支持 .yaml / .yml / .json / .sh，单文件 ≤ 2MB；JSON 做真实解析校验；保存到服务器自定义目录，与内置模板隔离，同名覆盖更新" />
      <el-form label-width="90px" size="small">
        <el-form-item label="导入方式">
          <el-radio-group v-model="tplForm.mode">
            <el-radio-button label="file">选择本地文件</el-radio-button>
            <el-radio-button label="paste">直接粘贴</el-radio-button>
          </el-radio-group>
        </el-form-item>
        <el-form-item v-if="tplForm.mode === 'file'" label="模板文件">
          <input ref="tplFileInput" type="file" accept=".yaml,.yml,.json,.sh"
            @change="onTplFileChange"
            style="font-size:13px;color:#606266" />
        </el-form-item>
        <el-form-item label="文件名">
          <el-input v-model="tplForm.name" placeholder="例如：custom-alert-rules.yaml（需带正确的后缀）" />
        </el-form-item>
        <el-form-item label="说明">
          <el-input v-model="tplForm.desc" placeholder="这个模板是干什么用的（可选，留空则自动识别）" />
        </el-form-item>
        <el-form-item label="模板内容">
          <el-input v-model="tplForm.content" type="textarea" :rows="12"
            :placeholder="tplForm.mode === 'file' ? '选择文件后自动填充，也可在此微调' : '粘贴 YAML / JSON / Shell 内容…'" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="tplUploadVisible = false">取消</el-button>
        <el-button type="primary" :loading="tplUploading" @click="submitTplImport">导入并保存</el-button>
      </template>
    </el-dialog>

    <!-- 监控处置登记弹窗：只登记留痕，不执行任何系统变更 -->
    <el-dialog v-model="handleDialog" title="登记处置动作" width="540px">
      <el-form label-width="90px" size="small">
        <el-form-item label="处置对象">
          <el-input v-model="handleForm.target" placeholder="如：LabNodeDown / 10.8.0.2:9100" />
        </el-form-item>
        <el-form-item label="动作">
          <el-select v-model="handleForm.action" style="width:100%">
            <el-option label="标记已处理" value="标记已处理" />
            <el-option label="标记观察中" value="标记观察中" />
            <el-option label="申请静默建议" value="申请静默建议" />
            <el-option label="生成处置建议" value="生成处置建议" />
          </el-select>
        </el-form-item>
        <el-form-item label="备注">
          <el-input v-model="handleForm.note" type="textarea" :rows="3" placeholder="写清核查结论、依据与后续动作，便于复盘追溯" />
        </el-form-item>
      </el-form>
      <el-alert type="info" :closable="false" show-icon
                title="仅登记留痕，不会执行封禁、改配置或重启；请按预案人工实施" />
      <template #footer>
        <el-button @click="handleDialog=false">取消</el-button>
        <el-button type="primary" :loading="handleLoading" @click="submitHandle">提交并留痕</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted, nextTick, watch } from 'vue'
import * as echarts from 'echarts'
import { ElMessage, ElMessageBox } from 'element-plus'
import api from '../api'

const loading = ref(false)
const degraded = ref(0)        // 加载失败的接口数：>0 显示降级提示条
let retryTimer = null          // 自愈重试定时器（失败后 15s 自动重试）
const activeTab = ref('alerts')
const ov = ref({ nodeExporterUp: 0, nodeExporterTotal: 0, alertRules: 0, firing: 0 })
const health = ref(null)
const alerts = ref([])
const targets = ref([])
const nodeMetrics = ref([])
const etcd = ref({ members: [] })
const templates = ref([])
const tplDir = ref('')
const tplCustomDir = ref('')   // 自定义模板目录（custom/ 子目录）
const tplBuiltin = ref(0)      // 内置模板数
const tplCustomN = ref(0)      // 自定义模板数
const guideVisible = ref(false)
const tplExamples = [
  { type: '告警规则 YAML', cmd: 'kubectl apply -f /opt/node-monitor/custom/xxx.yaml\n# 若规则是合并进 ConfigMap 的，改完后执行：\ncurl -X POST http://10.96.0.10:9090/-/reload' },
  { type: 'Grafana 面板 JSON', cmd: '# 方式一：Grafana 页面 Dashboards → Import 上传该 JSON\n# 方式二：参照内置 import-dashboard.sh 改文件名后执行\nbash /opt/node-monitor/import-dashboard.sh' },
  { type: 'ServiceMonitor YAML', cmd: 'kubectl apply -f /opt/node-monitor/custom/xxx.yaml\nkubectl get servicemonitor -n monitoring' },
]
// 自定义模板上传表单：mode=file 选本地文件（FileReader 读文本），mode=paste 手动粘贴
const tplUploadVisible = ref(false)
const tplUploading = ref(false)
const tplForm = ref({ mode: 'file', name: '', desc: '', content: '' })
const panels = ref([])
const dash = ref({ title: '', uid: '', url: '' })

const alertFilter = ref('')
const stateFilter = ref('')
const alertView = ref('rules')
const activeAlerts = ref([])
const realAlertCount = ref(0)   // 未静默、真正需要关注的告警数
const silencedCount = ref(0)    // 已在 Alertmanager 静默的预期告警数
const alertDialog = ref(false)
const curAlert = ref(null)
const tplDialog = ref(false)
const curTpl = ref({})
const tplContent = ref('')

// —— 安全与流量能力层 ——
const traffic = ref({ items: [], total: 0, abnormal: 0, totalRxBps: 0, totalTxBps: 0, maxSpike: 0, baseline: '' })
const attack = ref({ level: 'ok', signals: [], topIps: [], topUsers: [], hourly: [], recentFailed: 0, totalFailed: 0, totalSuccess: 0 })
const events = ref([])
const eventFiles = ref({})
const eventType = ref('')
const handleDialog = ref(false)
const handleLoading = ref(false)
const handleForm = ref({ target: '', action: '标记已处理', note: '' })

const trafficChart = ref(null)
const tcpChart = ref(null)
const hourChart = ref(null)
let trafficInst, tcpInst, hourInst
// 15 分钟历史快照：折线看 TCP 连接总数、柱状看每 15 分钟新增失败登录
const historyChart = ref(null)
let historyInst
const snapshots = ref([])
const snapLastAt = ref('')
const snapInterval = ref(15)

const cpuBar = ref(null)
const memBar = ref(null)
let cpuInst, memInst

const filteredAlerts = computed(() => {
  const kw = alertFilter.value.trim().toLowerCase()
  return alerts.value.filter(a => {
    if (stateFilter.value && a.state !== stateFilter.value) return false
    if (!kw) return true
    return (a.name + a.summary + a.group).toLowerCase().includes(kw)
  })
})

const filteredActive = computed(() => {
  const kw = alertFilter.value.trim().toLowerCase()
  if (!kw) return activeAlerts.value
  return activeAlerts.value.filter(a =>
    (a.name + a.summary + a.instance).toLowerCase().includes(kw))
})

// 攻击态势等级文案与配色（后端判定，前端只映射展示）
const attackLevelText = computed(() => ({ critical: '高危', warning: '关注', ok: '正常' }[attack.value.level] || '未知'))
const attackLevelColor = computed(() => ({ critical: '#f56c6c', warning: '#e6a23c', ok: '#67c23a' }[attack.value.level] || '#909399'))

// 操作留痕按类型过滤
const filteredEvents = computed(() =>
  eventType.value ? events.value.filter(e => e.type === eventType.value) : events.value)

function fmtTime(s) {
  if (!s) return '-'
  const d = new Date(s)
  return isNaN(d) ? s : d.toLocaleString('zh-CN', { hour12: false })
}

function dot(v) { return v === 'ok' ? 'status-ready' : 'status-failed' }
function healthText(v) { return v === 'ok' ? '正常' : v === 'unreachable' ? '不可达' : v }
function stateText(s) { return { firing: '触发中', pending: '挂起', inactive: '正常' }[s] || s }
function stateTag(s) { return s === 'firing' ? 'danger' : s === 'pending' ? 'warning' : 'success' }
function sevTag(s) { return s === 'critical' ? 'danger' : s === 'warning' ? 'warning' : 'info' }
function round(v) { return Math.round((v || 0) * 10) / 10 }
function pctColor(v) { return v < 60 ? '#67c23a' : v < 85 ? '#e6a23c' : '#f56c6c' }
function formatSize(n) { return n > 1024 ? (n / 1024).toFixed(1) + ' KB' : n + ' B' }
function fmtBytes(n) {
  if (!n) return '-'
  if (n >= 1073741824) return (n / 1073741824).toFixed(2) + ' GiB'
  if (n >= 1048576) return (n / 1048576).toFixed(1) + ' MiB'
  if (n >= 1024) return (n / 1024).toFixed(1) + ' KiB'
  return n + ' B'
}
function etcdPctColor(v) { return v >= 90 ? '#f56c6c' : v >= 75 ? '#e6a23c' : '#67c23a' }
function etcdTag(level) { return level === 'ok' ? 'success' : level === 'warning' ? 'warning' : level === 'critical' ? 'danger' : 'info' }
function etcdLevelText(level) { return { ok: '正常', warning: '警告', critical: '危险', unreachable: '不可达' }[level] || level }

// —— 安全与流量：等级映射、速率格式化、处置登记 ——
function levelTag(l) { return l === 'critical' ? 'danger' : l === 'warning' ? 'warning' : 'success' }
function levelText(l) { return { critical: '严重', warning: '警告', ok: '正常' }[l] || l }
function eventTag(t) { return { 告警: 'danger', 安全加固: 'warning', 监控处置: 'primary', 平台操作: 'info' }[t] || 'info' }
function fmtBps(v) {
  if (!v || v < 1) return '0 B/s'
  if (v >= 1048576) return (v / 1048576).toFixed(2) + ' MB/s'
  if (v >= 1024) return (v / 1024).toFixed(1) + ' KB/s'
  return v.toFixed(0) + ' B/s'
}
function openHandle(target) {
  handleForm.value = { target: target || '', action: '标记已处理', note: '' }
  handleDialog.value = true
}
async function submitHandle() {
  if (!handleForm.value.target.trim()) { ElMessage.warning('请填写处置对象'); return }
  handleLoading.value = true
  try {
    const r = await api.post('/monitor/handle', handleForm.value)
    ElMessage.success(r.message || '已登记并留痕')
    handleDialog.value = false
    loadAll()
  } catch (e) {
    ElMessage.error('登记失败，请稍后重试')
  } finally { handleLoading.value = false }
}

// —— 安全与流量：图表渲染（数据为空时清空画布，不画假数据）——
function renderTrafficChart() {
  if (!trafficChart.value) return
  if (trafficInst) trafficInst.dispose()
  trafficInst = echarts.init(trafficChart.value)
  const items = [...traffic.value.items].sort((a, b) => b.rxBps - a.rxBps)
  trafficInst.setOption({
    tooltip: {
      trigger: 'axis', axisPointer: { type: 'shadow' },
      formatter: ps => ps.map(p => `${p.seriesName}：${fmtBps(p.value)}`).join('<br>')
    },
    legend: { top: 0, data: ['入向', '出向'] },
    grid: { left: 130, right: 50, top: 30, bottom: 30 },
    xAxis: { type: 'value', axisLabel: { formatter: v => fmtBps(v) } },
    yAxis: { type: 'category', data: items.map(n => n.nodeName).reverse(), axisLabel: { fontSize: 11 } },
    series: [
      { name: '入向', type: 'bar', barWidth: 10, itemStyle: { color: '#326ce5' }, data: items.map(n => n.rxBps).reverse() },
      { name: '出向', type: 'bar', barWidth: 10, itemStyle: { color: '#67c23a' }, data: items.map(n => n.txBps).reverse() }
    ]
  })
}

function renderAttackCharts() {
  if (tcpChart.value) {
    if (tcpInst) tcpInst.dispose()
    tcpInst = echarts.init(tcpChart.value)
    const items = [...traffic.value.items].sort((a, b) => b.tcpEstab - a.tcpEstab)
    tcpInst.setOption({
      tooltip: { trigger: 'axis' },
      grid: { left: 60, right: 30, top: 20, bottom: 40 },
      xAxis: { type: 'category', data: items.map(n => n.nodeName), axisLabel: { fontSize: 11, rotate: 20 } },
      yAxis: { type: 'value' },
      series: [{
        type: 'bar', barWidth: 18,
        data: items.map(n => ({
          value: Math.round(n.tcpEstab || 0),
          itemStyle: { color: (n.tcpEstab || 0) >= 2000 ? '#f56c6c' : '#326ce5', borderRadius: [4, 4, 0, 0] }
        })),
        label: { show: true, position: 'top', fontSize: 11 }
      }]
    })
  }
  if (hourChart.value) {
    if (hourInst) hourInst.dispose()
    hourInst = echarts.init(hourChart.value)
    const hourly = attack.value.hourly || []
    const labels = Array.from({ length: 24 }, (_, i) => String(i).padStart(2, '0'))
    const data = labels.map(h => {
      const hit = hourly.find(x => String(x.hour).padStart(2, '0') === h)
      return hit ? hit.count : 0
    })
    hourInst.setOption({
      tooltip: { trigger: 'axis', formatter: ps => `${ps[0].axisValue} 时：${ps[0].value} 次` },
      grid: { left: 45, right: 20, top: 20, bottom: 30 },
      xAxis: { type: 'category', data: labels, axisLabel: { fontSize: 10, interval: 1 } },
      yAxis: { type: 'value' },
      series: [{
        type: 'bar', barWidth: '60%',
        data: data.map((v, i) => ({ value: v, itemStyle: { color: v >= 50 ? '#f56c6c' : v >= 10 ? '#e6a23c' : '#326ce5' } })),
        markLine: { silent: true, symbol: 'none', lineStyle: { color: '#e6a23c', type: 'dashed' }, data: [{ yAxis: 50, label: { formatter: '高危线 50' } }] }
      }]
    })
  }
}

// 15 分钟历史趋势图：柱状=每 15 分钟新增失败登录，折线=TCP 连接总数（双 Y 轴）
function renderHistoryChart() {
  if (!historyChart.value) return
  if (historyInst) historyInst.dispose()
  historyInst = echarts.init(historyChart.value)
  const rows = snapshots.value
  if (!rows.length) {
    historyInst.setOption({ graphic: [{ type: 'text', left: 'center', top: 'middle',
      style: { text: '等待采集器记录（每 15 分钟一条）', fill: '#c0c4cc', fontSize: 13 } }] })
    return
  }
  // 时间轴只显示 HH:MM，多条时自动抽稀避免拥挤
  const labels = rows.map(r => String(r.time || '').slice(11, 16))
  const step = Math.max(1, Math.ceil(rows.length / 24))
  historyInst.setOption({
    tooltip: {
      trigger: 'axis',
      formatter: ps => {
        const i = ps[0].dataIndex
        const r = rows[i]
        const t = String(r.time || '').replace('T', ' ')
        return `${t}<br/>新增失败登录：<b>${r.failedDelta || 0}</b> 次<br/>新增成功登录：${r.successDelta || 0} 次<br/>TCP 连接总数：<b>${r.tcpEstab || 0}</b><br/>SYN Cookie：${r.synRate || 0} /s`
      }
    },
    legend: { top: 0, data: ['新增失败登录', 'TCP 连接总数'] },
    grid: { left: 55, right: 60, top: 34, bottom: 34 },
    xAxis: { type: 'category', data: labels, axisLabel: { fontSize: 10, interval: step - 1 } },
    yAxis: [
      { type: 'value', name: '失败登录', minInterval: 1, axisLabel: { fontSize: 10 } },
      { type: 'value', name: 'TCP 连接', axisLabel: { fontSize: 10 }, splitLine: { show: false } }
    ],
    series: [
      {
        name: '新增失败登录', type: 'bar', yAxisIndex: 0, barMaxWidth: 16,
        data: rows.map(r => ({
          value: r.failedDelta || 0,
          itemStyle: { color: (r.failedDelta || 0) >= 10 ? '#f56c6c' : (r.failedDelta || 0) > 0 ? '#e6a23c' : '#67c23a', borderRadius: [3, 3, 0, 0] }
        }))
      },
      {
        name: 'TCP 连接总数', type: 'line', yAxisIndex: 1, smooth: true, symbol: 'circle', symbolSize: 5,
        lineStyle: { color: '#326ce5', width: 2 }, itemStyle: { color: '#326ce5' },
        data: rows.map(r => r.tcpEstab || 0)
      }
    ]
  })
}

function showAlertDetail(row) { curAlert.value = row; alertDialog.value = true }

async function viewTemplate(row) {
  try {
    const data = await api.get('/monitor/templates/' + encodeURIComponent(row.name))
    curTpl.value = { name: data.name, desc: data.desc }
    tplContent.value = data.content
    tplDialog.value = true
  } catch (e) { ElMessage.error('读取模板失败') }
}

function downloadTemplate(row) {
  const content = curTpl.value.name === row.name && tplContent.value ? tplContent.value : ''
  if (!content) { ElMessage.warning('请先点击"查看"加载内容'); return }
  const blob = new Blob([content], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = row.name
  a.click()
  URL.revokeObjectURL(url)
}

// ---------- 自定义模板：上传 / 删除 ----------

function openTplUpload() {
  tplForm.value = { mode: 'file', name: '', desc: '', content: '' }
  tplUploadVisible.value = true
}

// 本地文件选择后读为文本填进表单，文件名同步；前端先挡一道 2MB 超限
function onTplFileChange(ev) {
  const f = ev.target.files && ev.target.files[0]
  if (!f) return
  if (f.size > 2 * 1024 * 1024) { ElMessage.error('文件超过 2MB 上限'); ev.target.value = ''; return }
  tplForm.value.name = f.name
  const reader = new FileReader()
  reader.onload = () => { tplForm.value.content = String(reader.result || '') }
  reader.readAsText(f)
}

async function submitTplImport() {
  if (!tplForm.value.name.trim()) { ElMessage.warning('请填写文件名（需带后缀 .yaml/.json/.sh）'); return }
  if (!tplForm.value.content.trim()) { ElMessage.warning('模板内容为空，请选择文件或粘贴内容'); return }
  tplUploading.value = true
  try {
    const r = await api.post('/monitor/templates/import', {
      name: tplForm.value.name.trim(),
      desc: tplForm.value.desc,
      content: tplForm.value.content,
    })
    ElMessage.success(r.message || '模板已导入并留痕')
    tplUploadVisible.value = false
    loadAll()
  } catch (e) {
    // 错误提示由 axios 拦截器统一弹出（含后端校验文案），这里不重复提示
  } finally { tplUploading.value = false }
}

async function deleteTemplate(row) {
  try {
    await ElMessageBox.confirm(
      `确定删除自定义模板「${row.name}」吗？删除只移除模板文件本身，不影响已 apply 进集群的配置；操作会写入留痕。`,
      '删除确认', { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' }
    )
  } catch (e) { return }
  try {
    const r = await api.delete('/monitor/templates/custom/' + encodeURIComponent(row.name))
    ElMessage.success(r.message || '已删除并留痕')
    loadAll()
  } catch (e) { /* 错误由拦截器提示 */ }
}

function openGrafana() {
  const url = dash.value.url || 'http://192.0.2.10:30030'
  window.open(url, '_blank')
}

function renderBar(el, inst, items, field, title) {
  if (!el) return
  if (inst) inst.dispose()
  inst = echarts.init(el)
  const sorted = [...items].sort((a, b) => b[field] - a[field])
  inst.setOption({
    tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' } },
    grid: { left: 110, right: 30, top: 20, bottom: 30 },
    xAxis: { type: 'value', max: 100, axisLabel: { formatter: '{value}%' } },
    yAxis: { type: 'category', data: sorted.map(n => n.nodeName).reverse() },
    series: [{
      name: title, type: 'bar', barWidth: 18,
      data: sorted.map(n => ({
        value: round(n[field]),
        itemStyle: { color: pctColor(n[field]), borderRadius: [0, 4, 4, 0] }
      })).reverse(),
      label: { show: true, position: 'right', formatter: '{c}%', fontSize: 11 }
    }]
  })
  return inst
}

async function loadCharts() {
  await nextTick()
  cpuInst = renderBar(cpuBar.value, cpuInst, nodeMetrics.value, 'cpu', 'CPU')
  memInst = renderBar(memBar.value, memInst, nodeMetrics.value, 'mem', '内存')
}

// 各接口独立降级：用 allSettled，某个接口失败不影响其它数据展示。
// 全部带 silent:true，失败时不弹全局红条，只在页面顶部显示一条汇总提示。
async function loadAll(auto = false) {
  // auto=true 为 15 秒定时刷新：不打转圈、不改按钮状态，避免页面一直闪
  if (!auto) loading.value = true
  const silent = { silent: true }
  try {
    const [o, h, a, aa, t, n, e, tp, d, tr, at, ev, sn] = await Promise.allSettled([
      api.get('/monitor/overview', silent),
      api.get('/monitor/health', silent),
      api.get('/monitor/alerts', silent),
      api.get('/monitor/alerts/active', silent),
      api.get('/monitor/targets', silent),
      api.get('/monitor/nodes', silent),
      api.get('/etcd/storage', silent),
      api.get('/monitor/templates', silent),
      api.get('/monitor/dashboards', silent),
      api.get('/monitor/traffic', silent),
      api.get('/monitor/attack', silent),
      api.get('/monitor/events', silent),
      api.get('/monitor/snapshots', silent)
    ])
    const ok = r => r.status === 'fulfilled' ? r.value : null
    const ovData = ok(o); if (ovData) ov.value = ovData
    health.value = ok(h)                       // 失败则 null，隐藏健康条
    const aData = ok(a); if (aData) alerts.value = aData.items || []
    const aaData = ok(aa); if (aaData) {
      activeAlerts.value = aaData.items || []
      realAlertCount.value = aaData.realCount != null ? aaData.realCount : (aaData.items || []).length
      silencedCount.value = aaData.silenced || 0
    }
    const tData = ok(t); if (tData) targets.value = tData.items || []
    const nData = ok(n); if (nData) nodeMetrics.value = nData.items || []
    const eData = ok(e); etcd.value = eData && eData.ok ? eData : { members: [] }
    const tpData = ok(tp); if (tpData) {
      templates.value = tpData.items || []
      tplDir.value = tpData.dir || ''
      tplCustomDir.value = tpData.customDir || ''
      tplBuiltin.value = tpData.builtin || 0
      tplCustomN.value = tpData.custom || 0
    }
    const dData = ok(d); if (dData) { panels.value = dData.panels || []; dash.value = { title: dData.title, uid: dData.uid, url: dData.url } }
    // —— 安全与流量能力层：失败时保留上次数据，不覆盖成空 ——
    const trData = ok(tr); if (trData) traffic.value = trData
    const atData = ok(at); if (atData) attack.value = atData
    const evData = ok(ev); if (evData) { events.value = evData.items || []; eventFiles.value = evData.files || {} }
    const snData = ok(sn); if (snData) {
      snapshots.value = snData.items || []
      snapLastAt.value = snData.lastAt || ''
      snapInterval.value = snData.intervalMin || 15
    }
    // 统计失败接口数，供顶部提示条展示
    const failed = [o, h, a, aa, t, n, e, tp, d, tr, at, ev, sn].filter(r => r.status === 'rejected').length
    degraded.value = failed
    // 有失败时 15 秒后自愈重试一次（节点恢复后无需手动刷新）
    if (failed > 0 && !retryTimer) {
      retryTimer = setTimeout(() => { loadAll(); retryTimer = null }, 15000)
    }
    await nextTick()
    if (activeTab.value === 'nodes') loadCharts()
    if (activeTab.value === 'traffic') renderTrafficChart()
    if (activeTab.value === 'attack') { renderAttackCharts(); renderHistoryChart() }
  } catch (e) {} finally { if (!auto) loading.value = false }
}

watch(activeTab, async (v) => {
  if (v === 'nodes') loadCharts()
  if (v === 'traffic') { await nextTick(); renderTrafficChart() }
  if (v === 'attack') { await nextTick(); renderAttackCharts(); renderHistoryChart() }
})

let refreshTimer = null
onMounted(() => {
  loadAll()
  // 标题写着"数据每 15 秒刷新"，这里真正落实定时刷新；
  // 页面切到后台时暂停，避免长期挂着空转请求。
  refreshTimer = setInterval(() => {
    if (!loading.value && document.visibilityState === 'visible') loadAll(true)
  }, 15000)
})
onUnmounted(() => {
  if (refreshTimer) clearInterval(refreshTimer)
  if (retryTimer) clearTimeout(retryTimer)
})
</script>

<style scoped>
.health-bar {
  background: #fff; border-radius: 8px; padding: 12px 16px; margin-bottom: 16px;
  box-shadow: 0 1px 4px rgba(0,0,0,0.06); display: flex; align-items: center; gap: 24px;
  font-size: 13px; flex-wrap: wrap;
}
.health-item { display: flex; align-items: center; }
.monitor-tabs :deep(.el-tabs__header) { margin-bottom: 0; }
.monitor-tabs :deep(.el-tabs__content) { padding: 16px; }
.tip-box {
  margin-top: 14px; padding: 10px 14px; background: #f4f4f5; border-radius: 6px;
  color: #606266; font-size: 12px; line-height: 1.6;
}
.tip-box code { background: #e9e9eb; padding: 1px 5px; border-radius: 3px; font-family: Consolas, monospace; }
.panel-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(230px, 1fr)); gap: 10px; }
.panel-item {
  display: flex; align-items: center; gap: 8px; padding: 12px;
  background: #fafafa; border: 1px solid #e4e7ed; border-radius: 6px;
  font-size: 13px; color: #303133;
}
.panel-item .el-icon { color: #326ce5; font-size: 16px; flex-shrink: 0; }
.etcd-summary { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 12px; margin-bottom: 16px; }
.etcd-metric { background: linear-gradient(135deg,#f8fafc,#eef3fb); border: 1px solid #e8edf3; border-radius: 10px; padding: 14px 18px; }
.etcd-metric-label { font-size: 12px; color: #909399; }
.etcd-metric-value { font-size: 24px; font-weight: 700; color: #326ce5; margin: 6px 0 4px; word-break: break-all; }
.etcd-metric-sub { font-size: 12px; color: #a0a8b5; }

/* 攻击态势卡片：按后端判定等级着色，避免前端自造氛围 */
.attack-summary { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 12px; margin-bottom: 16px; }
.attack-card { background: #fff; border: 1px solid #e8edf3; border-radius: 8px; padding: 14px 18px; }
.attack-card-label { font-size: 12px; color: #909399; }
.attack-card-value { font-size: 24px; font-weight: 600; color: #303133; margin: 8px 0 4px; }
.attack-card-sub { font-size: 12px; color: #a0a8b5; }
.attack-card.lv-critical { border-color: #fbc4c4; background: #fef0f0; }
.attack-card.lv-critical .attack-card-value { color: #f56c6c; }
.attack-card.lv-warning { border-color: #f5dab1; background: #fdf6ec; }
.attack-card.lv-warning .attack-card-value { color: #e6a23c; }
.attack-card.lv-ok { border-color: #c2e7b0; background: #f0f9eb; }
.attack-card.lv-ok .attack-card-value { color: #67c23a; }

/* 离线节点状态点：灰色，与"异常红点"区分，避免把主动关机当成故障 */
.status-offline { background: #c0c4cc !important; }

/* 15 分钟历史趋势图：图表区高度 + 元信息说明 */
.chart-history-box { width: 100%; height: 280px; }
.hist-meta { font-size: 12px; font-weight: 400; color: #909399; margin-left: 10px; }
.hist-empty { text-align: center; color: #c0c4cc; font-size: 13px; padding: 8px; }

/* 导入说明块：与 tip-box 同风格，浅底色卡片 + 步骤行 */
.tpl-guide {
  border: 1px solid #d9ecff; background: #f4f8fd; border-radius: 6px;
  padding: 14px 16px; margin-bottom: 14px; font-size: 13px; color: #606266;
}
.tpl-guide-step { display: flex; gap: 10px; margin-bottom: 6px; align-items: baseline; }
.tpl-guide-step b { flex-shrink: 0; color: #326ce5; }
.tpl-guide-cmd {
  margin: 0; font-family: Consolas, Monaco, monospace; font-size: 12px;
  background: #f5f7fa; border: 1px solid #e4e7ed; border-radius: 4px;
  padding: 8px 10px; white-space: pre-wrap; word-break: break-all; color: #303133;
}
</style>
