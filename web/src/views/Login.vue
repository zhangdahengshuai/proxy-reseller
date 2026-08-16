<script setup>
import { reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { http, errMsg } from '../api'
import { ElMessage } from 'element-plus'
const router=useRouter(),loading=ref(false),form=reactive({username:'admin',password:''})
async function submit(){loading.value=true;try{const r=await http.post('/login',form);localStorage.setItem('token',r.token);router.push('/dashboard')}catch(e){ElMessage.error(errMsg(e))}finally{loading.value=false}}
</script>
<template><div class="login-page">
  <section class="login-art"><span class="eyebrow">PROXY DISTRIBUTION INFRASTRUCTURE</span><h1>让每一份额度<br>清晰、可控、可追溯。</h1><p>统一管理客户、配额与提取记录，实时掌握已售未用负债和上游资源风险。</p></section>
  <section class="login-form-wrap"><el-form class="login-card" @submit.prevent="submit"><h2>欢迎回来</h2><p>登录 ProxyOps 管理控制台</p>
    <el-form-item label="用户名"><el-input v-model="form.username" size="large" autocomplete="username"/></el-form-item>
    <el-form-item label="密码"><el-input v-model="form.password" type="password" show-password size="large" autocomplete="current-password" @keyup.enter="submit"/></el-form-item>
    <el-button type="primary" native-type="submit" :loading="loading">安全登录</el-button>
  </el-form></section>
</div></template>
