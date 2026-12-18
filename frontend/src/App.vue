<script setup>
import {computed,onMounted,ref,watch,provide} from 'vue'
import {ElMessage,ElMessageBox} from 'element-plus'
import {House,Monitor,Grid,ShoppingCart,Key,Refresh,ChatDotRound,Setting,Document,Search,User,Lock,Menu,Fold,Expand,Bell,ArrowDown,Connection,SwitchButton,Operation,Collection,Warning,Clock,Guide,Link,DataAnalysis,CircleCheck,Delete} from '@element-plus/icons-vue'
import {api,get,post} from './api'
import {routeMenu,canMenu,canOperate,roleLabel} from './permissions'
import Dashboard from './Dashboard.vue'
import Domains from './Domains.vue'
import Purchase from './Purchase.vue'
import Accounts from './Accounts.vue'
import Patterns from './Patterns.vue'
import Logs from './Logs.vue'
import Settings from './Settings.vue'
const me=ref(null), ready=ref(false),collapsed=ref(false),refreshKey=ref(0)
const path=ref(location.hash.slice(1)||'/dashboard')
const auth=ref({username:'admin',password:''}),loginBusy=ref(false)
const routes=[
 {label:'仪表盘',icon:House,path:'/dashboard'},
 {label:'域名管理',icon:Connection,children:[['全部域名','/domains'],['即将过期','/domains/soon'],['已过期','/domains/expired']]},
 {label:'域名购买',icon:ShoppingCart,children:[['单个购买','/purchase/single'],['批量购买','/purchase/batch'],['规则自动购买','/purchase/regex'],['购买任务','/purchase/tasks'],['购买记录','/purchase/records']]},
 {label:'生成规则',icon:Collection,children:[['生成规则管理','/patterns']]},
 {label:'查询记录',icon:Search,children:[['全部查询记录','/history'],['不可购买域名','/history/unavailable'],['已购买域名','/history/purchased']]},
 {label:'账号管理',icon:Key,children:[['API Key 管理','/accounts']]},
 {label:'同步管理',icon:Refresh,children:[['定时同步配置','/sync/config'],['同步记录','/sync/runs']]},
 {label:'消息通知',icon:Bell,children:[['Telegram 配置','/telegram/config'],['到期提醒规则','/telegram/rules'],['发送记录','/telegram/logs']]},
 {label:'系统管理',icon:Setting,children:[['用户管理','/users'],['角色权限','/roles'],['操作日志','/audit'],['系统设置','/settings']]}
]
const hasMenu=p=>canMenu(me.value?.user,routeMenu(p))
const mayOperate=p=>canOperate(me.value?.user,routeMenu(p))
const visibleRoutes=computed(()=>routes.map(r=>r.path?(hasMenu(r.path)?r:null):({...r,children:r.children.filter(c=>hasMenu(c[1]))})).filter(r=>r&&(r.path||r.children.length)))
const firstRoute=computed(()=>visibleRoutes.value[0]?.path||visibleRoutes.value[0]?.children?.[0]?.[1]||'/no-access')
const validPath=p=>routes.some(r=>r.path===p||r.children?.some(c=>c[1]===p))||/^\/domains\/detail\/\d+$/.test(p)||/^\/purchase\/task\/\d+$/.test(p)||/^\/sync\/detail\/\d+$/.test(p)
const pageAllowed=computed(()=>validPath(path.value)&&hasMenu(path.value))
const lookup=computed(()=>{if(!pageAllowed.value)return ['权限提示'];for(const r of routes){if(r.path===path.value)return [r.label];for(const c of r.children||[])if(c[1]===path.value)return [r.label,c[0]]}return path.value.startsWith('/domains/detail/')?['域名管理','域名详情']:path.value.startsWith('/purchase/task/')?['域名购买','任务详情']:path.value.startsWith('/sync/detail/')?['同步管理','同步详情']:['权限提示']})
function navigate(p){if(!validPath(p)||!hasMenu(p)){if(p!=='/no-access'){ElMessage.warning('没有该菜单权限');return}}if(path.value===p)return;location.hash=p;path.value=p}
function chooseHome(){navigate(firstRoute.value)}
window.addEventListener('hashchange',()=>{path.value=location.hash.slice(1)||firstRoute.value})
window.addEventListener('dm:logout',()=>{me.value=null;auth.value.password=''})
watch(me,v=>{if(v?.timezone)window.dmTimeZone=v.timezone},{immediate:true});
provide('me',me);provide('navigate',navigate);provide('hasMenu',hasMenu);provide('mayOperate',mayOperate)
const admin=computed(()=>me.value?.user?.role==='admin')
provide('admin',admin)
let refreshing=false
async function refreshPermissions(){if(!me.value||refreshing)return;const uid=me.value.user.id;refreshing=true;try{const next=await get('/me');if(me.value?.user.id===uid)me.value=next}catch{}finally{refreshing=false}}
window.addEventListener('focus',refreshPermissions)
window.addEventListener('dm:permission',refreshPermissions)
setInterval(refreshPermissions,10000)
onMounted(async()=>{try{me.value=await get('/me');if(!pageAllowed.value&&path.value==='/dashboard')chooseHome()}catch{}finally{ready.value=true}})
async function login(){loginBusy.value=true;try{await post('/login',auth.value);me.value=await get('/me');auth.value.password='';chooseHome();ElMessage.success('登录成功')}catch(e){ElMessage.error(e.message)}finally{loginBusy.value=false}}
async function logout(){try{await post('/logout')}catch{}me.value=null;auth.value.password=''}
const passDlg=ref(false),pass=ref({old:'',new:''})
async function changePass(){try{await post('/password',pass.value);ElMessage.success('密码已修改，请重新登录');passDlg.value=false;await logout()}catch(e){ElMessage.error(e.message)}}
const currentComponent=computed(()=>path.value==='/dashboard'?Dashboard:path.value.startsWith('/domains')?Domains:path.value.startsWith('/purchase')&&!path.value.endsWith('/records')?Purchase:path.value==='/accounts'?Accounts:path.value==='/patterns'?Patterns:(['/sync/config','/telegram/config','/telegram/rules','/users','/roles','/settings'].includes(path.value))?Settings:Logs)
</script>
<template>
<div v-if="!ready" class="loading-screen"><div class="brand-symbol"><Connection/></div><p>正在连接 Domain Manager…</p></div>
<div v-else-if="!me" class="login-page">
 <div class="login-visual"><div class="login-brand"><div class="brand-symbol large"><Connection/></div><div><h1>域名管理系统</h1><p>Domain Manager</p></div></div>
 <div class="login-art" aria-hidden="true"><div class="orb orb-one"></div><div class="orb orb-two"></div><div class="window-art"><div class="window-bar"><i></i><i></i><i></i></div><div class="window-content"><div class="art-line"></div><div class="art-line short"></div><div class="art-grid"><div></div><div></div><div></div></div><div class="art-line"></div><div class="art-line short"></div></div></div><div class="globe-art"><Connection/></div><div class="art-badge"><CircleCheck/> 注册商 · 统一同步</div></div>
 <div class="login-caption"><h2>集中管理每一个域名</h2><p>跨注册商同步、购买任务与到期通知，一个控制台。</p></div></div>
 <div class="login-right"><div class="login-card"><div class="login-heading"><h2>欢迎登录</h2><p>请输入您的管理账号</p></div><el-form @submit.prevent="login" size="large"><el-form-item><el-input v-model="auth.username" :prefix-icon="User" placeholder="用户名" autocomplete="username"/></el-form-item><el-form-item><el-input v-model="auth.password" :prefix-icon="Lock" type="password" show-password placeholder="密码" autocomplete="current-password"/></el-form-item><el-button type="primary" native-type="submit" :loading="loginBusy" class="login-btn">登 录</el-button></el-form></div><div class="login-footer">Domain Manager v1.2.2 · 安全域名管理平台</div></div>
</div>
<div v-else class="layout" :class="{collapsed}">
 <aside class="sidebar"><div class="brand" @click="chooseHome"><div class="brand-symbol"><Connection/></div><div v-if="!collapsed"><strong>域名管理系统</strong><small>Domain Manager</small></div></div>
 <el-menu :default-active="path.startsWith('/domains/detail')?'/domains':path.startsWith('/purchase/task/')?'/purchase/tasks':path.startsWith('/sync/detail')?'/sync/runs':path" :collapse="collapsed" :collapse-transition="false" :default-openeds="lookup.length>1?[lookup[0]]:[]" unique-opened @select="navigate" class="side-menu">
 <template v-for="item in visibleRoutes" :key="item.label"><el-menu-item v-if="item.path" :index="item.path"><el-icon><component :is="item.icon"/></el-icon><template #title>{{item.label}}</template></el-menu-item><el-sub-menu v-else :index="item.label"><template #title><el-icon><component :is="item.icon"/></el-icon><span>{{item.label}}</span></template><el-menu-item v-for="c in item.children" :key="c[1]" :index="c[1]">{{c[0]}}</el-menu-item></el-sub-menu></template>
 </el-menu><div class="sidebar-footer" v-if="!collapsed"><span class="live-dot"></span> 系统在线 <span>v1.2.2</span></div></aside>
 <div class="workspace"><header class="topbar"><div class="top-left"><el-button text :icon="collapsed?Expand:Fold" @click="collapsed=!collapsed" aria-label="折叠菜单"/><el-breadcrumb separator="/"><el-breadcrumb-item v-for="part in lookup" :key="part">{{part}}</el-breadcrumb-item></el-breadcrumb></div><div class="top-actions"><el-tag v-if="me.demo" effect="plain" type="warning">演示模式</el-tag><el-tag v-else :type="me.live?'warning':'info'" effect="plain">{{me.live?'真实购买开启':'真实购买关闭'}}</el-tag><el-tooltip v-if="hasMenu('/domains/soon')" content="到期提醒"><el-button text :icon="Bell" @click="navigate('/domains/soon')" aria-label="查看到期提醒"/></el-tooltip><span class="top-separator"></span><el-dropdown trigger="click"><div class="profile"><div class="avatar"><User/></div><span>{{me.user.username}} <small class="muted">· {{roleLabel(me.user.role)}}</small></span><el-icon><ArrowDown/></el-icon></div><template #dropdown><el-dropdown-menu><el-dropdown-item @click="passDlg=true"><el-icon><Lock/></el-icon>修改密码</el-dropdown-item><el-dropdown-item divided @click="logout"><el-icon><SwitchButton/></el-icon>退出登录</el-dropdown-item></el-dropdown-menu></template></el-dropdown></div></header>
 <main class="main"><component v-if="pageAllowed" :is="currentComponent" :path="path" :key="path+':'+refreshKey"/><section v-else class="panel" style="padding:64px 20px;text-align:center"><el-empty :description="visibleRoutes.length?'没有访问该页面的权限':'尚未分配任何菜单，请联系管理员'"><el-button v-if="visibleRoutes.length" type="primary" @click="chooseHome">返回已授权菜单</el-button><el-button v-else @click="logout">退出登录</el-button></el-empty></section></main><footer class="app-footer">Domain Manager <span>·</span> {{me.timezone}}</footer></div>
 <el-dialog v-model="passDlg" title="修改登录密码" width="420px"><el-form label-position="top"><el-form-item label="当前密码"><el-input v-model="pass.old" type="password" show-password/></el-form-item><el-form-item label="新密码（至少12字节）"><el-input v-model="pass.new" type="password" show-password/></el-form-item></el-form><template #footer><el-button @click="passDlg=false">取消</el-button><el-button type="primary" @click="changePass">保存</el-button></template></el-dialog>
</div>
</template>
