<script setup>
import { onMounted, onBeforeUnmount, ref, nextTick, computed } from 'vue'
import * as echarts from 'echarts'
import { http, fmt } from '../api'
const data=ref({trend:[]}),chartEl=ref(),recent=ref([]);let chart
const calibration=computed(()=>{const v=data.value.manual_balance_updated,days=Math.max(1,Number(data.value.balance_staleness_days||30));if(!v)return{type:'danger',label:'尚未校准'};const age=(Date.now()-new Date(v.replace(' ','T')+'Z').getTime())/86400000;if(age<=days/3)return{type:'success',label:`校准数据正常（${Math.floor(age)} 天）`};if(age<=days)return{type:'warning',label:`已 ${Math.floor(age)} 天未校准，建议校准`};return{type:'danger',label:`已 ${Math.floor(age)} 天未校准，熔断可能误触发`}})
async function load(){data.value=await http.get('/dashboard');recent.value=(await http.get('/logs/extract',{params:{size:8}})).items||[];await nextTick();draw()}
function tooltipFormatter(items){const row=data.value.trend[items[0]?.dataIndex];if(!row)return'';const coverage=row.window_days>0?`（覆盖 ${row.window_days} 天）`:'';return `<strong>${row.date}</strong><br/>提取数：${fmt(row.extracted)}<br/>上游实际消耗：${fmt(row.cost)} ${coverage}`}
function draw(){if(!chartEl.value)return;chart ||= echarts.init(chartEl.value);chart.setOption({tooltip:{trigger:'axis',formatter:tooltipFormatter},legend:{data:['提取数','上游实际消耗'],right:0,textStyle:{color:'#667085'}},grid:{left:42,right:18,bottom:28,top:50},xAxis:{type:'category',data:data.value.trend.map(x=>x.date.slice(5)),axisLine:{lineStyle:{color:'#e4e7ec'}}},yAxis:{type:'value',splitLine:{lineStyle:{color:'#eef1f5'}}},series:[{name:'提取数',type:'line',smooth:true,symbol:'none',data:data.value.trend.map(x=>x.extracted),lineStyle:{width:3,color:'#38d9a9'},areaStyle:{color:'#38d9a91a'}},{name:'上游实际消耗',type:'bar',barMaxWidth:18,data:data.value.trend.map(x=>({value:x.cost,window_days:x.window_days})),itemStyle:{color:'#6172f3',borderRadius:[4,4,0,0]}}]})}
onMounted(()=>{load();window.addEventListener('resize',draw)});onBeforeUnmount(()=>{window.removeEventListener('resize',draw);chart?.dispose()})
</script>
<template><div>
  <div class="metric-grid">
    <div class="metric primary" :class="{danger:calibration.type==='danger'}"><span>上游估算余额</span><strong>{{data.upstream_balance_known===false?'未校准':fmt(data.upstream_balance)}}</strong><small><el-tag :type="calibration.type" size="small">{{calibration.label}}</el-tag></small></div>
    <div class="metric"><span>已售总额</span><strong>{{fmt(data.total_sold)}}</strong><small>累计签发额度</small></div>
    <div class="metric"><span>已消耗</span><strong>{{fmt(data.total_used)}}</strong><small>已成功提取</small></div>
    <div class="metric" :class="{danger:data.oversold}"><span>已售未用 <el-tag v-if="data.oversold" type="danger" size="small">超售</el-tag></span><strong>{{fmt(data.outstanding)}}</strong><small>客户可随时提取的负债</small></div>
    <div class="metric"><span>今日提取</span><strong>{{fmt(data.today_extracted)}}</strong><small>按业务时区统计</small></div>
    <div class="metric"><span>活跃 Key</span><strong>{{fmt(data.active_keys)}}</strong><small>当前可用凭证</small></div>
  </div>
  <div class="split"><div class="panel"><h2 class="section-title">近 30 日资源走势</h2><div ref="chartEl" class="chart"></div></div>
    <div class="panel"><h2 class="section-title">最近 7 个真实周期使用率</h2><div class="risk-number">{{data.usage_rate_7d>0?`${(data.usage_rate_7d*100).toFixed(1)}%`:'待形成周期'}}</div><el-progress :percentage="Math.min(100,(data.usage_rate_7d||0)*100)" :show-text="false" :stroke-width="10" color="#38d9a9"/><p class="hint">仅使用两次人工真实余额校准之间的数据；推算余额不参与经营指标。<br>最后校准：{{data.manual_balance_updated||'尚未校准'}}</p></div></div>
  <div class="panel"><h2 class="section-title">最近提取</h2><el-table :data="recent"><el-table-column prop="created_at" label="时间" width="170"/><el-table-column prop="account_name" label="账户"/><el-table-column prop="api_key" label="Key"/><el-table-column prop="country" label="地区" width="80"/><el-table-column prop="request_num" label="请求" width="80"/><el-table-column prop="actual_num" label="返回" width="80"/><el-table-column label="结果" width="90"><template #default="{row}"><el-tag :type="row.result_code===0?'success':'danger'">{{row.result_code}}</el-tag></template></el-table-column></el-table></div>
</div></template>
