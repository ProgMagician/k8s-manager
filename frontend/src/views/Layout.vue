<template>
  <div class="layout-wrapper">
    <div class="topbar">
      <div class="brand">
        <span class="k8s-mark">K8</span>
        <span>K8S 集群管理平台</span>
      </div>
      <div class="cluster-tag">
        <span class="status-dot status-ready"></span>
        集群 v{{ version }} · {{ nodeCount }} 节点
      </div>
      <div class="spacer"></div>
      <el-button type="primary" size="small" plain @click="$router.push('/monitoring')">
        <el-icon><TrendCharts /></el-icon>&nbsp;监控中心
      </el-button>
      <el-button type="info" size="small" plain @click="$router.push('/logs')">
        <el-icon><Tickets /></el-icon>&nbsp;日志中心
      </el-button>
      <el-button type="warning" size="small" plain @click="$router.push('/inspection')">
        <el-icon><Document /></el-icon>&nbsp;巡检报告
      </el-button>
      <el-button type="success" size="small" plain @click="$router.push('/aiops')">
        <el-icon><MagicStick /></el-icon>&nbsp;AIOps
      </el-button>
      <el-button type="primary" size="small" plain @click="$router.push('/fusion/overview')">
        <el-icon><Cloudy /></el-icon>&nbsp;融合中心
      </el-button>
      <el-button size="small" plain @click="$router.push('/create')">
        <el-icon><Plus /></el-icon>&nbsp;创建服务
      </el-button>
      <el-button size="small" plain @click="$router.push('/terminal')">
        <el-icon><Monitor /></el-icon>&nbsp;Web 终端
      </el-button>
      <div class="user-area">
        <!-- 主题切换：点击调色板图标选择主题，选择即时生效并记住 -->
        <el-dropdown trigger="click" @command="switchTheme">
          <el-button size="small" circle title="切换主题" class="theme-switch-btn">
            <el-icon><Brush /></el-icon>
          </el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item v-for="t in themes" :key="t.key" :command="t.key">
                <span>{{ t.name }}</span>
                <span v-if="t.key === currentTheme" style="color:#67c23a;margin-left:6px">✓ 当前</span>
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
        <el-avatar :size="28" style="background:var(--brand-mark-bg);color:var(--topbar-text)">{{ username.charAt(0).toUpperCase() }}</el-avatar>
        <el-dropdown @command="handleCommand">
          <span style="cursor:pointer">{{ username }}<el-tag size="small" style="margin-left:6px" :type="roleTag">{{ roleName }}</el-tag> <el-icon><ArrowDown /></el-icon></span>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="users" v-if="role === 'admin'">用户与角色</el-dropdown-item>
              <el-dropdown-item command="settings" v-if="role === 'admin'">平台设置</el-dropdown-item>
              <el-dropdown-item command="about">系统信息</el-dropdown-item>
              <el-dropdown-item command="logout" divided>退出登录</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </div>
    </div>
    <div class="body-row">
      <div class="sidebar" :class="{ collapsed }">
        <!-- 收起/展开按钮：侧栏可折叠成 64px 图标条，状态记忆在 localStorage -->
        <div class="sidebar-toggle" @click="toggleSidebar" :title="collapsed ? '展开菜单' : '收起菜单'">
          <el-icon><component :is="collapsed ? 'Expand' : 'Fold'" /></el-icon>
        </div>
        <el-menu
          :default-active="$route.path"
          router
          :default-openeds="openeds"
          unique-opened
          :collapse="collapsed"
          :collapse-transition="false"
          :background-color="menuBg"
          :text-color="menuText"
          :active-text-color="menuActive"
        >
          <template v-for="route in visibleMenuRoutes" :key="route.path">
            <el-menu-item v-if="!route.children || route.children.length === 0" :index="route.path">
              <el-icon><component :is="route.meta?.icon || 'Document'" /></el-icon>
              <span>{{ route.meta?.title || route.name }}</span>
            </el-menu-item>
            <el-sub-menu v-else :index="route.path">
              <template #title>
                <el-icon><component :is="route.meta?.icon || 'Folder'" /></el-icon>
                <span>{{ route.meta?.title || route.name }}</span>
              </template>
              <el-menu-item v-for="child in route.children" :key="child.path" :index="child.path">
                <el-icon><component :is="child.meta?.icon || 'Document'" /></el-icon>
                <span>{{ child.meta?.title || child.name }}</span>
              </el-menu-item>
            </el-sub-menu>
          </template>
        </el-menu>
      </div>
      <div class="content">
        <div class="breadcrumb">
          <el-breadcrumb separator="/">
            <el-breadcrumb-item :to="{ path: '/dashboard' }">首页</el-breadcrumb-item>
            <el-breadcrumb-item v-if="$route.meta?.title">{{ $route.meta.title }}</el-breadcrumb-item>
          </el-breadcrumb>
        </div>
        <router-view />
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, ref, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { useUserStore } from '../store'
import { ElMessage } from 'element-plus'
import api from '../api'
import { THEMES, getCurrentTheme, applyTheme } from '../theme'

const router = useRouter()
const store = useUserStore()
const username = computed(() => store.username || 'admin')
const role = computed(() => store.role || 'admin')
const roleName = computed(() => ({ admin: '管理员', operator: '运维', viewer: '只读' })[role.value] || role.value)
const roleTag = computed(() => role.value === 'admin' ? 'danger' : role.value === 'operator' ? 'warning' : 'info')
const version = ref('1.27.6')
const nodeCount = ref(0)
// 侧栏折叠：默认展开；收起后只剩 64px 图标条（hover 出子菜单弹层），状态记忆
const collapsed = ref(localStorage.getItem('k8m_sidebar_collapsed') === '1')
function toggleSidebar() {
  collapsed.value = !collapsed.value
  localStorage.setItem('k8m_sidebar_collapsed', collapsed.value ? '1' : '0')
}

// —— 主题切换 ——
const themes = THEMES
const currentTheme = ref(getCurrentTheme())
// el-menu 的颜色属性是内联样式，不会读 CSS 变量，所以按主题显式传值
const menuBg = computed(() => currentTheme.value === 'spongebob' ? '#fff9e0' : '#ffffff')
const menuText = computed(() => currentTheme.value === 'spongebob' ? '#4a3b1f' : '#303133')
const menuActive = computed(() => currentTheme.value === 'spongebob' ? '#e6a23c' : '#326ce5')

function switchTheme(key) {
  currentTheme.value = applyTheme(key)   // 写 html 属性 + localStorage，即时生效
  const t = themes.find(x => x.key === key)
  ElMessage.success('已切换主题：' + (t ? t.name : key))
}

// 菜单结构（与路由对应，顺序可控）。原 30 个一级项全部平铺导致侧栏一列拉到底，
// 现重组为「3 个直达项 + 7 个分组」，默认只展开当前路由所在分组（unique-opened）。
const menuRoutes = [
  { path: '/dashboard', meta: { title: 'Dashboard 概览', icon: 'DataLine' } },
  { path: '/platform', meta: { title: '平台管理', icon: 'Grid' } },
  { path: '/nodes', meta: { title: '节点管理', icon: 'Monitor' } },
  { path: '/workload', meta: { title: '应用与工作负载', icon: 'Box' }, children: [
    { path: '/create', meta: { title: '创建服务', icon: 'Plus' } },
    { path: '/resource/deployments', meta: { title: '部署 Deployment', icon: 'Files' } },
    { path: '/resource/statefulsets', meta: { title: '有状态集 StatefulSet', icon: 'Coin' } },
    { path: '/resource/daemonsets', meta: { title: '守护集 DaemonSet', icon: 'Monitor' } },
    { path: '/resource/replicasets', meta: { title: '副本集 ReplicaSet', icon: 'CopyDocument' } },
    { path: '/resource/pods', meta: { title: '容器组 Pod', icon: 'Box' } },
    { path: '/resource/jobs', meta: { title: '任务 Job', icon: 'Timer' } },
    { path: '/resource/cronjobs', meta: { title: '定时任务 CronJob', icon: 'AlarmClock' } }
  ]},
  { path: '/network', meta: { title: '服务与网络', icon: 'Connection' }, children: [
    { path: '/resource/services', meta: { title: '服务 Service', icon: 'Link' } },
    { path: '/resource/ingresses', meta: { title: '路由 Ingress', icon: 'Guide' } },
    { path: '/resource/networkpolicies', meta: { title: '网络策略 NetworkPolicy', icon: 'Lock' } },
    { path: '/topology', meta: { title: '服务拓扑', icon: 'Share' } },
    { path: '/networktopology', meta: { title: '网络拓扑', icon: 'Connection' } }
  ]},
  { path: '/config', meta: { title: '配置与存储', icon: 'Setting' }, children: [
    { path: '/resource/configmaps', meta: { title: '配置字典 ConfigMap', icon: 'Document' } },
    { path: '/resource/secrets', meta: { title: '密钥 Secret', icon: 'Lock' } },
    { path: '/resource/namespaces', meta: { title: '命名空间 Namespace', icon: 'Folder' } },
    { path: '/resource/persistentvolumeclaims', meta: { title: '存储声明 PVC', icon: 'FolderChecked' } },
    { path: '/resource/persistentvolumes', meta: { title: '存储卷 PV', icon: 'FolderOpened' } },
    { path: '/resource/storageclasses', meta: { title: '存储类 StorageClass', icon: 'Files' } }
  ]},
  { path: '/governance', meta: { title: '安全与治理', icon: 'Lock' }, children: [
    { path: '/resource/horizontalpodautoscalers', meta: { title: '弹性伸缩 HPA', icon: 'TrendCharts' } },
    { path: '/resource/poddisruptionbudgets', meta: { title: '中断预算 PDB', icon: 'AlarmClock' } },
    { path: '/resource/resourcequotas', meta: { title: '资源配额 Quota', icon: 'Coin' } },
    { path: '/resource/limitranges', meta: { title: '限制范围 LimitRange', icon: 'ScaleToOriginal' } },
    { path: '/resource/priorityclasses', meta: { title: '优先级 PriorityClass', icon: 'Sort' } },
    { path: '/governance/certs', meta: { title: '证书管理', icon: 'Key' } },
    { path: '/security', meta: { title: 'SSH 安全防御', icon: 'Lock' } }
  ]},
  { path: '/fusion', meta: { title: '云原生融合中心', icon: 'Cloudy' }, children: [
    { path: '/fusion/overview', meta: { title: '能力全景', icon: 'DataAnalysis' } },
    { path: '/fusion/dr', meta: { title: '六层容灾中心', icon: 'Stamp' } },
    { path: '/fusion/edge', meta: { title: '边缘站点', icon: 'Connection' } },
    { path: '/fusion/dataservices', meta: { title: '数据服务', icon: 'Coin' } },
    { path: '/fusion/tenants', meta: { title: '租户配额', icon: 'OfficeBuilding' } }
  ]},
  { path: '/opscenter', meta: { title: '运维与观测', icon: 'TrendCharts' }, children: [
    { path: '/monitoring', meta: { title: '监控中心', icon: 'TrendCharts' } },
    { path: '/logs', meta: { title: '日志中心', icon: 'Tickets' } },
    { path: '/events', meta: { title: '事件中心', icon: 'Bell' } },
    { path: '/inspection', meta: { title: '巡检报告', icon: 'Document' } },
    { path: '/aiops', meta: { title: 'AIOps 智能运维', icon: 'MagicStick' } },
    { path: '/audit', meta: { title: '审计日志', icon: 'DocumentChecked' } }
  ]},
  { path: '/registry', meta: { title: '镜像与交付', icon: 'Upload' }, children: [
    { path: '/imageregistry', meta: { title: '镜像仓库', icon: 'Files' } },
    { path: '/harbor', meta: { title: 'Harbor 仓库', icon: 'Box' } },
    { path: '/cicd', meta: { title: 'CI/CD 流水线', icon: 'Odometer' } },
    { path: '/helm', meta: { title: 'Helm 应用管理', icon: 'SetUp' } },
    { path: '/integrations', meta: { title: '工具链集成', icon: 'Link' } },
    { path: '/upgrade', meta: { title: '集群升级助手', icon: 'Upload' } }
  ]},
  { path: '/system', meta: { title: '系统管理', icon: 'Setting' }, children: [
    { path: '/users', meta: { title: '用户与角色', icon: 'User', adminOnly: true } },
    { path: '/settings', meta: { title: '平台设置', icon: 'Setting', adminOnly: true } },
    { path: '/terminal', meta: { title: 'Web 终端', icon: 'Terminal' } },
    { path: '/about', meta: { title: '系统信息', icon: 'InfoFilled' } }
  ]}
]

// 按角色过滤菜单：管理员看全部；运维看不到用户/设置；只读账号同样隐藏管理入口。
// 注意：adminOnly 现在出现在分组的 children 里（用户/平台设置），需要两级过滤。
const visibleMenuRoutes = computed(() => {
  return menuRoutes
    .filter(r => !r.meta?.adminOnly || role.value === 'admin')
    .map(r => r.children
      ? { ...r, children: r.children.filter(c => !c.meta?.adminOnly || role.value === 'admin') }
      : r)
})

// 默认只展开「当前路由所在」的分组，其余收起——侧栏一屏能放下
const initPath = router.currentRoute.value.path
const initGroup = menuRoutes.find(r => r.children?.some(c => initPath === c.path || initPath.startsWith(c.path + '/')))
const openeds = ref(initGroup ? [initGroup.path] : [])

onMounted(async () => {
  try {
    const ov = await api.get('/overview')
    version.value = ov.version?.replace(/^v/, '') || '?'
    nodeCount.value = ov.nodes || 0
  } catch (e) {}
})

function handleCommand(cmd) {
  if (cmd === 'logout') {
    store.logout()
    router.push('/login')
  } else if (cmd === 'about') {
    router.push('/about')
  } else if (cmd === 'users') {
    router.push('/users')
  } else if (cmd === 'settings') {
    router.push('/settings')
  }
}
</script>
