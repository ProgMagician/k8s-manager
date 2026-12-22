<template>
  <div>
    <div class="page-header">
      <div>
        <h2>Helm 应用管理</h2>
        <div class="subtitle">
          集群 Helm Release 统一纳管（已纳管 {{ summary.deployed || 0 }} 个 deployed）· Chart 仓库 /opt/helm-charts（git 留痕）· values 在线编辑一键同步
          <span v-if="lastUpdated" style="color:#409eff;font-weight:500"> · 最后更新 {{ lastUpdated }}</span>
        </div>
      </div>
      <div style="display:flex;gap:8px;align-items:center">
        <el-button :loading="syncingAll" type="success" plain @click="syncAll"><el-icon><MagicStick /></el-icon>&nbsp;全量同步</el-button>
        <el-button type="warning" plain @click="backupCenterVisible = true; loadBackups()"><el-icon><Box /></el-icon>&nbsp;备份中心</el-button>
        <el-button :loading="loading" @click="loadAll"><el-icon><Refresh /></el-icon>&nbsp;刷新</el-button>
      </div>
    </div>

    <!-- 概览统计 -->
    <el-row :gutter="16" style="margin:16px 0">
      <el-col :span="5"><div class="stat-box"><div class="stat-label">Release 总数</div><div class="stat-value">{{ summary.total || 0 }}</div></div></el-col>
      <el-col :span="5"><div class="stat-box"><div class="stat-label" style="color:#67c23a">deployed</div><div class="stat-value" style="color:#67c23a">{{ summary.deployed || 0 }}</div></div></el-col>
      <el-col :span="5"><div class="stat-box"><div class="stat-label" style="color:#f56c6c">failed</div><div class="stat-value" :style="{color: (summary.failed||0) > 0 ? '#f56c6c' : 'inherit'}">{{ summary.failed || 0 }}</div></div></el-col>
      <el-col :span="5"><div class="stat-box"><div class="stat-label" style="color:#e6a23c">其他状态（pending 等）</div><div class="stat-value" :style="{color: otherCount > 0 ? '#e6a23c' : 'inherit'}">{{ otherCount }}</div></div></el-col>
      <el-col :span="4"><div class="stat-box"><div class="stat-label">本地 Chart 应用</div><div class="stat-value">{{ appsCount }}</div></div></el-col>
    </el-row>

    <!-- Release 列表 -->
    <div class="table-card">
      <div style="display:flex;align-items:center;gap:10px;margin-bottom:12px;flex-wrap:wrap">
        <h3 style="margin:0">Helm Releases</h3>
        <span style="font-size:12px;color:#909399">helm list --all 实时数据 · webapp-* 为本地 Chart 纳管的自研站点 · 点击行查看全景详情</span>
        <el-select v-model="nsFilter" size="small" clearable placeholder="命名空间" style="width:150px;margin-left:auto">
          <el-option v-for="n in nsOptions" :key="n" :label="n" :value="n" />
        </el-select>
        <el-select v-model="statusFilter" size="small" clearable placeholder="状态" style="width:130px">
          <el-option v-for="s in statusOptions" :key="s" :label="s" :value="s" />
        </el-select>
        <el-input v-model="keyword" size="small" clearable placeholder="搜索 release / chart / app 版本" style="width:240px" />
      </div>
      <el-table :data="filteredReleases" stripe size="small" v-loading="loading" @sort-change="onSort" @row-click="openDetail" style="cursor:pointer" :row-class-name="rowClass">
        <el-table-column label="Release" min-width="180" sortable="custom" prop="name">
          <template #default="{row}">
            <span style="font-family:monospace;font-weight:600">{{ row.name }}</span>
            <el-tag v-if="row.managed" size="small" type="primary" effect="light" style="margin-left:6px">本地 Chart</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="Namespace" prop="namespace" width="160" sortable="custom">
          <template #default="{row}">{{ row.namespace }}</template>
        </el-table-column>
        <el-table-column label="状态" width="120" sortable="custom" prop="status">
          <template #default="{row}">
            <el-tag :type="statusTag(row.status)" effect="plain" size="small">{{ row.status }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="Chart" min-width="150">
          <template #default="{row}">
            <span style="font-family:monospace;font-size:12px">{{ parseChart(row.chart).name }}</span>
          </template>
        </el-table-column>
        <el-table-column label="Chart 版本" width="100">
          <template #default="{row}">
            <el-tag size="small" effect="plain" type="info">{{ parseChart(row.chart).version }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="App 版本" width="110">
          <template #default="{row}">
            <span style="font-family:monospace;font-size:12px">{{ row.app_version && row.app_version !== '' ? row.app_version : '-' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="版本" prop="revision" width="80" sortable="custom">
          <template #default="{row}">
            <el-tag size="small" type="info" effect="plain">rev{{ row.revision }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="更新时间" width="170" sortable="custom" prop="updated">
          <template #default="{row}">{{ fmtTime(row.updated) }}</template>
        </el-table-column>
        <el-table-column label="操作" width="300" fixed="right" :clickable="false">
          <template #default="{row}">
            <el-button link type="primary" size="small" @click.stop="openDetail(row)">详情</el-button>
            <el-button link type="success" size="small" @click.stop="openHistory(row)">历史</el-button>
            <el-button link type="warning" size="small" @click.stop="openRollback(row)">回滚</el-button>
            <el-button link type="danger" size="small" @click.stop="openUninstall(row)">卸载</el-button>
            <el-button link type="info" size="small" @click.stop="backupOne(row)">备份</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <!-- Chart 仓库 -->
    <div class="table-card" style="margin-top:16px">
      <div style="display:flex;align-items:center;gap:10px;margin-bottom:12px">
        <h3 style="margin:0">Chart 仓库（/opt/helm-charts）</h3>
        <span style="font-size:12px;color:#909399">点击 values 文件在线编辑，保存自动 git 提交；右侧一键同步升级对应 Release</span>
      </div>
      <div style="display:flex;gap:16px">
        <div style="width:340px;flex-shrink:0">
      <el-tree
            ref="treeRef"
            :props="{ label: 'name', children: 'children', isLeaf: isLeaf }"
            node-key="path"
            highlight-current
            :load="loadNode"
            lazy
            @node-click="onNodeClick"
            style="max-height:420px;overflow:auto"
          >
            <template #default="{ data }">
              <el-icon style="margin-right:4px;vertical-align:-2px">
                <Folder v-if="data.dir" /><Document v-else />
              </el-icon>
              <span style="font-size:13px">{{ data.name }}</span>
              <span v-if="!data.dir" style="font-size:11px;color:#c0c4cc;margin-left:6px">{{ fmtSize(data.size) }}</span>
            </template>
          </el-tree>
        </div>
        <div style="flex:1;display:flex;flex-direction:column">
          <div v-if="!editingPath" style="color:#909399;padding:40px 0;text-align:center">
            从左侧选择 apps/*.yaml（服务 values）或 chart 模板查看、编辑
          </div>
          <template v-else>
            <div style="display:flex;align-items:center;gap:10px;margin-bottom:8px">
              <span style="font-family:monospace;font-size:13px;font-weight:600">{{ editingPath }}</span>
              <span style="font-size:12px;color:#909399" v-if="editingMtime">· {{ editingMtime }}</span>
              <div style="margin-left:auto;display:flex;gap:8px">
                <el-button size="small" :disabled="!editable" @click="reloadFile">重置</el-button>
                <el-button size="small" type="primary" :loading="saving" :disabled="!editable" @click="saveFile">保存（git 留痕）</el-button>
                <el-button size="small" type="success" :loading="syncing" v-if="syncApp" @click="syncAppNow">同步升级 Release</el-button>
              </div>
            </div>
            <el-input
              v-model="fileContent"
              type="textarea"
              :rows="18"
              :readonly="!editable"
              spellcheck="false"
              style="font-family:monospace"
              :input-style="{fontFamily:'monospace',fontSize:'13px'}"
            />
          </template>
        </div>
      </div>
    </div>

    <!-- Release 全景详情抽屉 -->
    <el-drawer v-model="detailVisible" :title="'Release 全景详情 · ' + (detail ? detail.namespace + '/' + detail.name : '')" size="72%">
      <el-tabs v-model="detailTab">
        <el-tab-pane label="概览" name="overview" v-loading="overviewLoading">
          <template v-if="overview.status">
            <el-descriptions :column="2" border size="small" style="margin-bottom:14px">
              <el-descriptions-item label="Release 名称"><span style="font-family:monospace;font-weight:600">{{ overview.status.name }}</span></el-descriptions-item>
              <el-descriptions-item label="命名空间">{{ overview.status.namespace }}</el-descriptions-item>
              <el-descriptions-item label="状态"><el-tag :type="statusTag(relStatus)" size="small" effect="plain">{{ relStatus || '-' }}</el-tag></el-descriptions-item>
              <el-descriptions-item label="当前版本">rev{{ relRevision }}（helm 版本记录 v{{ overview.status && overview.status.version || 1 }}）</el-descriptions-item>
              <el-descriptions-item label="Chart">{{ helmChartMeta.name }} <el-tag size="small" type="info" effect="plain">chart {{ helmChartMeta.version }}</el-tag></el-descriptions-item>
              <el-descriptions-item label="App 版本"><span style="font-family:monospace">{{ helmChartMeta.appVersion || '-' }}</span></el-descriptions-item>
              <el-descriptions-item label="首次部署">{{ fmtTime(overview.info && overview.info.first_deployed) }}</el-descriptions-item>
              <el-descriptions-item label="最后部署">{{ fmtTime((overview.info && overview.info.last_deployed) || relInfo.updated) }}</el-descriptions-item>
              <el-descriptions-item label="操作描述" :span="2">{{ (overview.info && overview.info.description) || '-' }}</el-descriptions-item>
              <el-descriptions-item label="实例标签" :span="2"><span style="font-family:monospace;font-size:12px">{{ overview.resources && overview.resources.selector ? overview.resources.selector : '-' }}</span></el-descriptions-item>
            </el-descriptions>
            <h4 style="margin:6px 0 8px;color:#303133">部署 NOTES（安装/升级时的使用说明）</h4>
            <pre class="notes-pre">{{ (overview.info && overview.info.notes) || '（无 NOTES）' }}</pre>
          </template>
          <el-empty v-else-if="!overviewLoading" description="详情加载失败或为空" />
        </el-tab-pane>
        <el-tab-pane name="resources">
          <template #label>关联资源<el-badge v-if="resCount > 0" :value="resCount" style="margin-left:4px" /></template>
          <div v-if="overview.resources && overview.resources.error" style="color:#f56c6c;font-size:13px">{{ overview.resources.error }}</div>
          <el-alert v-if="overview.resources && overview.resources.empty" type="info" :closable="false" show-icon
            :title="overview.resources.note || '未按实例标签查到关联资源'" style="margin-bottom:12px" />

          <template v-if="overview.resources && !overview.resources.empty">
            <h4 style="margin:8px 0 6px;color:#303133">工作负载（Deployment / StatefulSet / DaemonSet）</h4>
            <el-table :data="overview.resources.workloads || []" stripe size="small" style="margin-bottom:14px">
              <el-table-column label="类型" prop="kind" width="110"><template #default="{row}"><el-tag size="small" effect="plain">{{ row.kind }}</el-tag></template></el-table-column>
              <el-table-column label="名称" prop="name" min-width="180"><template #default="{row}"><span style="font-family:monospace">{{ row.name }}</span></template></el-table-column>
              <el-table-column label="副本（就绪/期望）" width="140">
                <template #default="{row}">
                  <span :style="{color: (row.ready||0) >= (row.desired||0) ? '#67c23a' : '#e6a23c', fontWeight:600}">{{ row.ready }}/{{ row.desired }}</span>
                  <span style="color:#909399;font-size:11px">（已更新 {{ row.updated }} · 可用 {{ row.available }}）</span>
                </template>
              </el-table-column>
              <el-table-column label="镜像" min-width="260"><template #default="{row}"><span style="font-family:monospace;font-size:12px">{{ row.images }}</span></template></el-table-column>
              <el-table-column label="年龄" prop="age" width="90" />
            </el-table>

            <h4 style="margin:8px 0 6px;color:#303133">Pod 明细</h4>
            <el-table :data="overview.resources.pods || []" stripe size="small" style="margin-bottom:14px">
              <el-table-column label="Pod 名称" prop="name" min-width="220"><template #default="{row}"><span style="font-family:monospace">{{ row.name }}</span></template></el-table-column>
              <el-table-column label="阶段" width="110">
                <template #default="{row}">
                  <el-tag :type="row.phase === 'Running' ? 'success' : (row.phase === 'Pending' ? 'warning' : 'info')" size="small" effect="plain">{{ row.phase }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column label="就绪" prop="ready" width="80" />
              <el-table-column label="重启" width="80">
                <template #default="{row}"><span :style="{color: (row.restarts||0) > 0 ? '#f56c6c' : 'inherit'}">{{ row.restarts }}</span></template>
              </el-table-column>
              <el-table-column label="节点" prop="node" width="130" />
              <el-table-column label="Pod IP" prop="ip" width="130" />
              <el-table-column label="镜像" min-width="220"><template #default="{row}"><span style="font-family:monospace;font-size:12px">{{ row.images }}</span></template></el-table-column>
              <el-table-column label="年龄" prop="age" width="90" />
            </el-table>

            <h4 style="margin:8px 0 6px;color:#303133">Service</h4>
            <el-table :data="overview.resources.services || []" stripe size="small" style="margin-bottom:14px">
              <el-table-column label="名称" prop="name" min-width="160"><template #default="{row}"><span style="font-family:monospace">{{ row.name }}</span></template></el-table-column>
              <el-table-column label="类型" prop="type" width="110" />
              <el-table-column label="ClusterIP" prop="clusterIP" width="140" />
              <el-table-column label="端口" min-width="220"><template #default="{row}"><span style="font-family:monospace;font-size:12px">{{ row.ports }}</span></template></el-table-column>
              <el-table-column label="年龄" prop="age" width="90" />
            </el-table>

            <h4 style="margin:8px 0 6px;color:#303133">Ingress</h4>
            <el-table v-if="(overview.resources.ingresses || []).length" :data="overview.resources.ingresses" stripe size="small" style="margin-bottom:14px">
              <el-table-column label="名称" prop="name" min-width="140"><template #default="{row}"><span style="font-family:monospace">{{ row.name }}</span></template></el-table-column>
              <el-table-column label="Hosts" min-width="200"><template #default="{row}"><span style="font-family:monospace">{{ row.hosts }}</span></template></el-table-column>
              <el-table-column label="后端" min-width="220"><template #default="{row}"><span style="font-family:monospace;font-size:12px">{{ row.backends }}</span></template></el-table-column>
              <el-table-column label="年龄" prop="age" width="90" />
            </el-table>
            <div v-else style="color:#909399;font-size:12px;margin-bottom:12px">（无 Ingress）</div>

            <h4 style="margin:8px 0 6px;color:#303133">存储 PVC</h4>
            <el-table v-if="(overview.resources.pvcs || []).length" :data="overview.resources.pvcs" stripe size="small" style="margin-bottom:14px">
              <el-table-column label="名称" prop="name" min-width="200"><template #default="{row}"><span style="font-family:monospace">{{ row.name }}</span></template></el-table-column>
              <el-table-column label="状态" prop="phase" width="110"><template #default="{row}"><el-tag :type="row.phase === 'Bound' ? 'success' : 'warning'" size="small" effect="plain">{{ row.phase }}</el-tag></template></el-table-column>
              <el-table-column label="容量" prop="capacity" width="110" />
              <el-table-column label="StorageClass" prop="storageClass" width="140" />
              <el-table-column label="年龄" prop="age" width="90" />
            </el-table>
            <div v-else style="color:#909399;font-size:12px;margin-bottom:12px">（无 PVC）</div>

            <h4 style="margin:8px 0 6px;color:#303133">配置（ConfigMap / Secret，仅元信息不展示内容）</h4>
            <el-table v-if="(overview.resources.configs || []).length" :data="overview.resources.configs" stripe size="small" style="margin-bottom:14px">
              <el-table-column label="类型" prop="kind" width="110"><template #default="{row}"><el-tag size="small" :type="row.kind === 'Secret' ? 'danger' : 'info'" effect="plain">{{ row.kind }}</el-tag></template></el-table-column>
              <el-table-column label="名称" prop="name" min-width="220"><template #default="{row}"><span style="font-family:monospace">{{ row.name }}</span></template></el-table-column>
              <el-table-column label="条目数" prop="data" width="90" />
              <el-table-column label="Secret 类型" prop="type" width="150"><template #default="{row}">{{ row.type || '-' }}</template></el-table-column>
              <el-table-column label="年龄" prop="age" width="90" />
            </el-table>
            <div v-else style="color:#909399;font-size:12px;margin-bottom:12px">（无关联 ConfigMap / Secret）</div>

            <h4 style="margin:8px 0 6px;color:#f56c6c">最近告警事件（type≠Normal，最多 15 条）</h4>
            <el-table v-if="(overview.resources.events || []).length" :data="overview.resources.events" stripe size="small">
              <el-table-column label="对象" prop="object" min-width="200"><template #default="{row}"><span style="font-family:monospace">{{ row.object }}</span></template></el-table-column>
              <el-table-column label="原因" prop="reason" width="130"><template #default="{row}"><el-tag size="small" type="danger" effect="plain">{{ row.reason }}</el-tag></template></el-table-column>
              <el-table-column label="消息" min-width="300"><template #default="{row}">{{ row.message }}</template></el-table-column>
              <el-table-column label="次数" prop="count" width="70" />
              <el-table-column label="最后发生" prop="lastAt" width="160" />
            </el-table>
            <div v-else style="color:#67c23a;font-size:12px">✓ 无告警事件，关联资源一切正常</div>
          </template>
        </el-tab-pane>
        <el-tab-pane label="用户 Values" name="values">
          <div style="margin-bottom:8px;font-size:12px;color:#909399">helm get values（用户覆盖值）· 打开抽屉时自动加载</div>
          <el-input v-model="detailValues" type="textarea" :rows="24" readonly :input-style="{fontFamily:'monospace',fontSize:'13px'}" />
        </el-tab-pane>
        <el-tab-pane label="Manifest" name="manifest">
          <div style="margin-bottom:8px;font-size:12px;color:#909399">helm get manifest（该 Release 渲染出的全部 K8s 资源 YAML）</div>
          <el-input v-model="detailManifest" type="textarea" :rows="24" readonly :input-style="{fontFamily:'monospace',fontSize:'13px'}" />
        </el-tab-pane>
      </el-tabs>
    </el-drawer>

    <!-- 历史抽屉 -->
    <el-drawer v-model="historyVisible" :title="'发布历史 · ' + (historyRow ? historyRow.namespace + '/' + historyRow.name : '')" size="55%">
      <el-table :data="history" stripe size="small" v-loading="historyLoading">
        <el-table-column label="版本" width="90"><template #default="{row}">rev{{ row.revision }}</template></el-table-column>
        <el-table-column label="状态" width="120">
          <template #default="{row}"><el-tag :type="statusTag(row.status)" size="small" effect="plain">{{ row.status }}</el-tag></template>
        </el-table-column>
        <el-table-column label="Chart" min-width="180"><template #default="{row}">{{ row.chart }}</template></el-table-column>
        <el-table-column label="描述" min-width="180"><template #default="{row}">{{ row.description }}</template></el-table-column>
        <el-table-column label="时间" width="170"><template #default="{row}">{{ fmtTime(row.updated) }}</template></el-table-column>
      </el-table>
    </el-drawer>

    <!-- 回滚弹窗 -->
    <el-dialog v-model="rollbackVisible" title="回滚 Release" width="480px">
      <div v-if="rollbackRow">
        <p style="margin:0 0 12px;font-size:13px">
          将 <b style="font-family:monospace">{{ rollbackRow.namespace }}/{{ rollbackRow.name }}</b>
          回滚到指定版本（当前 rev{{ rollbackRow.revision }}）：
        </p>
        <el-select v-model="rollbackRevision" placeholder="选择目标版本" style="width:100%">
          <el-option v-for="h in history.filter(x => x.status !== 'failed')" :key="h.revision"
            :label="'rev' + h.revision + ' · ' + fmtTime(h.updated) + ' · ' + (h.description||'')" :value="Number(h.revision)" />
        </el-select>
        <el-alert type="warning" :closable="false" style="margin-top:12px" show-icon
          title="回滚会重新部署到历史版本的配置，生产服务请确认后再执行" />
      </div>
      <template #footer>
        <el-button @click="rollbackVisible=false">取消</el-button>
        <el-button type="warning" :loading="acting" @click="doRollback">执行回滚</el-button>
      </template>
    </el-dialog>

    <!-- 卸载确认弹窗 -->
    <el-dialog v-model="uninstallVisible" title="卸载 Release（危险）" width="480px">
      <div v-if="uninstallRow">
        <el-alert type="error" :closable="false" show-icon style="margin-bottom:12px"
          title="卸载将删除该 Release 的全部 K8s 资源（Deployment/Service/PVC 保留策略视 chart 而定），业务将中断" />
        <p style="font-size:13px;margin:0 0 8px">请输入 release 名称 <b style="font-family:monospace">{{ uninstallRow.name }}</b> 确认：</p>
        <el-input v-model="uninstallConfirm" placeholder="输入 release 名称确认" />
      </div>
      <template #footer>
        <el-button @click="uninstallVisible=false">取消</el-button>
        <el-button type="danger" :disabled="uninstallConfirm !== (uninstallRow && uninstallRow.name)" :loading="acting" @click="doUninstall">确认卸载</el-button>
      </template>
    </el-dialog>

    <!-- 备份中心抽屉 -->
    <el-drawer v-model="backupCenterVisible" title="Helm 备份中心（Release 全关联信息快照）" size="78%">
      <el-alert type="info" :closable="false" show-icon style="margin-bottom:12px"
        title="每次备份完整保存：helm 元信息 / 用户 Values / 合并 Values / Manifest / NOTES / 全部发布历史 / 关联 K8s 资源与告警事件 / 本地 Chart values 源文件，并生成带 sha256 校验的备份清单，操作人与时间全程留痕"
        :description="'备份存储位置（服务器）：' + backupRoot" />
      <!-- 定时备份状态：每天 00:30/06:30/12:30/18:30 自动全量备份 + 异地副本 -->
      <el-card shadow="never" style="margin-bottom:12px">
        <template #header>
          <div style="display:flex;align-items:center;gap:8px">
            <span style="font-weight:600">定时备份状态</span>
            <el-tag :type="backupStatus.enabled ? 'success' : 'info'" size="small" effect="plain">
              {{ backupStatus.enabled ? '运行中 · 每天 4 次' : '未启用' }}
            </el-tag>
            <span style="margin-left:auto;font-size:12px;color:#909399">00:30 / 06:30 / 12:30 / 18:30（与 etcd 备份同步）</span>
          </div>
        </template>
        <div v-if="backupStatus.enabled" style="display:flex;gap:24px;flex-wrap:wrap;font-size:13px">
          <div><div style="color:#909399;font-size:12px">最近成功批次</div><b style="font-family:monospace">{{ backupStatus.lastSuccess?.batch || '-' }}</b></div>
          <div><div style="color:#909399;font-size:12px">Release 成功数</div><b>{{ backupStatus.lastSuccess?.success ?? '-' }} / {{ backupStatus.lastSuccess?.total ?? '-' }}</b></div>
          <div><div style="color:#909399;font-size:12px">耗时</div><b>{{ backupStatus.lastSuccess?.elapsed ?? '-' }}s</b></div>
          <div><div style="color:#909399;font-size:12px">异地副本</div><b>{{ (backupStatus.remoteHosts || []).join(', ') || '未配置' }}</b></div>
        </div>
        <el-alert v-if="backupStatus.lastFailed" type="error" :closable="false" show-icon style="margin-top:10px"
          :title="'最近一次失败: ' + backupStatus.lastFailed" />
        <!-- 最近批次历史 -->
        <div v-if="(backupStatus.recentBatches||[]).length" style="margin-top:12px">
          <div style="font-size:12px;color:#909399;margin-bottom:6px">最近批次（最多 8 次）：</div>
          <div style="display:flex;gap:6px;flex-wrap:wrap">
            <el-tag v-for="b in backupStatus.recentBatches" :key="b.batch" size="small" effect="plain"
              :type="b.failed > 0 ? 'warning' : 'success'">
              {{ b.batch }} · {{ b.success }}/{{ b.total }}
            </el-tag>
          </div>
        </div>
        <!-- 运行日志末 30 行，可折叠 -->
        <el-collapse style="margin-top:12px">
          <el-collapse-item title="查看最近运行日志（30 行）" name="logs">
            <pre style="margin:0;font-size:11px;line-height:1.5;white-space:pre-wrap;color:#606266;max-height:260px;overflow:auto">{{ (backupStatus.recentLogs||[]).join('\n') }}</pre>
          </el-collapse-item>
        </el-collapse>
      </el-card>
      <div style="display:flex;gap:8px;margin-bottom:12px">
        <el-button type="warning" :loading="backupAllLoading" @click="backupAllNow">全量备份（全部 Release）</el-button>
        <el-button @click="loadBackups">刷新</el-button>
      </div>
      <el-table :data="backupGroups" stripe size="small" v-loading="backupLoading" row-key="name">
        <el-table-column type="expand">
          <template #default="{row}">
            <el-table :data="row.snaps" size="small" style="margin:4px 12px 8px 12px">
              <el-table-column label="快照时间" prop="created_at" width="160" />
              <el-table-column label="版本" width="70"><template #default="{row:s}">rev{{ s.revision }}</template></el-table-column>
              <el-table-column label="Chart" min-width="140"><template #default="{row:s}">{{ s.chart || '-' }}</template></el-table-column>
              <el-table-column label="状态" width="100"><template #default="{row:s}"><el-tag :type="statusTag(s.status)" size="small" effect="plain">{{ s.status || '-' }}</el-tag></template></el-table-column>
              <el-table-column label="文件数" prop="files" width="70" />
              <el-table-column label="大小" width="90"><template #default="{row:s}">{{ fmtSize(s.size) }}</template></el-table-column>
              <el-table-column label="操作人" prop="operator" width="100" />
              <el-table-column label="操作" width="220">
                <template #default="{row:s}">
                  <el-button link type="primary" size="small" @click="viewSnap(s)">查看文件</el-button>
                  <el-button link type="success" size="small" @click="downloadSnap(s)">下载</el-button>
                  <el-button link type="danger" size="small" @click="deleteSnap(s)">删除</el-button>
                </template>
              </el-table-column>
            </el-table>
          </template>
        </el-table-column>
        <el-table-column label="Release" min-width="170">
          <template #default="{row}"><span style="font-family:monospace;font-weight:600">{{ row.name }}</span></template>
        </el-table-column>
        <el-table-column label="Namespace" prop="namespace" width="140" />
        <el-table-column label="备份数" width="80">
          <template #default="{row}"><el-tag size="small" effect="plain">{{ row.snaps.length }}</el-tag></template>
        </el-table-column>
        <el-table-column label="最新备份" min-width="180">
          <template #default="{row}">{{ row.snaps.length ? row.snaps[0].created_at + '（' + (row.snaps[0].operator || '-') + '）' : '-' }}</template>
        </el-table-column>
        <el-table-column label="最新版本" width="90"><template #default="{row}">{{ row.snaps.length ? 'rev' + row.snaps[0].revision : '-' }}</template></el-table-column>
        <el-table-column label="占用" width="90"><template #default="{row}">{{ fmtSize(row.total_size) }}</template></el-table-column>
      </el-table>

      <!-- 快照文件详情 -->
      <el-drawer v-model="snapDetailVisible" :title="'快照详情 · ' + (snapDetail ? snapDetail.path : '')" size="55%" append-to-body>
        <template v-if="snapDetail">
          <el-descriptions :column="2" border size="small" style="margin-bottom:12px">
            <el-descriptions-item label="备份时间">{{ snapDetail.created_at }}</el-descriptions-item>
            <el-descriptions-item label="操作人">{{ snapDetail.operator || '-' }}</el-descriptions-item>
            <el-descriptions-item label="版本">rev{{ snapDetail.revision }}</el-descriptions-item>
            <el-descriptions-item label="Chart">{{ snapDetail.chart || '-' }}（app {{ snapDetail.app_version || '-' }}）</el-descriptions-item>
          </el-descriptions>
          <div style="display:flex;gap:8px;margin-bottom:10px">
            <el-button size="small" type="success" @click="downloadSnap(snapDetail)">下载整个快照（tar.gz）</el-button>
          </div>
          <div style="margin-bottom:8px;font-size:12px;color:#909399">点击文件查看内容（{{ snapDetail.file_names.length }} 个，清单与 sha256 见 backup-manifest.json）：</div>
          <div style="display:flex;flex-wrap:wrap;gap:6px;margin-bottom:12px">
            <el-tag v-for="f in snapDetail.file_names" :key="f" size="small" style="cursor:pointer;user-select:none"
              :type="snapFile === f ? 'warning' : 'info'" effect="plain" @click="viewFile(f)">{{ f }}</el-tag>
          </div>
          <div v-if="snapFileName" style="margin-bottom:6px;font-family:monospace;font-size:13px;font-weight:600">{{ snapFileName }}</div>
          <el-input v-model="snapFileContent" type="textarea" :rows="22" readonly :input-style="{fontFamily:'monospace',fontSize:'13px'}" />
        </template>
      </el-drawer>
    </el-drawer>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import api from '../api'

const loading = ref(false)
const releases = ref([])
const summary = ref({})
const keyword = ref('')
const lastUpdated = ref('')
const nsFilter = ref('')
const statusFilter = ref('')

const appsCount = ref(0)

const detailVisible = ref(false)
const detail = ref(null)
const detailTab = ref('overview')
const detailValues = ref('')
const detailManifest = ref('')
const overview = ref({})
const overviewLoading = ref(false)

const historyVisible = ref(false)
const historyRow = ref(null)
const history = ref([])
const historyLoading = ref(false)

const rollbackVisible = ref(false)
const rollbackRow = ref(null)
const rollbackRevision = ref(null)
const uninstallVisible = ref(false)
const uninstallRow = ref(null)
const uninstallConfirm = ref('')
const acting = ref(false)

const editingPath = ref('')
const fileContent = ref('')
const editingMtime = ref('')
const saving = ref(false)
const syncing = ref(false)
const syncingAll = ref(false)
const sortProp = ref('')
const sortOrder = ref('')

const editable = computed(() => /\.(yaml|yml|md|txt|tpl)$/.test(editingPath.value))
const syncApp = computed(() => {
  const m = /^apps\/(.+)\.ya?ml$/.exec(editingPath.value)
  return m ? m[1] : ''
})

// 后端 overview 已用 helm list 合并补齐 chart/app_version/revision/status（部分 helm 版本 status -o json 缺这些）
const relInfo = computed(() => overview.value.release || {})
const relStatus = computed(() => relInfo.value.status || (overview.value.info && overview.value.info.status) || '')
const relRevision = computed(() => relInfo.value.revision || '-')

const helmChartMeta = computed(() => {
  const rel = overview.value.release || {}
  if (rel.chart) {
    const p = parseChart(rel.chart)
    return { name: p.name, version: p.version, appVersion: rel.app_version || '' }
  }
  const st = overview.value.status || {}
  const ch = st.chart
  if (ch && typeof ch === 'object') {
    const md = ch.metadata || ch
    return { name: md.name || '', version: md.version || '', appVersion: md.appVersion || '' }
  }
  if (typeof ch === 'string') {
    const p = parseChart(ch)
    return { name: p.name, version: p.version, appVersion: st.app_version || '' }
  }
  return { name: '-', version: '-', appVersion: '-' }
})

const resCount = computed(() => {
  const r = overview.value.resources || {}
  return (r.workloads || []).length + (r.pods || []).length + (r.services || []).length +
    (r.ingresses || []).length + (r.pvcs || []).length + (r.configs || []).length + (r.events || []).length
})

const otherCount = computed(() => Number(summary.value.other) || 0)

const nsOptions = computed(() => [...new Set(releases.value.map(r => r.namespace).filter(Boolean))].sort())
const statusOptions = computed(() => [...new Set(releases.value.map(r => r.status).filter(Boolean))].sort())

const filteredReleases = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  let list = releases.value
  if (nsFilter.value) list = list.filter(r => r.namespace === nsFilter.value)
  if (statusFilter.value) list = list.filter(r => r.status === statusFilter.value)
  if (kw) list = list.filter(r =>
    String(r.name).toLowerCase().includes(kw) ||
    String(r.namespace).toLowerCase().includes(kw) ||
    String(r.chart).toLowerCase().includes(kw) ||
    String(r.app_version || '').toLowerCase().includes(kw))
  if (sortProp.value) {
    const p = sortProp.value, dir = sortOrder.value === 'ascending' ? 1 : -1
    list = [...list].sort((a, b) => String(a[p]||'').localeCompare(String(b[p]||'')) * dir)
  }
  return list
})

function onSort({ prop, order }) { sortProp.value = prop; sortOrder.value = order }

function rowClass({ row }) {
  return row.status === 'failed' ? 'helm-row-failed' : ''
}

function statusTag(s) {
  if (s === 'deployed') return 'success'
  if (s === 'failed') return 'danger'
  if (['pending-install','pending-upgrade','pending-rollback'].includes(s)) return 'warning'
  return 'info'
}

function parseChart(c) {
  const s = String(c || '')
  const i = s.lastIndexOf('-')
  if (i <= 0) return { name: s || '-', version: '-' }
  return { name: s.slice(0, i), version: s.slice(i + 1) }
}

function fmtTime(t) {
  if (!t) return '-'
  const d = new Date(String(t).replace(/(\d{2}:\d{2}:\d{2})\.?\d*/, '$1'))
  return isNaN(d.getTime()) ? String(t) : d.toLocaleString('zh-CN', { hour12: false })
}
function fmtSize(n) {
  if (!n) return ''
  if (n < 1024) return n + ' B'
  if (n < 1024*1024) return (n/1024).toFixed(1) + ' KB'
  return (n/1024/1024).toFixed(1) + ' MB'
}

async function loadAll() {
  loading.value = true
  try {
    const data = await api.get('/helm/releases')
    releases.value = data.releases || []
    summary.value = data.summary || {}
    lastUpdated.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
  } catch (e) { /* 拦截器已提示 */ }
  finally { loading.value = false }
}

async function countApps() {
  try {
    const data = await api.get('/helm/charts', { params: { path: 'apps' }, silent: true })
    appsCount.value = (data.files || []).filter(f => !f.dir).length
  } catch (e) {}
}

async function loadNode(node, resolve) {
  const path = node.level === 0 ? '' : node.data.path
  try {
    const data = await api.get('/helm/charts', { params: { path } })
    resolve((data.files || []).map(f => ({ ...f, leaf: !f.dir })))
  } catch (e) { resolve([]) }
}
function isLeaf(data) { return !data.dir }

async function onNodeClick(data) {
  if (data.dir || data.name === '.git') return
  editingPath.value = data.path
  await reloadFile()
}

async function reloadFile() {
  try {
    const data = await api.get('/helm/valuesfile', { params: { path: editingPath.value } })
    fileContent.value = data.content
    editingMtime.value = data.mtime
  } catch (e) {}
}

async function saveFile() {
  saving.value = true
  try {
    await api.post('/helm/valuesfile', { path: editingPath.value, content: fileContent.value })
    ElMessage.success('已保存并 git 提交留痕')
  } catch (e) {}
  finally { saving.value = false }
}

async function syncAppNow() {
  const app = syncApp.value
  syncing.value = true
  try {
    const data = await api.post('/helm/sync', { app }, { timeout: 300000 })
    ElMessage.success('同步完成：' + (data.message || app))
    loadAll()
  } catch (e) {}
  finally { syncing.value = false }
}

async function syncAll() {
  try {
    await ElMessageBox.confirm('全量同步会按 apps/ 下所有 values 逐个执行 helm upgrade（--reset-then-reuse-values），确认继续？', '全量同步', { type: 'warning' })
  } catch (e) { return }
  syncingAll.value = true
  try {
    const data = await api.post('/helm/sync-all', {}, { timeout: 600000 })
    ElMessage.success('全量同步完成')
    loadAll()
  } catch (e) {}
  finally { syncingAll.value = false }
}

// 全景详情：overview（helm status 元信息 + 关联资源/事件）+ values + manifest 三路并行
async function openDetail(row) {
  detail.value = row
  detailTab.value = 'overview'
  detailVisible.value = true
  detailValues.value = '加载中...'
  detailManifest.value = ''
  overview.value = {}
  overviewLoading.value = true
  const base = `/helm/releases/${row.namespace}/${row.name}`
  api.get(`${base}/overview`, { timeout: 60000 })
    .then(d => { overview.value = d || {} })
    .catch(e => { overview.value = { status: null, resources: { error: '全景详情读取失败' } } })
    .finally(() => { overviewLoading.value = false })
  api.get(`${base}/values`, { silent: true })
    .then(d => { detailValues.value = d.values || '(空)' })
    .catch(() => { detailValues.value = '读取失败' })
  api.get(`${base}/manifest`, { silent: true, timeout: 60000 })
    .then(d => { detailManifest.value = d.manifest || '(空)' })
    .catch(() => { detailManifest.value = '读取失败' })
}

async function openHistory(row) {
  historyRow.value = row; historyVisible.value = true; historyLoading.value = true
  try {
    const data = await api.get(`/helm/releases/${row.namespace}/${row.name}/history`)
    history.value = data.history || []
  } catch (e) { history.value = [] }
  finally { historyLoading.value = false }
}

async function openRollback(row) {
  rollbackRow.value = row; rollbackRevision.value = null; rollbackVisible.value = true
  // 复用历史数据供选择
  historyRow.value = row
  const data = await api.get(`/helm/releases/${row.namespace}/${row.name}/history`, { silent: true }).catch(() => null)
  history.value = (data && data.history) || []
}

async function doRollback() {
  if (!rollbackRevision.value) { ElMessage.warning('请选择目标版本'); return }
  acting.value = true
  try {
    const data = await api.post(`/helm/releases/${rollbackRow.value.namespace}/${rollbackRow.value.name}/rollback`,
      { revision: rollbackRevision.value }, { timeout: 120000 })
    ElMessage.success(data.message || '回滚完成')
    rollbackVisible.value = false
    loadAll()
  } catch (e) {}
  finally { acting.value = false }
}

function openUninstall(row) {
  uninstallRow.value = row; uninstallConfirm.value = ''; uninstallVisible.value = true
}

async function doUninstall() {
  acting.value = true
  try {
    const data = await api.post(`/helm/releases/${uninstallRow.value.namespace}/${uninstallRow.value.name}/uninstall`,
      { confirm: uninstallRow.value.name }, { timeout: 120000 })
    ElMessage.success(data.message || '卸载完成')
    uninstallVisible.value = false
    loadAll()
  } catch (e) {}
  finally { acting.value = false }
}

// ===== 备份中心 =====
const backupCenterVisible = ref(false)
const backupLoading = ref(false)
const backupAllLoading = ref(false)
const backupGroups = ref([])
const backupRoot = ref('')
const backupStatus = ref({ enabled: false, recentBatches: [], recentLogs: [], remoteHosts: [] })
const snapDetailVisible = ref(false)
const snapDetail = ref(null)
const snapFile = ref('')
const snapFileName = ref('')
const snapFileContent = ref('')

async function loadBackups() {
  backupLoading.value = true
  try {
    const [data, status] = await Promise.all([
      api.get('/helm/backups'),
      api.get('/helm/backup-status', { silent: true })
    ])
    backupGroups.value = data.groups || []
    backupRoot.value = data.root || ''
    backupStatus.value = status || backupStatus.value
  } catch (e) {
    // 状态接口失败不影响备份列表展示
    try {
      const data = await api.get('/helm/backups')
      backupGroups.value = data.groups || []
      backupRoot.value = data.root || ''
    } catch (e2) {}
  }
  finally { backupLoading.value = false }
}

async function backupOne(row) {
  try {
    await ElMessageBox.confirm(
      `将备份 ${row.namespace}/${row.name} 的全部关联信息：元信息、用户/合并 Values、Manifest、NOTES、发布历史、关联 K8s 资源与告警事件${row.managed ? '、本地 Chart values 源文件' : ''}，并生成带 sha256 的备份清单。继续？`,
      '备份 Release', { type: 'info' })
  } catch (e) { return }
  try {
    const data = await api.post(`/helm/releases/${row.namespace}/${row.name}/backup`, {}, { timeout: 180000 })
    ElMessage.success(data.message || '备份完成')
    backupCenterVisible.value = true
    loadBackups()
  } catch (e) {}
}

async function backupAllNow() {
  try {
    await ElMessageBox.confirm('全量备份会逐个对集群全部 Release 执行完整快照（15 个 release 约需 1~2 分钟），确认继续？', '全量备份', { type: 'warning' })
  } catch (e) { return }
  backupAllLoading.value = true
  try {
    const data = await api.post('/helm/backup-all', {}, { timeout: 600000 })
    const fails = (data.results || []).filter(r => !r.ok)
    let html = '<div style="text-align:left;font-size:13px">' + (data.message || '') + '<br/>'
    for (const r of (data.results || [])) {
      html += (r.ok ? '✓ ' : '✗ ') + r.namespace + '/' + r.name + (r.ok ? '（' + r.files + ' 个文件）' : '：' + (r.error || '')) + '<br/>'
    }
    html += '</div>'
    ElMessageBox.alert(html, '全量备份结果', { dangerouslyUseHTMLString: true })
    if (fails.length === 0) loadBackups()
  } catch (e) {}
  finally { backupAllLoading.value = false }
}

function viewSnap(s) {
  snapDetail.value = s
  snapFile.value = ''
  snapFileName.value = ''
  snapFileContent.value = ''
  snapDetailVisible.value = true
}

async function viewFile(f) {
  snapFile.value = f
  snapFileName.value = f
  snapFileContent.value = '加载中...'
  try {
    const data = await api.get('/helm/backups/file', { params: { path: snapDetail.value.path + '/' + f }, silent: true })
    snapFileContent.value = data.content
  } catch (e) {
    snapFileContent.value = '读取失败：' + (e?.response?.data?.error || e.message)
  }
}

async function downloadSnap(s) {
  try {
    const res = await fetch('/api/helm/backups/download?path=' + encodeURIComponent(s.path), {
      headers: { Authorization: 'Bearer ' + localStorage.getItem('k8m_token') }
    })
    if (!res.ok) { ElMessage.error('下载失败：HTTP ' + res.status); return }
    const blob = await res.blob()
    const a = document.createElement('a')
    a.href = URL.createObjectURL(blob)
    a.download = 'helm-backup-' + s.path.replace(/\//g, '-') + '.tar.gz'
    a.click()
    URL.revokeObjectURL(a.href)
  } catch (e) { ElMessage.error('下载失败：' + e.message) }
}

async function deleteSnap(s) {
  const relName = s.path.split('/')[1]
  try {
    await ElMessageBox.prompt(`将删除快照 ${s.path}（${fmtSize(s.size)}）。请输入 release 名称 <b>${relName}</b> 确认：`, '删除备份快照',
      { type: 'warning', dangerouslyUseHTMLString: true, inputPattern: new RegExp('^' + relName + '$'), inputErrorMessage: '请输入正确的 release 名称' })
  } catch (e) { return }
  try {
    const data = await api.delete('/helm/backups', { params: { path: s.path }, data: { confirm: relName } })
    ElMessage.success(data.message || '已删除')
    loadBackups()
  } catch (e) {}
}

onMounted(() => { loadAll(); countApps() })
</script>

<style scoped>
.notes-pre {
  background: #f5f7fa;
  border: 1px solid #e4e7ed;
  border-radius: 6px;
  padding: 12px;
  font-size: 12px;
  line-height: 1.7;
  font-family: monospace;
  white-space: pre-wrap;
  word-break: break-all;
  max-height: 360px;
  overflow: auto;
  margin: 0;
}
:deep(.helm-row-failed) { background: #fef0f0; }
</style>
