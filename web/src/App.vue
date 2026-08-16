<script setup>
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { DataAnalysis, User, Key, Tickets, Search, Setting, SwitchButton } from '@element-plus/icons-vue'
const route = useRoute(), router = useRouter()
const inApp = computed(() => route.path !== '/login')
const menus = [
  ['/dashboard', '总览', DataAnalysis], ['/accounts', '账户', User], ['/keys', 'Key 管理', Key],
  ['/logs', '提取日志', Tickets], ['/logs/detail', '明细追溯', Search], ['/settings', '系统设置', Setting]
]
function logout() { localStorage.removeItem('token'); router.push('/login') }
</script>

<template>
  <router-view v-if="!inApp" />
  <div v-else class="shell">
    <aside class="sidebar">
      <div class="brand"><span class="brand-mark">P</span><div><strong>ProxyOps</strong><small>RESALE CONTROL</small></div></div>
      <nav>
        <router-link v-for="[path, label, icon] in menus" :key="path" :to="path">
          <el-icon><component :is="icon" /></el-icon><span>{{ label }}</span>
        </router-link>
      </nav>
      <button class="logout" @click="logout"><el-icon><SwitchButton /></el-icon>退出登录</button>
    </aside>
    <main class="main">
      <header class="topbar">
        <div><span class="eyebrow">{{ route.meta.eyebrow }}</span><h1>{{ route.meta.title }}</h1></div>
        <div class="status-pill"><i></i>系统在线</div>
      </header>
      <section class="page"><router-view /></section>
    </main>
  </div>
</template>
