<script setup>
import { ref } from 'vue'
import { http, datetime } from '../api'
const ip=ref(''),rows=ref([]),total=ref(0),searched=ref(false)
async function load(){const r=await http.get('/logs/detail',{params:{ip:ip.value,size:100}});rows.value=r.items||[];total.value=r.total;searched.value=true}
</script>
<template><div><div class="panel"><h2 class="section-title">按 IP 定位责任客户</h2><p class="hint">输入上游投诉涉及的 IP，查找它由哪个客户的 Key 在何时提取。系统只保留 90 天明细。</p><div style="display:flex;gap:10px;max-width:600px"><el-input v-model="ip" placeholder="例如 1.2.3.4" size="large" @keyup.enter="load"/><el-button type="primary" size="large" @click="load">开始追溯</el-button></div></div>
<div class="panel"><el-table v-if="rows.length" :data="rows"><el-table-column label="提取时间" width="190"><template #default="{row}">{{datetime(row.created_at)}}</template></el-table-column><el-table-column prop="ip" label="IP"/><el-table-column prop="port" label="端口" width="90"/><el-table-column prop="account_name" label="责任账户"/><el-table-column prop="api_key" label="API Key"/><el-table-column prop="proxy_user" label="代理用户名"/></el-table><div v-else class="empty">{{searched?'未找到匹配记录':'等待查询'}}</div></div></div>
</template>
