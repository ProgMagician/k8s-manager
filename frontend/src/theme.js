/**
 * theme.js —— 管理平台主题切换管理
 * ----------------------------------------------------------------------------
 * 设计说明：
 *   1) 主题用 <html data-theme="xxx"> 属性驱动，CSS 里用 [data-theme="xxx"] 覆盖变量
 *   2) 选择存 localStorage，刷新页面后保持；首次访问默认「科技蓝」
 *   3) 新增主题只需在 THEMES 里加一项，并在 styles.css 里加一组同名 data-theme 样式
 */
const STORAGE_KEY = 'k8s-manager-theme'

// 可选主题清单（name/desc 用于切换菜单显示）
export const THEMES = [
  { key: 'default',   name: '科技蓝（默认）', desc: '经典深蓝运维风格' },
  { key: 'spongebob', name: '海绵宝宝',       desc: '海绵宝宝壁纸 · 二次元卡通风格' }
]

// 读取当前主题（无记录时返回 default）
export function getCurrentTheme() {
  try {
    const saved = localStorage.getItem(STORAGE_KEY)
    if (saved && THEMES.some(t => t.key === saved)) return saved
  } catch (e) {}
  return 'default'
}

// 应用主题：写 html 属性 + 持久化
export function applyTheme(key) {
  const target = THEMES.some(t => t.key === key) ? key : 'default'
  document.documentElement.setAttribute('data-theme', target)
  try { localStorage.setItem(STORAGE_KEY, target) } catch (e) {}
  return target
}

// 应用启动时调用（在 main.js 里 import 后执行）
export function initTheme() {
  applyTheme(getCurrentTheme())
}
