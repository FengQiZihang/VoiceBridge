'use strict';
const $=id=>document.getElementById(id);
$('transport').textContent=location.protocol==='https:'?'已通过 HTTPS 加密连接。':'当前为 HTTP 明文连接，请勿发送敏感内容。';
let token='',invite='',pending=null,paired=false,online=false,busy=false,composing=false,lastText='',timer;
const storage={get(k){try{return sessionStorage.getItem(k)}catch{$('storage').hidden=false;return null}},set(k,v){try{sessionStorage.setItem(k,v)}catch{$('storage').hidden=false}},remove(k){try{sessionStorage.removeItem(k)}catch{}}};
const incoming=new URLSearchParams(location.hash.slice(1)).get('i');
if(incoming){storage.set('invite',incoming);storage.remove('token');storage.remove('lastText');history.replaceState(null,'',location.pathname)}
invite=storage.get('invite')||'';token=storage.get('token')||'';
$('text').value=storage.get('draft')||'';
try{pending=JSON.parse(storage.get('pending')||'null')}catch{pending=null}
lastText=storage.get('lastText')||'';
async function api(path,body,auth=token){const c=new AbortController(),t=setTimeout(()=>c.abort(),10000);try{const r=await fetch('api/'+path,{method:body===undefined?'GET':'POST',headers:{'Content-Type':'application/json',...(auth?{Authorization:'Bearer '+auth}:{})},...(body!==undefined?{body:JSON.stringify(body)}:{}),signal:c.signal,cache:'no-store'});const data=await r.json();if(!r.ok){const e=new Error(data.error||'请求失败');e.status=r.status;throw e}return data}finally{clearTimeout(t)}}
function render(){const text=$('text').value;$('count').textContent=Array.from(text).length+' 字';$('multiline').hidden=!/[\r\n]/.test(text);$('pairing').hidden=!!token||!invite;$('send').disabled=!paired||!online||busy||!!pending||composing||!text.trim()||text===lastText;$('send').textContent=busy?'正在确认…':text&&text===lastText?'本段已发送':'发送到电脑 ↗';$('connection').textContent=paired?(online?'电脑在线':'电脑暂离'):(token?'等待确认':'未连接');$('clear').disabled=busy||!!pending}
function say(text){$('result').textContent=text}
function savePending(){if(pending)storage.set('pending',JSON.stringify(pending));else storage.remove('pending')}
async function status(){if(!token){$('headline').textContent='连接你的电脑';$('status').textContent=invite?'给手机起个名字，然后在电脑上确认连接。':'请扫描电脑连接页的二维码。';render();return}try{const r=await api('pair/status');paired=r.paired;online=r.online;$('headline').textContent=paired?'已绑定这台电脑':'请在电脑确认';$('status').textContent=paired?(online?'可以发送。请先在电脑点中输入框。':'电脑正在处理或连接已中断，原文保留在这里。'):'申请已送达，点击电脑连接页中的“允许连接”。'}catch(e){online=false;if(e.status===401){paired=false;token='';invite='';storage.remove('token');storage.remove('invite');$('headline').textContent='连接已结束';$('status').textContent='绑定已结束，请重新扫描电脑上的二维码。'}else $('status').textContent='暂时无法连接中继，草稿仍保留。'}render()}
function handleResult(r){if(r.state==='pending'){say('电脑正在执行，请稍候。');return}if(r.state==='done'){lastText=pending.text;storage.set('lastText',lastText);say(r.detail+' 原文已保留。');pending=null;savePending();$('resolve').hidden=true;busy=false}else{busy=false;say(r.detail);$('resolve').hidden=false}render()}
async function checkResult(){if(!pending)return;try{handleResult(await api('phone/result?id='+encodeURIComponent(pending.id)))}catch(e){busy=false;say(e.status===404||e.status===401?'发送记录不可用。请先查看电脑，确认实际结果，再结束本次发送。':'连接中断，执行结果待核对。页面只查询结果，不会自动重复发送。');$('resolve').hidden=false;render()}}
$('pair').onclick=async()=>{if(!invite||busy)return;busy=true;$('pair').disabled=true;try{const r=await api('pair',{invite,label:$('label').value||'我的手机'},'');token=r.phone_token;storage.set('token',token);await status()}catch(e){say(e.message)}finally{busy=false;$('pair').disabled=false;render()}};
$('send').onclick=async()=>{if(composing||busy||pending||!paired||!online)return;const text=$('text').value;if(!text.trim()||text===lastText)return;const bytes=new Uint8Array(16);crypto.getRandomValues(bytes);pending={id:Array.from(bytes,b=>b.toString(16).padStart(2,'0')).join(''),text};savePending();busy=true;$('resolve').hidden=true;render();try{const r=await api('phone/send',pending);handleResult(r)}catch(e){busy=false;if(e.status===400||e.status===409||e.status===401||e.status===413){pending=null;savePending();say(e.message)}else{say('发送结果待确认。原文已保留，请先查看电脑。');$('resolve').hidden=false}render()}};
$('resolve').onclick=()=>{pending=null;savePending();busy=false;$('resolve').hidden=true;say('已结束本次发送记录。请确认需要再次输入后再发送。');render()};
$('clear').onclick=()=>{if(pending||busy)return;$('text').value='';storage.set('draft','');lastText='';storage.remove('lastText');say('');render();$('text').focus()};
$('text').addEventListener('input',()=>{storage.set('draft',$('text').value);render()});
$('text').addEventListener('compositionstart',()=>{composing=true;render()});$('text').addEventListener('compositionend',()=>{composing=false;storage.set('draft',$('text').value);render()});
let ticking=false;
async function tick(){if(ticking)return;ticking=true;try{await status();if(pending)await checkResult()}finally{ticking=false;timer=setTimeout(tick,1800)}}
document.addEventListener('visibilitychange',()=>{if(!document.hidden){clearTimeout(timer);tick()}});
render();tick();
