import axios from 'axios'

const client = axios.create({
  baseURL: '/api/admin',
  withCredentials: true,
  headers: { 'Content-Type': 'application/json' },
})

client.interceptors.response.use(
  (r) => r,
  (err) => {
    if (err.response?.status === 401) {
      // 会话失效：清掉本地登录标记并回登录页。已经在登录页时不再跳，
      // 否则会刷掉用户正在输入的表单。
      if (window.location.hash !== '#/login') {
        localStorage.removeItem('authed')
        window.location.hash = '#/login'
      }
    }
    return Promise.reject(err)
  },
)

export default client
