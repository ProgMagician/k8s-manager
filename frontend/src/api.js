import axios from 'axios'
import { ElMessage } from 'element-plus'
import router from './router'

const api = axios.create({ baseURL: '/api', timeout: 30000 })

api.interceptors.request.use(config => {
  const token = localStorage.getItem('k8m_token')
  if (token) config.headers.Authorization = 'Bearer ' + token
  return config
})

// 把底层英文错误映射成用户能看懂的中文提示（控制台仍保留原始错误便于排障）
function friendlyError(raw) {
  const msg = String(raw || '')
  if (/etcdserver:\s*leader changed|leader has changed|no leader/i.test(msg))
    return '集群控制面正在选举主节点，稍后会自动恢复，请重试'
  if (/deadline exceeded|timeout|context canceled/i.test(msg))
    return '请求超时，集群可能繁忙，请稍后重试'
  if (/connection refused|connection reset|no such host/i.test(msg))
    return '连接失败，服务可能正在重启，请稍后重试'
  if (/transport is closing|use of closed network/i.test(msg))
    return '连接已断开，正在重试'
  return msg || '请求失败'
}

api.interceptors.response.use(
  res => res.data,
  err => {
    if (err.response?.status === 401) {
      localStorage.removeItem('k8m_token')
      router.push('/login')
      ElMessage.error('登录已过期，请重新登录')
    } else {
      // 静默降级：页面在 config 里标记 silent 的请求（如健康检查、下拉候选），
      // 由页面自己显示友好提示，不弹全局红条，避免节点故障时满屏报错
      const silent = err.config && err.config.silent === true
      if (!silent) ElMessage.error(friendlyError(err.response?.data?.error || err.message))
    }
    return Promise.reject(err)
  }
)

export default api
