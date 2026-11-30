import { chromium } from 'playwright';
import fs from 'node:fs';
import assert from 'node:assert/strict';

const WEB='http://localhost:3000';
const audit=JSON.parse(fs.readFileSync('/tmp/vf_audit.json','utf8'));
const results=[]; const findings=[]; const routeReports=[]; const consoleErrors=[]; const networkFailures=[];
async function check(name, fn){const t=Date.now();try{await fn();results.push({name,ok:true,ms:Date.now()-t});console.log('PASS',name,`(${Date.now()-t}ms)`);}catch(e){results.push({name,ok:false,ms:Date.now()-t,error:e.message});console.log('FAIL',name,'::',e.message.split('\n')[0]);}}
function note(name,detail){findings.push({name,detail});console.log('NOTE',name,'::',detail);}

const browser=await chromium.launch({channel:'chrome'});
const ctx=await browser.newContext({viewport:{width:1440,height:1000},acceptDownloads:true});
const [mainCookieName,mainCookieValue]=audit.main.cookie.split(';')[0].split('=');
await ctx.addCookies([{name:mainCookieName,value:mainCookieValue,domain:'localhost',path:'/'}]);
const page=await ctx.newPage();

const routes=[
  ['/','landing'],['/login','login page'],['/signup','signup page'],
  ['/app','dashboard'],['/customers','customers list'],['/customers/'+audit.customer.id,'customer record'],
  ['/invoices','invoices list'],['/invoices/'+audit.paidInvoice.id,'invoice record'],
  ['/stock','inventory list'],['/stock/'+audit.item.id,'item record'],
  ['/payments','payments'],['/analytics','analytics'],['/activity','activity'],
  ['/reports','reports'],['/settings','settings'],['/voice','voice console'],
  ['/language','language redirect'],['/onboarding','onboarding redirect'],
];

async function auditRoute(path,label,mobile=false){
  const errors=[]; const failed=[];
  const onConsole=(m)=>{if(m.type()==='error') errors.push(m.text());};
  const onPageError=(e)=>errors.push('pageerror: '+e.message);
  const onResponse=(res)=>{if(res.status()>=400 && !res.url().includes('favicon')) failed.push(`${res.status()} ${res.url().replace(WEB,'')}`);};
  page.on('console',onConsole); page.on('pageerror',onPageError); page.on('response',onResponse);
  let status=0;
  try{
    const response=await page.goto(WEB+path,{waitUntil:'domcontentloaded',timeout:30000});
    status=response?.status()??0;
    await page.waitForTimeout(1000);
    const data=await page.evaluate(()=>({
      text:document.body.innerText,
      overflow:document.documentElement.scrollWidth-window.innerWidth,
      buttons:Array.from(document.querySelectorAll('button')).map(b=>({name:(b.getAttribute('aria-label')||b.innerText||'').trim().replace(/\s+/g,' '),disabled:b.disabled})),
      links:Array.from(document.querySelectorAll('a[href]')).map(a=>a.getAttribute('href')),
      images:Array.from(document.images).filter(img=>!img.complete||img.naturalWidth===0).map(img=>img.getAttribute('src')),
      title:document.title,
    }));
    const unlabeled=data.buttons.filter(b=>!b.name);
    if(unlabeled.length) note(`${label}: ${unlabeled.length} unlabeled button(s)`,JSON.stringify(unlabeled.slice(0,3)));
    if(data.images.length) note(`${label}: broken images`,JSON.stringify(data.images));
    if(data.text.includes('Application error')||data.text.includes('This page could not be found')||data.text.includes('Internal Server Error')) throw new Error('error page rendered');
    if(status!==200) throw new Error(`HTTP ${status}`);
    if(data.overflow>1 && !mobile) note(`${label}: desktop horizontal overflow`,String(data.overflow));
    routeReports.push({path,label,mobile,status,final:page.url(),overflow:data.overflow,title:data.title,buttons:data.buttons.map(b=>b.name),links:data.links,text:data.text.slice(0,160)});
  } finally {page.off('console',onConsole);page.off('pageerror',onPageError);page.off('response',onResponse);}
  if(errors.length){consoleErrors.push({path,errors});}
  if(failed.length){networkFailures.push({path,failed});}
  return {status,errors,failed};
}

await check('every workspace/auth route renders without an error page', async()=>{
  for(const [path,label] of routes){await auditRoute(path,label);}
  const bad=routeReports.filter(r=>r.status!==200);
  assert.equal(bad.length,0,`non-200 routes: ${bad.map(b=>b.path+':'+b.status).join(', ')}`);
});
await check('no console errors or failed API requests on route crawl', async()=>{
  assert.equal(consoleErrors.length,0,`console: ${JSON.stringify(consoleErrors).slice(0,500)}`);
  assert.equal(networkFailures.length,0,`network: ${JSON.stringify(networkFailures).slice(0,500)}`);
});
await check('all internal links resolve to known routes', async()=>{
  const hrefs=new Set(); for(const r of routeReports) for(const h of r.links||[]) if(h?.startsWith('/')&&!h.startsWith('/#')) hrefs.add(h);
  for(const h of [...hrefs].slice(0,40)){const res=await page.goto(WEB+h,{waitUntil:'domcontentloaded'}); assert.ok(res&&res.status()<400,`${h} -> ${res?.status()}`);}
  console.log('checked links',Math.min(hrefs.size,40),'of',hrefs.size);
});

await check('sidebar collapse and expand', async()=>{
  await page.goto(WEB+'/app'); await page.waitForTimeout(600);
  const aside=page.locator('aside').first(); const before=await aside.evaluate(el=>el.getBoundingClientRect().width);
  await page.getByRole('button',{name:'Collapse sidebar'}).click(); await page.waitForTimeout(300);
  const collapsed=await aside.evaluate(el=>el.getBoundingClientRect().width);
  await page.getByRole('button',{name:'Expand sidebar'}).click(); await page.waitForTimeout(300);
  const expanded=await aside.evaluate(el=>el.getBoundingClientRect().width);
  assert.ok(collapsed<before&&expanded>collapsed,`${before}/${collapsed}/${expanded}`);
});

await check('sidebar navigation links work', async()=>{
  const links=[['/app','Dashboard'],['/customers','Customers'],['/invoices','Bills'],['/stock','Inventory'],['/payments','Payments'],['/analytics','Analytics'],['/reports','Reports'],['/activity','Activity'],['/settings','Settings'],['/voice','Voice console']];
  for(const [href,label] of links){
    await page.goto(WEB+'/app'); await page.waitForTimeout(250);
    await page.locator(`aside a[href="${href}"]`).first().click();
    await page.waitForTimeout(450);
    assert.equal(new URL(page.url()).pathname,href,`${label} -> ${page.url()}`);
  }
});

await check('command palette search, keyboard, and navigation', async()=>{
  await page.goto(WEB+'/app'); await page.waitForTimeout(500);
  await page.getByRole('button',{name:'New',exact:true}).click();
  await page.getByLabel('Command palette search').waitFor({timeout:5000});
  await page.keyboard.press('Escape');
  await page.getByRole('button',{name:'Search or run a command'}).click();
  await page.getByLabel('Command palette search').waitFor({timeout:5000});
  await page.getByLabel('Command palette search').fill('Anita');
  await page.getByRole('button',{name:/Anita Devi/}).first().waitFor({timeout:8000});
  await page.keyboard.press('Escape');
  await page.keyboard.press('Meta+k');
  await page.getByLabel('Command palette search').waitFor({timeout:5000});
  await page.getByLabel('Command palette search').fill('payments');
  await page.keyboard.press('Enter');
  await page.waitForURL('**/payments',{timeout:8000});
  assert.equal(new URL(page.url()).pathname,'/payments');
});

await check('dashboard range controls and charts update', async()=>{
  await page.goto(WEB+'/app'); await page.waitForTimeout(800);
  for(const [label,expected] of [['7 days',7],['90 days',90],['12 months',12]]){
    await page.getByRole('button',{name:label,exact:true}).click(); await page.waitForTimeout(500);
    await page.getByText(`Sales · ${label}`,{exact:true}).waitFor({timeout:5000});
    const bars=await page.locator('div[title*="₹"]').count();
    assert.ok(bars>0,`no chart bars for ${label}`);
    if(label==='12 months') assert.equal(bars,12,`12m bars ${bars}`);
    if(label==='7 days') assert.equal(bars,7,`7d bars ${bars}`);
  }
});

await check('customers table, search, filters, board and record link', async()=>{
  await page.goto(WEB+'/customers'); await page.waitForTimeout(600);
  await page.getByRole('button',{name:'Board view'}).click(); await page.getByText('Has dues',{exact:true}).waitFor({timeout:5000});
  await page.getByRole('button',{name:'Table view'}).click();
  await page.getByPlaceholder('Search name or phone…').fill('Anita'); await page.waitForTimeout(300);
  assert.ok(await page.getByText('Anita Devi').first().isVisible(),'search result');
  await page.getByPlaceholder('Search name or phone…').fill(''); await page.waitForTimeout(200);
  await page.getByRole('button',{name:'Due',exact:true}).click(); await page.waitForTimeout(300);
  await page.getByRole('button',{name:'All',exact:true}).click();
  await page.getByRole('link',{name:/Anita Devi/}).first().click();
  await page.waitForURL(/\/customers\/[a-f0-9]+/,{timeout:8000});
});

await check('customer record tabs, notes, links and context voice', async()=>{
  await page.goto(WEB+`/customers/${audit.customer.id}`); await page.waitForTimeout(700);
  for(const tab of ['Bills','Ledger','Notes','Overview']){await page.getByRole('button',{name:new RegExp(`^${tab}`)}).click(); await page.waitForTimeout(250);}
  await page.getByRole('button',{name:'Add note'}).click(); await page.waitForTimeout(250);
  const note=`Audit UI note ${Date.now()}`;
  await page.locator('textarea').fill(note); await page.getByRole('button',{name:'Save note'}).click();
  await page.getByText(note,{exact:true}).waitFor({timeout:8000});
  page.once('dialog',d=>d.accept());
  await page.locator('li').filter({hasText:note}).getByRole('button',{name:'Delete note'}).click();
  await page.getByText(note,{exact:true}).waitFor({state:'hidden',timeout:5000});
  assert.equal(await page.getByText(note,{exact:true}).count(),0,'note still visible');
  const call=page.getByRole('link',{name:'Call'}); assert.ok((await call.getAttribute('href'))?.startsWith('tel:'),'call href');
  assert.equal(await page.getByRole('link',{name:'Payment',exact:true}).getAttribute('href'),'/voice','payment link');
  assert.equal(await page.getByRole('link',{name:'New bill',exact:true}).getAttribute('href'),'/voice','bill link');
  await page.getByRole('button',{name:'Open voice'}).click(); await page.getByText(`Commands apply to ${audit.customer.name}.`).waitFor({timeout:5000});
  await page.getByRole('button',{name:'Close voice'}).click();
});

await check('invoices table, search, filters, board and record link', async()=>{
  await page.goto(WEB+'/invoices'); await page.waitForTimeout(600);
  await page.getByRole('button',{name:'Board view'}).click(); await page.getByText('Unpaid',{exact:true}).first().waitFor({timeout:5000});
  await page.getByRole('button',{name:'Table view'}).click();
  await page.getByPlaceholder('Search bill or customer…').fill(audit.paidInvoice.number); await page.waitForTimeout(300);
  assert.ok(await page.getByText(audit.paidInvoice.number).first().isVisible(),'search result');
  await page.getByPlaceholder('Search bill or customer…').fill(''); await page.waitForTimeout(200);
  await page.getByRole('button',{name:'Paid',exact:true}).click(); await page.waitForTimeout(250);
  await page.getByRole('button',{name:'All',exact:true}).click();
  await page.getByRole('link',{name:audit.paidInvoice.number}).first().click();
  await page.waitForURL(/\/invoices\/[a-f0-9]+/,{timeout:8000});
});

await check('invoice record QR, PDF, print, customer link and voice answer', async()=>{
  await page.goto(WEB+`/invoices/${audit.paidInvoice.id}`); await page.waitForTimeout(900);
  const qr=page.locator('img[alt="UPI payment QR code"]'); await qr.waitFor({timeout:10000}); assert.ok((await qr.evaluate(el=>el.naturalWidth))>0,'qr natural width');
  const [download]=await Promise.all([page.waitForEvent('download',{timeout:60000}),page.getByRole('button',{name:'PDF',exact:true}).click()]);
  await download.saveAs('/tmp/audit-invoice.pdf'); const pdf=fs.readFileSync('/tmp/audit-invoice.pdf'); assert.ok(pdf.length>10000,`pdf ${pdf.length}`); assert.equal(pdf.subarray(0,4).toString(),'%PDF');
  await page.evaluate(()=>{window.__printed=false;window.print=()=>{window.__printed=true}});
  await page.getByRole('button',{name:'Print'}).click(); assert.equal(await page.evaluate(()=>window.__printed),true,'print not called');
  await page.getByRole('link',{name:audit.paidInvoice.customer_snapshot.name}).first().click(); await page.waitForURL(/\/customers\/[a-f0-9]+/,{timeout:8000});
  await page.goto(WEB+`/invoices/${audit.paidInvoice.id}`); await page.waitForTimeout(500);
  await page.getByRole('button',{name:'Open voice'}).click(); await page.getByRole('button',{name:/How much is due/}).click();
  await page.getByText(/owes|settled|No pending/i).last().waitFor({timeout:10000});
  await page.getByRole('button',{name:'Close voice'}).click();
});

await check('invoice void action works from the UI', async()=>{
  const list=await (await ctx.request.get('http://localhost:8080/v1/invoices')).json();
  const target=list.invoices.find(i=>i.status==='unpaid'&&i.id!==audit.invoice.id);
  if(!target){note('invoice void UI','No unpaid invoice available to test the Void button.');return;}
  await page.goto(WEB+`/invoices/${target.id}`); await page.waitForTimeout(700);
  page.once('dialog',d=>d.accept());
  await page.getByRole('button',{name:'Void',exact:true}).click();
  await page.getByText('VOID',{exact:true}).first().waitFor({timeout:10000});
  const after=await (await ctx.request.get('http://localhost:8080/v1/invoices/'+target.id)).json();
  assert.equal(after.status,'void');
});

await check('stock table, filters, search, item record and stock voice', async()=>{
  await page.goto(WEB+'/stock'); await page.waitForTimeout(600);
  await page.getByPlaceholder('Search item…').fill('Gehu'); await page.waitForTimeout(250);
  await page.getByRole('link',{name:'Gehu'}).first().click(); await page.waitForURL(/\/stock\/[a-f0-9]+/,{timeout:8000});
  await page.getByText('Movement history',{exact:true}).waitFor({timeout:8000});
  await page.getByRole('button',{name:'Open voice'}).click(); await page.getByRole('button',{name:/Add 10 kg/}).click();
  await page.getByText('Review · stock add').waitFor({timeout:10000});
  await page.getByRole('button',{name:'No',exact:true}).click();
  await page.getByText('Review · stock add').waitFor({state:'hidden',timeout:5000});
  await page.getByRole('button',{name:'Close voice'}).click();
});

await check('payments search, mode filter and row link', async()=>{
  await page.goto(WEB+'/payments'); await page.waitForTimeout(600);
  await page.getByPlaceholder('Search customer…').fill('Anita'); await page.waitForTimeout(300);
  const rows=await page.locator('tbody tr').count(); assert.ok(rows>0,'search rows');
  await page.getByLabel('Payment mode').selectOption({index:1}); await page.waitForTimeout(250);
  await page.getByLabel('Payment mode').selectOption('all');
  await page.getByRole('link',{name:/Anita Devi/}).first().click(); await page.waitForURL(/\/customers\/[a-f0-9]+/,{timeout:8000});
});

await check('analytics ranges and charts', async()=>{
  await page.goto(WEB+'/analytics'); await page.waitForTimeout(700);
  for(const label of ['7 days','90 days','12 months','30 days']){await page.getByRole('button',{name:label,exact:true}).click();await page.waitForTimeout(350);}
  assert.ok((await page.getByText('Business analytics').count())===1,'heading');
});

await check('activity filters', async()=>{
  await page.goto(WEB+'/activity'); await page.waitForTimeout(600);
  for(const f of ['Bills','Payments','Customers','Stock','Notes','All']){await page.getByRole('button',{name:f,exact:true}).click();await page.waitForTimeout(200);}
  assert.ok(await page.getByText('Full timeline').first().isVisible(),'timeline');
});

await check('reports CSV downloads', async()=>{
  await page.goto(WEB+'/reports'); await page.waitForTimeout(600);
  for(const [button,file] of [['Customers CSV','/tmp/audit-customers.csv'],['Stock CSV','/tmp/audit-items.csv'],['Bills CSV','/tmp/audit-invoices.csv']]){
    const [dl]=await Promise.all([page.waitForEvent('download',{timeout:30000}),page.getByRole('button',{name:button,exact:true}).click()]);
    await dl.saveAs(file); const b=fs.readFileSync(file); assert.ok(b.subarray(0,3).equals(Buffer.from([0xef,0xbb,0xbf])),`${button} BOM`); assert.ok(b.length>50,`${button} empty`);
  }
});

await check('settings save and persist', async()=>{
  await page.goto(WEB+'/settings'); await page.waitForTimeout(700);
  await page.getByLabel('Phone').fill('9876509999');
  await page.getByLabel('Spoken prompts').selectOption('browser');
  await page.getByRole('button',{name:'Save settings'}).click();
  await page.getByText('Settings saved.').waitFor({timeout:10000});
  const me=await (await ctx.request.get('http://localhost:8080/v1/me')).json();
  assert.equal(me.business.phone,'9876509999','phone persisted'); assert.equal(me.business.tts_provider,'browser','tts persisted');
  await page.getByLabel('Phone').fill('9876501234'); await page.getByLabel('Spoken prompts').selectOption('off');
  await page.getByRole('button',{name:'Save settings'}).click(); await page.getByText('Settings saved.').waitFor({timeout:10000});
});

await check('voice overlay navigation', async()=>{
  await page.goto(WEB+'/app'); await page.waitForTimeout(500);
  await page.getByRole('button',{name:'Open voice'}).click(); await page.getByRole('button',{name:'Open payments'}).click();
  await page.waitForURL('**/payments',{timeout:8000});
});

await check('notifications and profile controls navigate', async()=>{
  await page.goto(WEB+'/app'); await page.waitForTimeout(500);
  await page.getByRole('button',{name:'Notifications'}).click();
  await page.waitForURL('**/activity',{timeout:8000});
  await page.goto(WEB+'/app'); await page.waitForTimeout(300);
  await page.getByRole('link',{name:'Profile and settings'}).click();
  await page.waitForURL('**/settings',{timeout:8000});
});

await check('mobile routes have no horizontal overflow', async()=>{
  const mctx=await browser.newContext({viewport:{width:390,height:844},isMobile:true,hasTouch:true});
  const [mcName,mcValue]=audit.main.cookie.split(';')[0].split('=');
  await mctx.addCookies([{name:mcName,value:mcValue,domain:'localhost',path:'/'}]);
  const mp=await mctx.newPage();
  for(const path of ['/app','/customers',`/customers/${audit.customer.id}`,'/invoices',`/invoices/${audit.paidInvoice.id}`,'/stock',`/stock/${audit.item.id}`,'/payments','/analytics','/activity','/reports','/settings','/voice']){
    await mp.goto(WEB+path,{waitUntil:'domcontentloaded'}); await mp.waitForTimeout(500);
    const overflow=await mp.evaluate(()=>document.documentElement.scrollWidth-window.innerWidth);
    assert.ok(overflow<=1,`${path} overflows ${overflow}`);
  }
  await mp.goto(WEB+'/app'); await mp.waitForTimeout(500); await mp.getByRole('button',{name:'Open menu'}).first().click(); await mp.waitForTimeout(300);
  const x=await mp.locator('aside').evaluate(el=>el.getBoundingClientRect().x); assert.ok(x>=0,'drawer did not open');
  await mp.getByRole('button',{name:'Close menu'}).click();
  await mp.getByRole('link',{name:'Customers',exact:true}).last().click(); await mp.waitForURL('**/customers',{timeout:8000});
  await mctx.close();
});

await check('demo controls work in the UI', async()=>{
  const dctx=await browser.newContext({viewport:{width:1200,height:900}});
  const [dcName,dcValue]=audit.demo.cookie.split(';')[0].split('=');
  await dctx.addCookies([{name:dcName,value:dcValue,domain:'localhost',path:'/'}]);
  const dp=await dctx.newPage(); await dp.goto(WEB+'/reports'); await dp.waitForTimeout(600);
  await dp.getByRole('button',{name:'Add demo data'}).click(); await dp.getByText(/Demo data added/).waitFor({timeout:20000});
  await dp.once('dialog',d=>d.accept()); await dp.getByRole('button',{name:'Remove demo'}).click();
  await dp.getByText('Demo data removed.').waitFor({timeout:20000});
  const items=await (await dctx.request.get('http://localhost:8080/v1/items')).json(); assert.equal(items.items.length,0);
  await dctx.close();
});

fs.writeFileSync('/tmp/vf_ui_results.json',JSON.stringify({results,findings,routeReports,consoleErrors,networkFailures},null,2));
const failed=results.filter(r=>!r.ok);
console.log(`\n==== ${results.length-failed.length}/${results.length} UI checks passed, ${findings.length} findings ====`);
for(const f of findings) console.log('FINDING',f.name,'::',f.detail);
if(failed.length){for(const f of failed) console.log('FAILED',f.name,'::',f.error); }
await browser.close();
if(failed.length) process.exit(1);
