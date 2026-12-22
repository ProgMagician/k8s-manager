import { defineStore } from 'pinia'

export const useUserStore = defineStore('user', {
  state: () => ({
    token: localStorage.getItem('k8m_token') || '',
    username: localStorage.getItem('k8m_user') || '',
    role: localStorage.getItem('k8m_role') || 'admin',
    displayName: localStorage.getItem('k8m_display_name') || ''
  }),
  actions: {
    setLogin(token, username, role = 'admin', displayName = '') {
      this.token = token
      this.username = username
      this.role = role
      this.displayName = displayName
      localStorage.setItem('k8m_token', token)
      localStorage.setItem('k8m_user', username)
      localStorage.setItem('k8m_role', role)
      localStorage.setItem('k8m_display_name', displayName)
    },
    logout() {
      this.token = ''
      this.username = ''
      this.role = ''
      this.displayName = ''
      localStorage.removeItem('k8m_token')
      localStorage.removeItem('k8m_user')
      localStorage.removeItem('k8m_role')
      localStorage.removeItem('k8m_display_name')
    }
  }
})
