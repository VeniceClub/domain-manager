import { ElMessage } from 'element-plus'
export const bool = v => v===true||v===1||v==='1'
export const provider = v => ({cloudflare:'Cloudflare',godaddy:'GoDaddy',namecheap:'Namecheap'}[v]||v||'—')
export const money = v => v==null?'—':'$'+(Number(v)/100).toFixed(2)
export const fmt = (v,withTime=false) => {if(!v)return '—';let d=new Date(v);if(isNaN(d))return String(v);return new Intl.DateTimeFormat('zh-CN',{timeZone:window.dmTimeZone||'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit',...(withTime?{hour:'2-digit',minute:'2-digit',second:'2-digit',hour12:false}:{})}).format(d).replaceAll('/','-')}
export const days = v => v?Math.ceil((new Date(v)-Date.now())/86400000):null
export const states = {active:'正常',abandoned:'废弃',expired:'已过期',unknown:'未知',queued:'等待执行',running:'执行中',paused:'已暂停',review:'待核实',cancelled:'已取消',completed:'已完成',success:'成功',partial:'部分成功',failed:'失败',error:'查询异常',pending:'待执行',not_run:'未执行',submitted:'已提交',available:'可购买',unavailable:'不可购买',unsupported:'不支持',purchased:'已购买',skipped:'已跳过',over_budget:'超预算',sending:'发送中'}
export function tag(v){return ['active','success','completed','available','purchased'].includes(v)?'success':['review','partial','running','queued','paused','submitted','over_budget','sending'].includes(v)?'warning':['failed','error','expired','unavailable'].includes(v)?'danger':'info'}
export async function api(path,options={}){
 const response=await fetch('/api'+path,{credentials:'same-origin',...options,headers:{'Content-Type':'application/json','X-Domain-Manager':'1',...(options.headers||{})},body:options.body===undefined?undefined:JSON.stringify(options.body)})
 let result;try{result=await response.json()}catch{result={error:'服务响应异常'}}
 if(!response.ok){if(response.status===401&&path!='/login'){window.dispatchEvent(new Event('dm:logout'))}if(response.status===403)window.dispatchEvent(new Event('dm:permission'));throw new Error(result.error||'请求失败')}
 return result
}
export const get=p=>api(p)
export const post=(p,body={})=>api(p,{method:'POST',body})
export const put=(p,body)=>api(p,{method:'PUT',body})
export const patch=(p,body)=>api(p,{method:'PATCH',body})
export const del=p=>api(p,{method:'DELETE'})
export const query=o=>'?'+new URLSearchParams(Object.entries(o).filter(([_,v])=>v!==''&&v!==null&&v!==undefined)).toString()
export async function action(fn,success){try{const result=await fn();if(success)ElMessage.success(success);return result}catch(e){ElMessage.error(e.message);throw e}}
