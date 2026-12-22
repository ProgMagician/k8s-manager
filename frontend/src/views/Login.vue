<template>
  <div class="login-page">
    <div class="login-card">
      <div class="login-logo">
        <div class="k8s-mark">K8</div>
        <h1>K8S 集群管理平台</h1>
        <p>Cloud Native Cluster Management Platform</p>
      </div>
      <el-form :model="form" @keyup.enter="handleLogin" ref="formRef">
        <el-form-item>
          <el-input v-model="form.username" size="large" placeholder="用户名" prefix-icon="User" />
        </el-form-item>
        <el-form-item>
          <el-input v-model="form.password" size="large" type="password" placeholder="密码" prefix-icon="Lock" show-password />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" size="large" style="width:100%" :loading="loading" @click="handleLogin">登 录</el-button>
        </el-form-item>
      </el-form>
      <div style="text-align:center;color:#c0c4cc;font-size:12px;margin-top:10px">
        管理员账号由部署环境 ADMIN_USER / ADMIN_PASSWORD 初始化；如已通过「用户与角色」修改，请使用新密码登录
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import api from '../api'
import { useUserStore } from '../store'

const router = useRouter()
const store = useUserStore()
const form = ref({ username: 'admin', password: '' })
const loading = ref(false)

async function handleLogin() {
  if (!form.value.username || !form.value.password) {
    ElMessage.warning('请输入用户名和密码')
    return
  }
  loading.value = true
  try {
    const res = await api.post('/login', form.value)
    store.setLogin(res.token, res.username, res.role, res.displayName)
    ElMessage.success('登录成功')
    router.push('/')
  } catch (e) {
    // 错误已由拦截器提示
  } finally {
    loading.value = false
  }
}
</script>
