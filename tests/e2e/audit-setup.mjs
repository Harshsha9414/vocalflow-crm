import fs from 'node:fs';
const API='http://localhost:8080';
const stamp=Date.now();
async function create(prefix, business, seed) {
  const email=`${prefix}${stamp}@vocalflow.test`;
  const password='password123';
  const signup=await fetch(API+'/v1/auth/signup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email,password,name:`${prefix} Owner`,consent_accepted:true,consent_version:'2026-11-29'})});
  if(!signup.ok) throw new Error('signup '+await signup.text());
  const cookie=signup.headers.get('set-cookie').split(';')[0];
  const headers={'Content-Type':'application/json',Cookie:cookie};
  const patches=[
    {ui_language:'en',voice_language:'en',tts_provider:'off'},
    {name:business.name,industry:business.industry},
    {gst_enabled:true,gstin:'23ABCDE1234F1Z5',state_code:'23'},
    {upi_id:'audit@okaxis'},
    {phone:'9876501234'},
    {invoice_prefix:'AU'},
    {address:{line1:'12 Main Road',line2:'Near Bus Stand',city:'Bhopal',state:'Madhya Pradesh',pincode:'462001'}},
  ];
  for(const data of patches){const r=await fetch(API+'/v1/me/business',{method:'PATCH',headers,body:JSON.stringify(data)}); if(!r.ok) throw new Error('patch '+JSON.stringify(data)+' '+await r.text());}
  if(seed){const r=await fetch(API+'/v1/demo/seed',{method:'POST',headers}); if(!r.ok) throw new Error('seed '+await r.text());}
  return {email,password,cookie};
}
const main=await create('audit', {name:'Audit Hardware',industry:'hardware'}, true);
const demo=await create('demoaudit', {name:'Audit Demo Shop',industry:'kirana'}, false);
const headers={Cookie:main.cookie};
async function get(path){const r=await fetch(API+path,{headers}); return {status:r.status, body:await r.json().catch(()=>null)}}
const customers=(await get('/v1/customers')).body.customers;
const invoices=(await get('/v1/invoices')).body.invoices;
const items=(await get('/v1/items')).body.items;
const payments=(await get('/v1/payments')).body.payments;
const customer=customers.find(c=>c.balance_paise>0)||customers[0];
const unpaid=invoices.find(i=>i.status==='unpaid'&&i.customer_id===customer.id)||invoices.find(i=>i.status==='unpaid')||invoices[0];
const paid=invoices.find(i=>i.status==='paid')||invoices[0];
const item=items.find(i=>i.name==='Gehu')||items[0];
const data={stamp,main,demo,customer,invoice:unpaid,paidInvoice:paid,item,counts:{customers:customers.length,invoices:invoices.length,items:items.length,payments:payments.length}};
fs.writeFileSync('/tmp/vf_audit.json',JSON.stringify(data,null,2));
console.log(JSON.stringify({main:main.email,demo:demo.email,counts:data.counts,customer:customer.name,unpaid:unpaid.number,item:item.name},null,2));
