import axios from 'axios'

export const http = axios.create({ baseURL: '/admin', timeout: 12000 })
http.interceptors.request.use(config => {
  const token = localStorage.getItem('token')
  if (token) config.headers.Authorization = `Bearer ${token}`
  return config
})
http.interceptors.response.use(r => r.data, e => {
  if (e.response?.status === 401 && location.pathname !== '/login') {
    localStorage.removeItem('token')
    location.href = '/login'
  }
  return Promise.reject(e)
})

export const fmt = n => new Intl.NumberFormat('zh-CN').format(Number(n || 0))
export const datetime = v => v ? new Date(v.replace(' ', 'T') + (v.includes('Z') ? '' : 'Z')).toLocaleString('zh-CN', { hour12: false }) : '永久'
export const errMsg = e => e.response?.data?.error || '操作失败，请稍后重试'
