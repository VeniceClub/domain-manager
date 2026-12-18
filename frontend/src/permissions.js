export const menuOptions = [
  {key:'dashboard',label:'仪表盘',desc:'资产、任务统计'},
  {key:'domains',label:'域名管理（查询域名）',desc:'全部、即将过期、已过期及详情'},
  {key:'purchase',label:'域名购买',desc:'单个、批量、规则购买、任务及记录'},
  {key:'patterns',label:'生成规则',desc:'组合与正则规则管理'},
  {key:'history',label:'查询记录',desc:'全部、不可购买、已购买记录'},
  {key:'accounts',label:'账号管理',desc:'注册商账号概况；仅管理员维护密钥'},
  {key:'sync',label:'同步管理',desc:'定时同步配置与执行记录'},
  {key:'telegram',label:'消息通知',desc:'Telegram、提醒规则与发送记录'},
  {key:'audit',label:'操作日志',desc:'查看审计记录'},
  {key:'settings',label:'系统设置',desc:'查看系统环境'}
]
export const roleLabel = role => ({admin:'管理员',operator:'操作用户',viewer:'只读用户'}[role] || '未知角色')
export const menuLabel = key => menuOptions.find(o=>o.key===key)?.label||key
export function routeMenu(path){
  if(path==='/users'||path==='/roles')return '__admin__'
  const roots=['dashboard','domains','purchase','patterns','history','accounts','sync','telegram','audit','settings']
  const root=path.split('/')[1]
  return roots.includes(root)?root:null
}
export function canMenu(user,menu){
  if(!user || !menu)return false
  if(user.role==='admin')return true
  if(!['viewer','operator'].includes(user.role)||menu==='__admin__')return false
  return Array.isArray(user.menus)&&user.menus.includes(menu)
}
export function canOperate(user,menu){
  return canMenu(user,menu)&&(user.role==='admin'||(user.role==='operator'&&['domains','purchase','patterns','history','sync','telegram'].includes(menu)))
}
