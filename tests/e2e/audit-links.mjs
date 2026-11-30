import { chromium } from 'playwright';
import fs from 'node:fs';
const audit=JSON.parse(fs.readFileSync('/tmp/vf_audit.json','utf8'));
const [name,value]=audit.main.cookie.split(';')[0].split('=');
const browser=await chromium.launch({channel:'chrome'});
const ctx=await browser.newContext({viewport:{width:1280,height:900}}); await ctx.addCookies([{name,value,domain:'localhost',path:'/'}]);
const page=await ctx.newPage();
const routes=['/','/login','/signup','/app','/customers',`/customers/${audit.customer.id}`,'/invoices',`/invoices/${audit.paidInvoice.id}`,'/stock',`/stock/${audit.item.id}`,'/payments','/analytics','/reports','/activity','/settings','/voice'];
const hrefs=new Set();
for(const path of routes){await page.goto('http://localhost:3000'+path,{waitUntil:'domcontentloaded'});await page.waitForTimeout(400);const links=await page.locator('a[href]').evaluateAll(as=>as.map(a=>a.getAttribute('href')));for(const h of links) if(h?.startsWith('/')&&!h.startsWith('/#')) hrefs.add(h);}
const list=[...hrefs].sort(); const failures=[]; const t0=Date.now();
for(const h of list){try{const r=await page.goto('http://localhost:3000'+h,{waitUntil:'domcontentloaded',timeout:15000});await page.waitForTimeout(80);const text=(await page.locator('body').innerText()).slice(0,500);if(!r||r.status()>=400||text.includes('This page could not be found')||text.includes('Application error')) failures.push({href:h,status:r?.status(),text:text.slice(0,80)});}catch(e){failures.push({href:h,error:e.message.split('\n')[0]});}}
console.log('checked',list.length,'unique internal links in',Date.now()-t0,'ms; failures',failures.length);if(failures.length) console.log(JSON.stringify(failures,null,2)); else console.log('ALL INTERNAL LINKS OK');
await browser.close();
