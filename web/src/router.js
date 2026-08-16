import { createRouter, createWebHistory } from 'vue-router'
import Login from './views/Login.vue'
import Dashboard from './views/Dashboard.vue'
import Accounts from './views/Accounts.vue'
import Keys from './views/Keys.vue'
import Logs from './views/Logs.vue'
import Detail from './views/Detail.vue'
import Settings from './views/Settings.vue'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/login', component: Login, meta: { public: true } },
    { path: '/', redirect: '/dashboard' },
    { path: '/dashboard', component: Dashboard, meta: { title: '经营总览', eyebrow: 'OPERATIONS OVERVIEW' } },
    { path: '/accounts', component: Accounts, meta: { title: '客户账户', eyebrow: 'CUSTOMER ACCOUNTS' } },
    { path: '/keys', component: Keys, meta: { title: 'API Key 管理', eyebrow: 'ACCESS & QUOTA' } },
    { path: '/logs', component: Logs, meta: { title: '提取日志', eyebrow: 'EXTRACTION LOGS' } },
    { path: '/logs/detail', component: Detail, meta: { title: 'IP 明细追溯', eyebrow: 'IP TRACE' } },
    { path: '/settings', component: Settings, meta: { title: '系统设置', eyebrow: 'SYSTEM CONTROL' } }
  ]
})
router.beforeEach(to => {
  if (!to.meta.public && !localStorage.getItem('token')) return '/login'
  if (to.path === '/login' && localStorage.getItem('token')) return '/dashboard'
})
export default router
