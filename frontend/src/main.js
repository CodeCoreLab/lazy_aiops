import { createApp } from 'vue'
import { createPinia } from 'pinia'
import ElementPlus, { ElMessage } from 'element-plus'
import 'element-plus/dist/index.css'
import * as ElementPlusIconsVue from '@element-plus/icons-vue'
import axios from 'axios'
import App from './App.vue'
import router from './router'
import './style.css'
import { initTheme } from './utils/theme'

initTheme()

// Global Axios Interceptors
axios.interceptors.request.use(
  (config) => {
    const token = localStorage.getItem('token')
    if (token) {
      config.headers['Authorization'] = 'Bearer ' + token
    }
    return config
  },
  (error) => Promise.reject(error)
)

axios.interceptors.response.use(
  (response) => {
    const refreshToken = response.headers['x-refresh-token'] || response.headers['X-Refresh-Token']
    if (refreshToken) {
      localStorage.setItem('token', refreshToken)
    }
    return response
  },
  (error) => {
    const status = error.response && error.response.status
    if (status === 401) {
      // 仅 401 才视为登录失效：清 token 并跳登录页
      const currentPath = window.location.pathname
      if (currentPath !== '/login') {
        localStorage.clear()
        router.push('/login')
        ElMessage.error('登录状态已失效，请重新登录')
      }
    } else if (status === 403) {
      // 403 是权限不足（RBAC 越权），只提示，不登出
      ElMessage.error('无权限访问')
    }
    return Promise.reject(error)
  }
)

const app = createApp(App)

// Register ALL icons to avoid missing icons in high-density hubs
for (const [key, component] of Object.entries(ElementPlusIconsVue)) {
  app.component(key, component)
}

app.use(createPinia())
app.use(router)
app.use(ElementPlus)

// 浏览器错误上报（P2-20 后端已移入认证组，需携带 token）
function reportBrowserError (payload) {
  const token = localStorage.getItem('token')
  fetch('/api/v1/debug/error', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      ...(token ? { 'Authorization': 'Bearer ' + token } : {})
    },
    body: JSON.stringify(payload)
  })
}

app.config.errorHandler = (err, instance, info) => {
  console.error('[VueError]', info, err)
  reportBrowserError({
    message: `[VueError] info: ${info}, err: ${err?.message || err}`,
    stack: err?.stack || '',
    url: window.location.href
  })
}

window.addEventListener('error', (event) => {
  reportBrowserError({
    message: event.message,
    stack: event.error?.stack || '',
    url: window.location.href
  })
})

router.onError((err) => {
  console.error('[RouterError]', err)
  reportBrowserError({
    message: `[RouterError] ${err?.message || err}`,
    stack: err?.stack || '',
    url: window.location.href
  })
  const msg = (err && err.message) || ''
  if (msg.includes('Failed to fetch') || msg.includes('Loading chunk')) {
    window.location.reload()
  }
})

app.mount('#app')
