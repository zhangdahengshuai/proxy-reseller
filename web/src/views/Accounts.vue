<script setup>
import { onMounted, reactive, ref } from 'vue'
import { http, fmt, datetime, errMsg } from '../api'
import { ElMessage, ElMessageBox } from 'element-plus'
const rows=ref([]),total=ref(0),keyword=ref(''),page=ref(1),dialog=ref(false),editing=ref(false),form=reactive({id:null,name:'',contact:'',note:''})
async function load(){const r=await http.get('/accounts',{params:{page:page.value,size:20,keyword:keyword.value}});rows.value=r.items||[];total.value=r.total}
function open(row){editing.value=!!row;Object.assign(form,row||{id:null,name:'',contact:'',note:''});dialog.value=true}
async function save(){try{editing.value?await http.put(`/accounts/${form.id}`,form):await http.post('/accounts',form);ElMessage.success('已保存');dialog.value=false;load()}catch(e){ElMessage.error(errMsg(e))}}
async function remove(row){try{await ElMessageBox.confirm(`确认删除账户「${row.name}」？`,'删除账户',{type:'warning'});await http.delete(`/accounts/${row.id}`);ElMessage.success('已删除');load()}catch(e){if(e!=='cancel')ElMessage.error(errMsg(e))}}
onMounted(load)
</script>
<template><div class="panel"><div class="toolbar"><div class="filters"><el-input v-model="keyword" placeholder="搜索名称或联系方式" clearable @keyup.enter="load"/><el-button @click="load">查询</el-button></div><el-button type="primary" @click="open()">新建账户</el-button></div>
<el-table :data="rows"><el-table-column prop="name" label="名称" min-width="130"/><el-table-column prop="contact" label="联系方式"/><el-table-column prop="key_count" label="Key 数" width="85"/><el-table-column label="总额度" width="110"><template #default="{row}">{{fmt(row.quota_total)}}</template></el-table-column><el-table-column label="已用" width="110"><template #default="{row}">{{fmt(row.quota_used)}}</template></el-table-column><el-table-column prop="note" label="备注"/><el-table-column label="创建时间" width="180"><template #default="{row}">{{datetime(row.created_at)}}</template></el-table-column><el-table-column label="操作" width="140" fixed="right"><template #default="{row}"><el-button link type="primary" @click="open(row)">编辑</el-button><el-button link type="danger" :disabled="row.key_count>0" @click="remove(row)">删除</el-button></template></el-table-column></el-table>
<div class="pagination"><el-pagination v-model:current-page="page" :total="total" :page-size="20" layout="total, prev, pager, next" @current-change="load"/></div>
<el-dialog v-model="dialog" :title="editing?'编辑账户':'新建账户'" width="480"><el-form label-position="top"><el-form-item label="客户名称"><el-input v-model="form.name"/></el-form-item><el-form-item label="联系方式"><el-input v-model="form.contact"/></el-form-item><el-form-item label="备注"><el-input v-model="form.note" type="textarea"/></el-form-item></el-form><template #footer><el-button @click="dialog=false">取消</el-button><el-button type="primary" @click="save">保存</el-button></template></el-dialog>
</div></template>
