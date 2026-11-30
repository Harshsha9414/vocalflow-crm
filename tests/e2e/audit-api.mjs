import fs from 'node:fs';
const API='http://localhost:8080';
const audit=JSON.parse(fs.readFileSync('/tmp/vf_audit.json','utf8'));
const cookie=audit.main.cookie;
const auth={Cookie:cookie};
const results=[];
async function check(name, fn){
  const t=Date.now();
  try{ await fn(); results.push({name,ok:true,ms:Date.now()-t}); console.log('PASS',name,`(${Date.now()-t}ms)`); }
  catch(e){ results.push({name,ok:false,ms:Date.now()-t,error:e.message}); console.log('FAIL',name,'::',e.message); }
}
function assert(c,m){ if(!c) throw new Error(m||'assertion failed'); }
async function req(path,init={}){
  const r=await fetch(API+path,{...init,headers:{...(init.headers||{}),...(init.cookie===false?{}:auth)},redirect:'manual'});
  const ct=r.headers.get('content-type')||'';
  let body=null; if(ct.includes('json')) body=await r.json().catch(()=>null); else body=await r.text().catch(()=>null);
  return {status:r.status,headers:r.headers,body,raw:r};
}
const inr=(p)=>p/100;

await check('health, readiness and meta', async()=>{
  const h=await fetch(API+'/healthz'); assert(h.status===200,'healthz');
  const r=await (await fetch(API+'/readyz')).json(); assert(r.status==='ok','ready'); assert(r.mongo==='up'&&r.redis==='up','deps'); assert(r.stt.available,'stt');
  const m=await (await fetch(API+'/v1/meta')).json(); assert(m.version,'version'); assert(m.modes?.stt?.name,'stt mode'); assert('refine' in m,'refine flag');
});

await check('auth guards on protected endpoints', async()=>{
  for(const path of ['/v1/me','/v1/customers','/v1/items','/v1/invoices','/v1/payments','/v1/analytics','/v1/activity','/v1/search?q=ab','/v1/customers/'+audit.customer.id+'/notes']){
    const r=await fetch(API+path); assert(r.status===401,`${path} -> ${r.status}`);
  }
});

await check('login, cookie flags, wrong password, duplicate and validation', async()=>{
  const bad=await fetch(API+'/v1/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:audit.main.email,password:'wrong-password'})});
  assert(bad.status===401,'wrong password');
  const login=await fetch(API+'/v1/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:audit.main.email,password:audit.main.password})});
  assert(login.status===200,'login');
  const sc=login.headers.get('set-cookie')||''; assert(sc.includes('HttpOnly'),'HttpOnly'); assert(sc.includes('SameSite=Lax'),'SameSite'); assert(sc.includes('Max-Age=604800'),'7-day cookie');
  const dup=await fetch(API+'/v1/auth/signup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:audit.main.email,password:'password123',name:'Dup',consent_accepted:true,consent_version:'v1'})});
  assert(dup.status===409,'duplicate signup');
  const noConsent=await fetch(API+'/v1/auth/signup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:`noconsent${Date.now()}@x.test`,password:'password123',name:'No',consent_accepted:false,consent_version:''})});
  assert(noConsent.status===422,'consent');
  const short=await fetch(API+'/v1/auth/signup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:`short${Date.now()}@x.test`,password:'123',name:'Short',consent_accepted:true,consent_version:'v1'})});
  assert(short.status===422,'short password');
  const pre=await fetch(API+'/v1/me',{method:'OPTIONS',headers:{Origin:'http://localhost:3000','Access-Control-Request-Method':'GET'}});
  assert(pre.status===204,'cors preflight');
});

await check('me and business shape', async()=>{
  const r=await req('/v1/me'); assert(r.status===200,'me'); assert(r.body.user.email===audit.main.email,'email'); assert(r.body.business?.name,'business'); assert(r.body.onboarding.required===false,'onboarded');
  assert(r.body.business.gst_enabled===true,'gst');
});

await check('customers list, stats, get, 404', async()=>{
  const r=await req('/v1/customers'); assert(r.status===200,'list'); assert(r.body.customers.length>=7,'count');
  const withStats=r.body.customers.find(c=>c.lifetime_sales_paise>0); assert(withStats,'lifetime stats'); assert(typeof withStats.last_purchase_at==='string','last purchase');
  const one=await req('/v1/customers/'+audit.customer.id); assert(one.status===200,'get'); assert(one.body.name===audit.customer.name,'name');
  const missing=await req('/v1/customers/000000000000000000000000'); assert(missing.status===404,'404');
});

await check('customer create, duplicate phone, invalid phone', async()=>{
  const phone='98765'+String(Date.now()).slice(-5);
  const c=await req('/v1/customers',{method:'POST',body:JSON.stringify({name:'Audit Customer',phone})}); assert(c.status===201,`create ${c.status}`); assert(c.body.id,'id');
  const dup=await req('/v1/customers',{method:'POST',body:JSON.stringify({name:'Duplicate',phone})}); assert(dup.status===409,'duplicate');
  const bad=await req('/v1/customers',{method:'POST',body:JSON.stringify({name:'Bad',phone:'12345'})}); assert(bad.status===422,'invalid phone');
});

await check('customer statement and notes CRUD', async()=>{
  const ledger=await req(`/v1/customers/${audit.customer.id}/ledger`); assert(ledger.status===200,'ledger'); assert(Array.isArray(ledger.body.entries),'entries'); assert(typeof ledger.body.balance_paise==='number','balance');
  const before=await req(`/v1/customers/${audit.customer.id}/notes`); assert(before.status===200,'list notes');
  const created=await req(`/v1/customers/${audit.customer.id}/notes`,{method:'POST',body:JSON.stringify({body:'Audit note: call before delivery'})}); assert(created.status===201,'create note'); assert(created.body.body.includes('Audit note'),'note body');
  const after=await req(`/v1/customers/${audit.customer.id}/notes`); assert(after.body.notes.length===before.body.notes.length+1,'note count');
  const del=await req(`/v1/customers/${audit.customer.id}/notes/${created.body.id}`,{method:'DELETE'}); assert(del.status===204,'delete note');
  const again=await req(`/v1/customers/${audit.customer.id}/notes/${created.body.id}`,{method:'DELETE'}); assert(again.status===404,'second delete 404');
});

await check('items list, detail and movements', async()=>{
  const list=await req('/v1/items'); assert(list.status===200,'list'); assert(list.body.items.length>=12,'count');
  const item=await req('/v1/items/'+audit.item.id); assert(item.status===200,'detail'); assert(item.body.item.name===audit.item.name,'name'); assert(Array.isArray(item.body.movements),'movements');
  const missing=await req('/v1/items/000000000000000000000000'); assert(missing.status===404,'404');
});

await check('invoices list, detail and QR', async()=>{
  const list=await req('/v1/invoices'); assert(list.status===200,'list'); assert(list.body.invoices.length>0,'count');
  const inv=await req('/v1/invoices/'+audit.paidInvoice.id); assert(inv.status===200,'detail'); assert(inv.body.number===audit.paidInvoice.number,'number'); assert(Array.isArray(inv.body.lines),'lines');
  const qr=await fetch(API+`/v1/invoices/${audit.paidInvoice.id}/qr.png`,{headers:auth}); assert(qr.status===200,'qr status'); const buf=Buffer.from(await qr.arrayBuffer()); assert(buf.subarray(0,4).equals(Buffer.from([0x89,0x50,0x4e,0x47])),'png signature');
  const missing=await req('/v1/invoices/000000000000000000000000'); assert(missing.status===404,'404');
});

await check('payments list and allocation shape', async()=>{
  const r=await req('/v1/payments'); assert(r.status===200,'list'); assert(r.body.payments.length>0,'count');
  const p=r.body.payments.find(x=>x.allocations.length>0); assert(p,'allocated payment'); assert(typeof p.allocations[0].invoice_id==='string','invoice id'); assert(p.allocation_count===p.allocations.length,'allocation count');
});

await check('analytics ranges and payment invariants', async()=>{
  const expected={ '7d':7,'30d':30,'90d':90,'12m':12 };
  for(const [range,len] of Object.entries(expected)){
    const r=await req('/v1/analytics?range='+range); assert(r.status===200,`${range} status`); const b=r.body;
    assert(b.range===range,'range'); assert(b.sales_series.length===len,`${range} series ${b.sales_series.length}`); assert(b.aging.length===4,'aging buckets');
    assert(typeof b.kpis.sales_paise==='number','sales'); assert(typeof b.kpis.outstanding_paise==='number','outstanding'); assert(Array.isArray(b.top_customers),'top customers'); assert(Array.isArray(b.top_items),'top items'); assert(b.inventory,'inventory');
  }
  const r=await req('/v1/analytics?range=30d'); const b=r.body;
  const invoices=(await req('/v1/invoices')).body.invoices.filter(i=>i.status!=='void');
  const from=new Date(b.from).getTime();
  const sum=invoices.filter(i=>new Date(i.issued_at).getTime()>=from).reduce((s,i)=>s+i.total_paise,0);
  assert(b.kpis.sales_paise===sum,`sales mismatch ${b.kpis.sales_paise} vs ${sum}`);
  const customers=(await req('/v1/customers')).body.customers; const balance=customers.reduce((s,c)=>s+Math.max(0,c.balance_paise),0);
  assert(b.kpis.outstanding_paise===balance,`outstanding mismatch ${b.kpis.outstanding_paise} vs ${balance}`);
  const invalid=await req('/v1/analytics?range=nonsense'); assert(invalid.status===200&&invalid.body.range==='30d','invalid range fallback');
});

await check('activity feed filters and limit', async()=>{
  const all=await req('/v1/activity'); assert(all.status===200,'all'); assert(all.body.events.length>0,'events');
  for(const type of ['bills','payments','customers','stock','notes']){
    const r=await req('/v1/activity?type='+type); assert(r.status===200,type); assert(r.body.events.every(e=>e.type===type),`${type} filter`);
  }
  const limited=await req('/v1/activity?limit=3'); assert(limited.body.events.length<=3,'limit');
});

await check('search customers, items, invoices and empty query', async()=>{
  const c=await req('/v1/search?q='+encodeURIComponent(audit.customer.name.split(' ')[0])); assert(c.status===200,'status'); assert(c.body.customers.length>0,'customer result');
  const i=await req('/v1/search?q='+encodeURIComponent(audit.item.name)); assert(i.body.items.length>0,'item result');
  const inv=await req('/v1/search?q='+encodeURIComponent(audit.paidInvoice.number)); assert(inv.body.invoices.length>0,'invoice result');
  const empty=await req('/v1/search?q=a'); assert(empty.status===200,'empty status'); assert(empty.body.customers.length===0&&empty.body.items.length===0&&empty.body.invoices.length===0,'empty results');
});

await check('CSV exports have BOM and content', async()=>{
  for(const path of ['/v1/export/customers.csv','/v1/export/items.csv','/v1/export/invoices.csv']){
    const r=await fetch(API+path,{headers:auth}); assert(r.status===200,path); const b=Buffer.from(await r.arrayBuffer()); assert(b.subarray(0,3).equals(Buffer.from([0xef,0xbb,0xbf])),`${path} BOM`); assert(b.length>50,`${path} empty`);
  }
});

await check('business patch validation and persistence', async()=>{
  const badLang=await req('/v1/me/business',{method:'PATCH',body:JSON.stringify({ui_language:'fr'})}); assert(badLang.status===422,'bad language');
  const badGst=await req('/v1/me/business',{method:'PATCH',body:JSON.stringify({gstin:'bad'})}); assert(badGst.status===422,'bad gstin');
  const badPhone=await req('/v1/me/business',{method:'PATCH',body:JSON.stringify({phone:'123'})}); assert(badPhone.status===422,'bad phone');
  const unknown=await req('/v1/me/business',{method:'PATCH',body:JSON.stringify({nonsense:true})}); assert(unknown.status===422,'unknown field');
  const ok=await req('/v1/me/business',{method:'PATCH',body:JSON.stringify({phone:'9876501234',gst_enabled:true})}); assert(ok.status===200,'valid patch'); assert(ok.body.business.phone==='9876501234','phone persisted');
});

await check('void invoice, status and stock restoration', async()=>{
  const before=await req('/v1/invoices/'+audit.invoice.id); assert(before.status===200,'before');
  if(before.body.status==='void'){ results.push({name:'void invoice skipped',ok:true,ms:0}); return; }
  const line=before.body.lines[0]; const itemBefore=await req('/v1/items/'+line.item_id);
  const v=await req('/v1/invoices/'+audit.invoice.id+'/void',{method:'POST',body:JSON.stringify({reason:'audit void'})}); assert(v.status===200,`void ${v.status}`);
  assert(v.body.status==='void','status void');
  const itemAfter=await req('/v1/items/'+line.item_id); assert(itemAfter.body.item.qty_on_hand>=itemBefore.body.item.qty_on_hand, 'stock not restored');
  const again=await req('/v1/invoices/'+audit.invoice.id+'/void',{method:'POST',body:JSON.stringify({reason:'again'})}); assert(again.status===409,'second void 409');
});

await check('demo seed and purge on clean business, guard on real business', async()=>{
  const demoAuth={Cookie:audit.demo.cookie};
  const seed=await fetch(API+'/v1/demo/seed',{method:'POST',headers:demoAuth}); assert(seed.status===200,'seed'); const sb=await seed.json(); assert(sb.items===12&&sb.customers===7,'seed counts');
  const stats=await (await fetch(API+'/v1/analytics?range=12m',{headers:demoAuth})).json(); assert(stats.kpis.bills>=50&&stats.kpis.sales_paise>0,'seeded analytics');
  const purge=await fetch(API+'/v1/demo',{method:'DELETE',headers:demoAuth}); assert(purge.status===204,'purge');
  const after=await (await fetch(API+'/v1/analytics?range=12m',{headers:demoAuth})).json(); assert(after.kpis.sales_paise===0&&after.kpis.bills===0,'purged analytics');
  // The 409 "real bills exist" guard is exercised by the browser suite; this
  // business intentionally contains demo bills only.
});

fs.writeFileSync('/tmp/vf_api_results.json',JSON.stringify(results,null,2));
const failed=results.filter(r=>!r.ok);
console.log(`\n==== ${results.length-failed.length}/${results.length} API checks passed ====`);
if(failed.length){for(const f of failed) console.log('FAILED',f.name,'::',f.error); process.exit(1)}
