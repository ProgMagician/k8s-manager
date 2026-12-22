import { createRouter, createWebHistory } from 'vue-router'
import Layout from './views/Layout.vue'

const resourceRoute = (kind, title, icon) => ({
  path: '/resource/' + kind,
  name: 'resource-' + kind,
  component: () => import('./views/ResourcePage.vue'),
  meta: { title, icon, kind }
})

const routes = [
  { path: '/login', name: 'Login', component: () => import('./views/Login.vue') },
  {
    path: '/',
    component: Layout,
    redirect: '/dashboard',
    children: [
      { path: 'dashboard', name: 'Dashboard', component: () => import('./views/Dashboard.vue'), meta: { title: 'Dashboard 概览', icon: 'DataLine' } },
      { path: 'platform', name: 'PlatformOverview', component: () => import('./views/PlatformOverview.vue'), meta: { title: '平台管理', icon: 'Grid' } },
      {
        path: 'fusion', name: 'Fusion', meta: { title: '云原生融合中心', icon: 'Cloudy' },
        redirect: '/fusion/overview',
        children: [
          { path: 'overview', name: 'FusionOverview', component: () => import('./views/FusionOverview.vue'), meta: { title: '能力全景', icon: 'DataAnalysis' } },
          { path: 'dr', name: 'DRCenter', component: () => import('./views/DRCenter.vue'), meta: { title: '六层容灾中心', icon: 'Stamp' } },
          { path: 'edge', name: 'EdgeSites', component: () => import('./views/EdgeSites.vue'), meta: { title: '边缘站点', icon: 'Connection' } },
          { path: 'dataservices', name: 'DataServices', component: () => import('./views/DataServices.vue'), meta: { title: '数据服务', icon: 'Coin' } },
          { path: 'tenants', name: 'TenantQuota', component: () => import('./views/TenantQuota.vue'), meta: { title: '租户配额', icon: 'OfficeBuilding' } }
        ]
      },
      { path: 'nodes', name: 'Nodes', component: () => import('./views/Nodes.vue'), meta: { title: '节点管理', icon: 'Monitor' } },
      {
        path: 'workload', name: 'Workload', meta: { title: '应用管理', icon: 'Box' },
        redirect: '/resource/deployments',
        children: [
          resourceRoute('deployments', '部署 Deployment', 'Files'),
          resourceRoute('statefulsets', '有状态集 StatefulSet', 'Coin'),
          resourceRoute('daemonsets', '守护集 DaemonSet', 'Monitor'),
          resourceRoute('replicasets', '副本集 ReplicaSet', 'CopyDocument'),
          resourceRoute('pods', '容器组 Pod', 'Box'),
          resourceRoute('jobs', '任务 Job', 'Timer'),
          resourceRoute('cronjobs', '定时任务 CronJob', 'AlarmClock')
        ]
      },
      {
        path: 'network', name: 'Network', meta: { title: '服务与网络', icon: 'Connection' },
        redirect: '/resource/services',
        children: [
          resourceRoute('services', '服务 Service', 'Link'),
          resourceRoute('ingresses', '路由 Ingress', 'Guide')
        ]
      },
      {
        path: 'config', name: 'Config', meta: { title: '配置管理', icon: 'Setting' },
        redirect: '/resource/configmaps',
        children: [
          resourceRoute('configmaps', '配置字典 ConfigMap', 'Document'),
          resourceRoute('secrets', '密钥 Secret', 'Lock'),
          resourceRoute('namespaces', '命名空间 Namespace', 'Folder')
        ]
      },
      {
        path: 'storage', name: 'Storage', meta: { title: '存储管理', icon: 'FolderOpened' },
        redirect: '/resource/persistentvolumeclaims',
        children: [
          resourceRoute('persistentvolumeclaims', '存储声明 PVC', 'FolderChecked'),
          resourceRoute('persistentvolumes', '存储卷 PV', 'FolderOpened'),
          resourceRoute('storageclasses', '存储类 StorageClass', 'Files')
        ]
      },
      {
        path: 'governance', name: 'Governance', meta: { title: '安全与治理', icon: 'Lock' },
        redirect: '/resource/networkpolicies',
        children: [
          resourceRoute('networkpolicies', '网络策略 NetworkPolicy', 'Lock'),
          resourceRoute('horizontalpodautoscalers', '弹性伸缩 HPA', 'TrendCharts'),
          resourceRoute('poddisruptionbudgets', '中断预算 PDB', 'AlarmClock'),
          resourceRoute('resourcequotas', '资源配额 Quota', 'Coin'),
          resourceRoute('limitranges', '限制范围 LimitRange', 'ScaleToOriginal'),
          resourceRoute('priorityclasses', '优先级 PriorityClass', 'Sort'),
          { path: 'certs', name: 'Certs', component: () => import('./views/Certs.vue'), meta: { title: '证书管理', icon: 'Key' } }
        ]
      },
      { path: 'imageregistry', name: 'ImageRegistry', component: () => import('./views/ImageRegistry.vue'), meta: { title: '镜像仓库', icon: 'Files' } },
      { path: 'harbor', name: 'Harbor', component: () => import('./views/Harbor.vue'), meta: { title: 'Harbor 仓库', icon: 'Box' } },
      { path: 'cicd', name: 'CICD', component: () => import('./views/CICD.vue'), meta: { title: 'CI/CD 流水线', icon: 'Odometer' } },
      { path: 'helm', name: 'HelmApps', component: () => import('./views/HelmApps.vue'), meta: { title: 'Helm 应用管理', icon: 'SetUp' } },
      { path: 'integrations', name: 'Integrations', component: () => import('./views/Integrations.vue'), meta: { title: '工具链集成', icon: 'Link' } },
      { path: 'users', name: 'Users', component: () => import('./views/Users.vue'), meta: { title: '用户与角色', icon: 'User', adminOnly: true } },
      { path: 'audit', name: 'Audit', component: () => import('./views/Audit.vue'), meta: { title: '审计日志', icon: 'DocumentChecked' } },
      { path: 'security', name: 'SecurityCenter', component: () => import('./views/SecurityCenter.vue'), meta: { title: 'SSH 安全防御', icon: 'Lock' } },
      { path: 'settings', name: 'Settings', component: () => import('./views/Settings.vue'), meta: { title: '平台设置', icon: 'Setting', adminOnly: true } },
      { path: 'events', name: 'Events', component: () => import('./views/ResourcePage.vue'), meta: { title: '事件中心', icon: 'Bell', kind: 'events' } },
      { path: 'monitoring', name: 'Monitoring', component: () => import('./views/Monitoring.vue'), meta: { title: '监控中心', icon: 'TrendCharts' } },
      { path: 'logs', name: 'Logs', component: () => import('./views/Logs.vue'), meta: { title: '日志中心', icon: 'Tickets' } },
      { path: 'inspection', name: 'Inspection', component: () => import('./views/Inspection.vue'), meta: { title: '巡检报告', icon: 'Document' } },
      { path: 'topology', name: 'Topology', component: () => import('./views/Topology.vue'), meta: { title: '服务拓扑', icon: 'Share' } },
      { path: 'networktopology', name: 'NetworkTopology', component: () => import('./views/NetworkTopology.vue'), meta: { title: '网络拓扑', icon: 'Connection' } },
      { path: 'upgrade', name: 'Upgrade', component: () => import('./views/Upgrade.vue'), meta: { title: '集群升级助手', icon: 'Upload' } },
      { path: 'aiops', name: 'AIOps', component: () => import('./views/AIOps.vue'), meta: { title: 'AIOps 智能运维', icon: 'MagicStick' } },
      { path: 'create', name: 'CreateService', component: () => import('./views/CreateService.vue'), meta: { title: '创建服务', icon: 'Plus' } },
      { path: 'terminal', name: 'Terminal', component: () => import('./views/Terminal.vue'), meta: { title: 'Web 终端', icon: 'Monitor' } },
      { path: 'about', name: 'About', component: () => import('./views/About.vue'), meta: { title: '系统信息', icon: 'InfoFilled' } }
    ]
  },
  { path: '/:pathMatch(.*)*', redirect: '/' }
]

const router = createRouter({
  history: createWebHistory(),
  routes
})

router.beforeEach((to, from, next) => {
  const token = localStorage.getItem('k8m_token')
  const role = localStorage.getItem('k8m_role') || 'admin'
  if (to.path !== '/login' && !token) {
    next('/login')
  } else if (to.path === '/login' && token) {
    next('/')
  } else if (to.meta?.adminOnly && role !== 'admin') {
    // 前端隐藏 + 后端 requireAdmin 双保险，避免只读/运维账号误入管理页
    next('/dashboard')
  } else {
    next()
  }
})

export default router
