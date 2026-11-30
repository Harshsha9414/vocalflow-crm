import { chromium } from 'playwright';
import { execSync } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import assert from 'node:assert/strict';

const API='http://localhost:8080';
const WEB='http://localhost:3000';
const stamp=Date.now();
const results=[]; const findings=[];
async function check(name, fn){const t=Date.now();try{await fn();results.push({name,ok:true,ms:Date.now()-t});console.log('PASS',name,`(${Date.now()-t}ms)`);}catch(e){results.push({name,ok:false,ms:Date.now()-t,error:e.message});console.log('FAIL',name,'::',e.message.split('\n')[0]);}}
function note(name,detail){findings.push({name,detail});console.log('FINDING',name,'::',detail);}
function setCookie(response){
  const list=response.headers.getSetCookie?.()??[response.headers.get('set-cookie')||''];
  const raw=list.find(c=>c.startsWith('__Host-'))||list[0]||'';
  return raw.split(';')[0];
}
async function json(path,cookie,init={}){
  const headers={...(init.headers||{})}; if(init.body) headers['Content-Type']='application/json'; if(cookie) headers.Cookie=cookie;
  const r=await fetch(API+path,{...init,headers,redirect:'manual'}); const body=await r.json().catch(()=>null); return {status:r.status,body,headers:r.headers};
}
async function createUser(prefix, seed){
  const email=`${prefix}${stamp}@vocalflow.test`; const password='password123';
  const r=await fetch(API+'/v1/auth/signup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email,password,name:`${prefix} Owner`,consent_accepted:true,consent_version:'2026-11-29'})});
  assert.equal(r.status,201,`signup ${prefix} ${r.status}`); const cookie=setCookie(r);
  for(const data of [{ui_language:'en',voice_language:'en'},{name:`${prefix} Shop`,industry:'hardware'},{gst_enabled:true,gstin:'23ABCDE1234F1Z5',state_code:'23'},{upi_id:`${prefix}@okaxis`}]){
    const p=await json('/v1/me/business',cookie,{method:'PATCH',body:JSON.stringify(data)}); assert.equal(p.status,200,`patch ${JSON.stringify(data)} ${p.status}`);
  }
  if(seed){const s=await fetch(API+'/v1/demo/seed',{method:'POST',headers:{Cookie:cookie}});assert.equal(s.status,200,'seed');}
  const me=await json('/v1/me',cookie); return {email,password,cookie,user:me.body.user,business:me.body.business};
}
function b64(obj){return Buffer.from(JSON.stringify(obj)).toString('base64url')}
function jwt(header,payload,secret){const h=b64(header),p=b64(payload),sig=crypto.createHmac('sha256',secret).update(`${h}.${p}`).digest('base64url');return `${h}.${p}.${sig}`;}

let revokedCookie='';
function redis(args){
  return execSync(`cd ../.. && docker compose exec -T redis redis-cli ${args}`,{encoding:'utf8',stdio:['ignore','pipe','pipe']}).trim();
}
const A=await createUser('seca',true); const B=await createUser('secb',true);
const aCustomers=(await json('/v1/customers',A.cookie)).body.customers;
const bCustomers=(await json('/v1/customers',B.cookie)).body.customers;
const aItems=(await json('/v1/items',A.cookie)).body.items;
const bItems=(await json('/v1/items',B.cookie)).body.items;
const aInvoices=(await json('/v1/invoices',A.cookie)).body.invoices;
const bInvoices=(await json('/v1/invoices',B.cookie)).body.invoices;
const uniqueA=`A-Secret-${stamp}`; const uniqueB=`B-Secret-${stamp}`;
const ac=await json('/v1/customers',A.cookie,{method:'POST',body:JSON.stringify({name:uniqueA,phone:'98765'+String(stamp).slice(-5)})});
assert.equal(ac.status,201,'A customer'); const aCustomer=ac.body;
const bc=await json('/v1/customers',B.cookie,{method:'POST',body:JSON.stringify({name:uniqueB,phone:'98665'+String(stamp).slice(-5)})});
assert.equal(bc.status,201,'B customer'); const bCustomer=bc.body;
const aNote=await json(`/v1/customers/${aCustomer.id}/notes`,A.cookie,{method:'POST',body:JSON.stringify({body:'A private note'})});
assert.equal(aNote.status,201,'A note');
const token=A.cookie.split('=')[1];
const secret=(fs.readFileSync('../../.env','utf8').match(/^JWT_SECRET=(.*)$/m)||[])[1]?.trim();
assert.ok(secret&&secret.length>=32,'secret readable for scan');

await check('cookie flags and token non-exposure',async()=>{
  const r=await fetch(API+'/v1/auth/signup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:`cookie${stamp}@vocalflow.test`,password:'password123',name:'Cookie Owner',consent_accepted:true,consent_version:'v1'})});
  assert.equal(r.status,201);
  const raw=(r.headers.getSetCookie?.()??[]).find(c=>c.startsWith('__Host-'))||'';
  assert.ok(raw.startsWith('__Host-vocalflow_session='),'host cookie prefix'); assert.ok(raw.includes('Secure'),'Secure'); assert.ok(raw.includes('HttpOnly'),'HttpOnly'); assert.ok(raw.includes('SameSite=Lax'),'SameSite'); assert.ok(raw.includes('Path=/'),'Path'); assert.ok(raw.includes('Max-Age=604800'),'Max-Age'); assert.ok(!raw.includes('Domain='),'Domain must be absent');
  const body=await r.json(); const text=JSON.stringify(body); assert.ok(!text.includes('eyJ'),'JWT in body'); assert.ok(!text.includes('password_hash'),'hash in body');
});

await check('logout revokes the JWT and clears both cookie names',async()=>{
  const old=A.cookie; revokedCookie=old; const before=await json('/v1/me',old); assert.equal(before.status,200,'before logout');
  const out=await fetch(API+'/v1/auth/logout',{method:'POST',headers:{Cookie:old}}); assert.equal(out.status,204);
  const cleared=(out.headers.getSetCookie?.()??[]).join('|'); assert.ok(cleared.includes('__Host-vocalflow_session=;'),'host cleared'); assert.ok(cleared.includes('vocalflow_session=;'),'legacy cleared');
  const after=await json('/v1/me',old); assert.equal(after.status,401,'revoked token still accepted');
  const login=await fetch(API+'/v1/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:A.email,password:A.password})}); assert.equal(login.status,200);
  const fresh=setCookie(login); assert.notEqual(fresh,old,'login did not rotate token'); A.cookie=fresh;
});

await check('revocation survives a Redis restart',async()=>{
  // Redis is deliberately non-persistent in Compose; revocation must come from
  // MongoDB, not a volatile cache.
  execSync('cd ../.. && docker compose restart redis',{stdio:'pipe'});
  await new Promise(r=>setTimeout(r,3500));
  const after=await json('/v1/me',revokedCookie); assert.equal(after.status,401,'revoked token valid after Redis restart');
});

await check('forged, none, wrong-key, expired, no-jti and wrong-issuer JWTs are rejected',async()=>{
  const [h,p]=token.split('.'); const payload=JSON.parse(Buffer.from(p,'base64url'));
  const attempts=[];
  attempts.push(`${h}.${b64({...payload,sub:B.user.id})}.${token.split('.')[2]}`); // tampered sub
  attempts.push(`${b64({alg:'none',typ:'JWT'})}.${p}.`); // alg none
  attempts.push(jwt({alg:'HS256',typ:'JWT'},{...payload},'wrong-secret')); // wrong key
  attempts.push(jwt({alg:'HS256',typ:'JWT'},{...payload,exp:Math.floor(Date.now()/1000)-60},secret)); // expired
  const noJti={...payload}; delete noJti.jti; attempts.push(jwt({alg:'HS256',typ:'JWT'},noJti,secret)); // no jti
  attempts.push(jwt({alg:'HS256',typ:'JWT'},{...payload,iss:'evil'},secret)); // wrong issuer
  attempts.push(jwt({alg:'HS256',typ:'JWT'},{...payload,nbf:Math.floor(Date.now()/1000)+3600},secret)); // future nbf
  attempts.push(jwt({alg:'HS256',typ:'JWT'},{...payload,sub:'000000000000000000000000'},secret)); // unknown user
  for(const t of attempts){const r=await json('/v1/me',`__Host-vocalflow_session=${t}`);assert.equal(r.status,401,'forged token accepted');}
});

await check('CSRF origin and Sec-Fetch-Site blocking',async()=>{
  const body=JSON.stringify({name:'Csrf Customer',phone:'98760'+String(stamp).slice(-5)});
  const evil=await fetch(API+'/v1/customers',{method:'POST',headers:{Cookie:A.cookie,'Content-Type':'application/json',Origin:'http://evil.example'},body}); assert.equal(evil.status,403,'evil Origin allowed');
  const cross=await fetch(API+'/v1/customers',{method:'POST',headers:{Cookie:A.cookie,'Content-Type':'application/json','Sec-Fetch-Site':'cross-site'},body}); assert.equal(cross.status,403,'cross-site fetch allowed');
  const good=await fetch(API+'/v1/customers',{method:'POST',headers:{Cookie:A.cookie,'Content-Type':'application/json',Origin:WEB},body}); assert.equal(good.status,201,'same-site blocked');
  const loginEvil=await fetch(API+'/v1/auth/login',{method:'POST',headers:{'Content-Type':'application/json',Origin:'http://evil.example'},body:JSON.stringify({email:A.email,password:A.password})}); assert.equal(loginEvil.status,403,'login CSRF allowed');
  const logoutEvil=await fetch(API+'/v1/auth/logout',{method:'POST',headers:{Cookie:A.cookie,Origin:'http://evil.example'}}); assert.equal(logoutEvil.status,403,'logout CSRF allowed');
  const still=await json('/v1/me',A.cookie); assert.equal(still.status,200,'CSRF logout cleared session');
});

await check('CORS allowlist is exact',async()=>{
  const pre=await fetch(API+'/v1/customers',{method:'OPTIONS',headers:{Origin:WEB,'Access-Control-Request-Method':'POST'}}); assert.equal(pre.status,204); assert.equal(pre.headers.get('access-control-allow-origin'),WEB); assert.equal(pre.headers.get('access-control-allow-credentials'),'true');
  const bad=await fetch(API+'/v1/customers',{method:'OPTIONS',headers:{Origin:'http://localhost:3000.evil.example','Access-Control-Request-Method':'POST'}}); assert.equal(bad.status,403); assert.equal(bad.headers.get('access-control-allow-origin'),null);
  const get=await fetch(API+'/v1/me',{headers:{Cookie:A.cookie,Origin:'http://evil.example'}}); assert.equal(get.status,200); assert.equal(get.headers.get('access-control-allow-origin'),null);
});

await check('cross-tenant IDOR is blocked on every record endpoint',async()=>{
  const paths=[`/v1/customers/${aCustomer.id}`,`/v1/customers/${aCustomer.id}/ledger`,`/v1/customers/${aCustomer.id}/notes`,`/v1/invoices/${aInvoices[0].id}`,`/v1/invoices/${aInvoices[0].id}/qr.png`,`/v1/items/${aItems[0].id}`];
  for(const path of paths){const r=await fetch(API+path,{headers:{Cookie:B.cookie}});assert.ok([403,404].includes(r.status),`${path} -> ${r.status}`);}
  const del=await fetch(API+`/v1/customers/${aCustomer.id}/notes/${aNote.body.id}`,{method:'DELETE',headers:{Cookie:B.cookie}}); assert.ok([403,404].includes(del.status),'cross-tenant note delete');
  const keep=await json(`/v1/customers/${aCustomer.id}/notes`,A.cookie); assert.ok(keep.body.notes.some(n=>n.id===aNote.body.id),'A note deleted by B');
  const voidr=await fetch(API+`/v1/invoices/${aInvoices[0].id}/void`,{method:'POST',headers:{Cookie:B.cookie,'Content-Type':'application/json'},body:JSON.stringify({reason:'attack'})}); assert.ok([403,404].includes(voidr.status),'cross-tenant void');
  const search=await json('/v1/search?q='+encodeURIComponent(uniqueA),B.cookie); assert.equal(search.body.customers.length,0,'cross-tenant search leak');
  const exportRes=await fetch(API+'/v1/export/customers.csv',{headers:{Cookie:B.cookie}}); const text=await exportRes.text(); assert.ok(!text.includes(uniqueA),'cross-tenant export leak');
});

await check('NoSQL/type-confusion login and signup payloads are rejected',async()=>{
  const obj=await fetch(API+'/v1/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:{$ne:null},password:'password123'})}); assert.equal(obj.status,400);
  const obj2=await fetch(API+'/v1/auth/signup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:{$ne:null},password:'password123',name:'Injection',consent_accepted:true,consent_version:'v1'})}); assert.equal(obj2.status,400);
});

await check('password and body limits',async()=>{
  const long='x'.repeat(129);
  const signup=await fetch(API+'/v1/auth/signup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:`long${stamp}@vocalflow.test`,password:long,name:'Long Password',consent_accepted:true,consent_version:'v1'})}); assert.equal(signup.status,422,'long signup');
  const login=await fetch(API+'/v1/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:A.email,password:long})}); assert.equal(login.status,401,'long login');
  const huge=await fetch(API+'/v1/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:A.email,password:'x'.repeat(1_100_000)})}); assert.equal(huge.status,413,'huge body');
  const wrongType=await fetch(API+'/v1/auth/login',{method:'POST',headers:{'Content-Type':'text/plain'},body:JSON.stringify({email:A.email,password:'password123'})}); assert.equal(wrongType.status,415,'text/plain JSON accepted');
  const unknownField=await fetch(API+'/v1/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:A.email,password:'password123',admin:true})}); assert.equal(unknownField.status,400,'unknown field accepted');
});

await check('XSS payloads in customer names and notes do not execute',async()=>{
  const xssName=`<img src=x onerror="window.__xss=1">${stamp}`;
  const c=await json('/v1/customers',A.cookie,{method:'POST',body:JSON.stringify({name:xssName,phone:'98555'+String(stamp).slice(-5)})}); assert.equal(c.status,201);
  const n=await json(`/v1/customers/${c.body.id}/notes`,A.cookie,{method:'POST',body:JSON.stringify({body:'<img src=x onerror="window.__noteXss=1">'})}); assert.equal(n.status,201);
  const browser=await chromium.launch({channel:'chrome'}); const ctx=await browser.newContext(); const [cn,cv]=A.cookie.split('=');
  await ctx.addCookies([{name:cn,value:cv,domain:'localhost',path:'/',secure:true,httpOnly:true,sameSite:'Lax'}]);
  const p=await ctx.newPage(); await p.goto(WEB+'/customers'); await p.waitForTimeout(600);
  await p.getByPlaceholder('Search name or phone…').fill('window.__xss'); await p.waitForTimeout(500);
  const xss=await p.evaluate(()=>window.__xss); const noteXss=await p.evaluate(()=>window.__noteXss);
  assert.equal(xss,undefined,'customer XSS executed'); assert.equal(noteXss,undefined,'note XSS executed');
  await p.goto(WEB+`/customers/${c.body.id}`); await p.waitForTimeout(500); await p.getByRole('button',{name:/Notes/}).click(); await p.waitForTimeout(300);
  assert.equal(await p.evaluate(()=>window.__noteXss),undefined,'note XSS executed after render');
  await browser.close();
});

await check('CSV formula injection is neutralised',async()=>{
  const c=await json('/v1/customers',A.cookie,{method:'POST',body:JSON.stringify({name:'=2+2',phone:'98444'+String(stamp).slice(-5)})}); assert.equal(c.status,201);
  const r=await fetch(API+'/v1/export/customers.csv',{headers:{Cookie:A.cookie}}); const text=await r.text();
  assert.ok(text.includes("'=2+2")||text.includes('"\'=2+2'),'formula not escaped');
});

await check('API and web security headers',async()=>{
  const api=await fetch(API+'/v1/meta'); assert.equal(api.headers.get('x-content-type-options'),'nosniff'); assert.equal(api.headers.get('x-frame-options'),'DENY'); assert.ok(api.headers.get('content-security-policy')?.includes("default-src 'none'")); assert.equal(api.headers.get('cache-control'),'no-store'); assert.ok(api.headers.get('strict-transport-security'));
  const web=await fetch(WEB+'/'); assert.equal(web.headers.get('x-content-type-options'),'nosniff'); assert.equal(web.headers.get('x-frame-options'),'DENY'); assert.ok(web.headers.get('content-security-policy')?.includes("frame-ancestors 'none'")); assert.ok(web.headers.get('strict-transport-security')); assert.equal(web.headers.get('x-powered-by'),null);
});

await check('login brute force is rate limited and X-Forwarded-For does not bypass it',async()=>{
  const email=`brute${stamp}@vocalflow.test`;
  const s=await fetch(API+'/v1/auth/signup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email,password:'password123',name:'Brute Target',consent_accepted:true,consent_version:'v1'})}); assert.equal(s.status,201);
  let last=0;
  for(let i=0;i<6;i++){
    const r=await fetch(API+'/v1/auth/login',{method:'POST',headers:{'Content-Type':'application/json','X-Forwarded-For':`10.0.0.${i+1}`},body:JSON.stringify({email,password:'wrong-password'})});
    last=r.status; if(r.status===429){assert.ok(r.headers.get('retry-after'),'no Retry-After');}
  }
  assert.equal(last,429,'sixth attempt was not limited');
  const good=await fetch(API+'/v1/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email,password:'password123'})}); assert.equal(good.status,429,'locked account allowed after limit');
  // Activate the IP and signup limiters directly in Redis so the test does not
  // create dozens of accounts; this exercises the same production code path.
  const signupKey=redis('--scan --pattern "rl:signup:*"').split('\n').filter(Boolean)[0];
  assert.ok(signupKey,'no signup limiter key found'); redis(`SET ${signupKey} 30 EX 3600`);
  const signupLimited=await fetch(API+'/v1/auth/signup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:`limited${stamp}@vocalflow.test`,password:'password123',name:'Limited',consent_accepted:true,consent_version:'v1'})}); assert.equal(signupLimited.status,429,'signup limiter not enforced'); redis(`DEL ${signupKey}`);
  const ipKey=redis('--scan --pattern "rl:login-ip:*"').split('\n').filter(Boolean)[0];
  if(ipKey){redis(`SET ${ipKey} 30 EX 900`);const ipLimited=await fetch(API+'/v1/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:A.email,password:A.password})});assert.equal(ipLimited.status,429,'login IP limiter not enforced');redis(`DEL ${ipKey}`);}
});

await check('WebSocket rejects unauthenticated and cross-tenant context',async()=>{
  const browser=await chromium.launch({channel:'chrome'});
  const anon=await browser.newContext(); const ap=await anon.newPage(); await ap.goto(WEB+'/login');
  const noCookie=await ap.evaluate(()=>new Promise(resolve=>{const ws=new WebSocket('ws://localhost:8080/ws/voice');const t=setTimeout(()=>resolve('timeout'),4000);ws.onopen=()=>{clearTimeout(t);resolve('open')};ws.onerror=()=>{clearTimeout(t);resolve('error')}}));
  assert.equal(noCookie,'error','websocket opened without auth'); await anon.close();
  const ctx=await browser.newContext(); const [cn,cv]=A.cookie.split('='); await ctx.addCookies([{name:cn,value:cv,domain:'localhost',path:'/',secure:true,httpOnly:true,sameSite:'Lax'}]);
  const p=await ctx.newPage(); await p.goto(WEB+'/app'); await p.waitForTimeout(400);
  const events=await p.evaluate(async ({bId})=>{
    return await new Promise(resolve=>{
      const out=[]; const ws=new WebSocket('ws://localhost:8080/ws/voice');
      const timer=setTimeout(()=>{ws.close();resolve(out)},4000);
      ws.onmessage=e=>{try{out.push(JSON.parse(e.data))}catch{}};
      ws.onopen=()=>{ws.send(JSON.stringify({type:'start',session_id:'sec',turn_id:'1',language:'en',mode:'command',context:{page:'customer',customer_id:bId}}));ws.send(JSON.stringify({type:'text',text:'500 jama kiye',language:'en'}));};
      ws.onerror=()=>{clearTimeout(timer);resolve(out)};
      ws.onclose=()=>{clearTimeout(timer);resolve(out)};
    });
  },{bId:bCustomer.id});
  const committed=events.find(e=>e.type==='committed'); assert.equal(committed,undefined,'cross-tenant context committed a record');
  const proposal=events.find(e=>e.type==='proposal'); assert.ok(!proposal||proposal.record?.customer_name!==uniqueB,'cross-tenant proposal leaked');
  await ctx.close();
  const revoked=await browser.newContext(); const [rn,rv]=revokedCookie.split('='); await revoked.addCookies([{name:rn,value:rv,domain:'localhost',path:'/',secure:true,httpOnly:true,sameSite:'Lax'}]);
  const rp=await revoked.newPage(); await rp.goto(WEB+'/login');
  const revokedWs=await rp.evaluate(()=>new Promise(resolve=>{const ws=new WebSocket('ws://localhost:8080/ws/voice');const t=setTimeout(()=>resolve('timeout'),4000);ws.onopen=()=>{clearTimeout(t);resolve('open')};ws.onerror=()=>{clearTimeout(t);resolve('error')}}));
  assert.equal(revokedWs,'error','revoked token opened a websocket'); await revoked.close();
  // Bad origin: a page served from a non-allowlisted origin with a valid cookie.
  const server=http.createServer((req,res)=>{res.writeHead(200,{'Content-Type':'text/html'});res.end('<html>bad origin</html>')});
  await new Promise(r=>server.listen(9999,'127.0.0.1',r));
  const evil=await browser.newContext(); await evil.addCookies([{name:cn,value:cv,domain:'127.0.0.1',path:'/',secure:true,httpOnly:true,sameSite:'Lax'}]);
  const ep=await evil.newPage(); await ep.goto('http://127.0.0.1:9999/');
  const badOrigin=await ep.evaluate(()=>new Promise(resolve=>{const ws=new WebSocket('ws://127.0.0.1:8080/ws/voice');const t=setTimeout(()=>resolve('timeout'),4000);ws.onopen=()=>{clearTimeout(t);resolve('open')};ws.onerror=()=>{clearTimeout(t);resolve('error')}}));
  server.close(); await evil.close(); assert.equal(badOrigin,'error','websocket accepted a disallowed origin');
  await browser.close();
});

await check('.env permissions and startup secret enforcement',async()=>{
  const mode=fs.statSync('../../.env').mode & 0o777; assert.ok((mode&0o077)===0,`env mode ${mode.toString(8)}`);
  let exited=false; try{execSync('docker run --rm -e APP_ENV=production -e JWT_SECRET=short -e COOKIE_SECURE=true vocalflow-api',{stdio:'pipe'});}catch(e){exited=true;}
  assert.equal(exited,true,'weak production secret did not stop startup');
  let insecure=false; try{execSync(`docker run --rm -e APP_ENV=production -e JWT_SECRET=${secret} -e COOKIE_SECURE=false vocalflow-api`,{stdio:'pipe'});}catch(e){insecure=true;}
  assert.equal(insecure,true,'production accepted COOKIE_SECURE=false');
});

fs.writeFileSync('/tmp/vf_auth_security_results.json',JSON.stringify({results,findings},null,2));
const failed=results.filter(r=>!r.ok);
console.log(`\n==== ${results.length-failed.length}/${results.length} auth security checks passed, ${findings.length} findings ====`);
if(failed.length){for(const f of failed) console.log('FAILED',f.name,'::',f.error); process.exit(1);}
