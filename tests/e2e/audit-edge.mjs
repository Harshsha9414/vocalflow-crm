import { chromium } from 'playwright';
import assert from 'node:assert/strict';
import fs from 'node:fs';
const a=JSON.parse(fs.readFileSync('/tmp/vf_audit.json','utf8'));
const [n,v]=a.main.cookie.split(';')[0].split('=');
const API='http://localhost:8080', WEB='http://localhost:3000';
const browser=await chromium.launch({channel:'chrome'});
const ctx=await browser.newContext({viewport:{width:1300,height:900}}); await ctx.addCookies([{name:n,value:v,domain:'localhost',path:'/'}]);
const page=await ctx.newPage();
// unknown route
let r=await page.goto(WEB+'/does-not-exist-'+Date.now(),{waitUntil:'domcontentloaded'}); assert.equal(r.status(),404,'404 status'); await page.getByText(/could not be found|404/i).first().waitFor({timeout:5000}); console.log('404 page ok');
// palette create actions
await page.goto(WEB+'/app'); await page.waitForTimeout(500);
await page.getByRole('button',{name:'New',exact:true}).click(); await page.getByLabel('Command palette search').fill('New customer'); await page.keyboard.press('Enter'); await page.waitForURL('**/voice',{timeout:10000}); console.log('palette create -> voice ok');
// reports -> analytics
await page.goto(WEB+'/reports'); await page.waitForTimeout(500); await page.getByRole('link',{name:/Open analytics/}).click(); await page.waitForURL('**/analytics',{timeout:10000}); console.log('reports -> analytics ok');
// language switch and back
await page.goto(WEB+'/settings'); await page.waitForTimeout(600);
await page.getByLabel('App language').selectOption('hi'); await page.getByRole('button',{name:'Save settings'}).click(); await page.getByText('Settings saved.').waitFor({timeout:10000});
await page.goto(WEB+'/app'); await page.getByText('डैशबोर्ड',{exact:true}).first().waitFor({timeout:10000}); console.log('Hindi UI ok');
await page.goto(WEB+'/settings'); await page.waitForTimeout(500); await page.getByLabel('App language').selectOption('en'); await page.getByRole('button',{name:'Save settings'}).click(); await page.getByText('Settings saved.').waitFor({timeout:10000});
await page.goto(WEB+'/app'); await page.getByText('Quick actions',{exact:true}).waitFor({timeout:10000}); console.log('English UI restored');
// mobile bottom nav all items
const mctx=await browser.newContext({viewport:{width:390,height:844},isMobile:true,hasTouch:true}); await mctx.addCookies([{name:n,value:v,domain:'localhost',path:'/'}]);
const mp=await mctx.newPage(); await mp.goto(WEB+'/app'); await mp.waitForTimeout(500);
for(const [label,path] of [['Customers','/customers'],['Bills','/invoices'],['Stock','/stock'],['Home','/app']]){await mp.getByRole('link',{name:label,exact:true}).last().click(); await mp.waitForURL('**'+path,{timeout:8000});}
console.log('mobile bottom nav ok');
// no unlabeled inputs on main forms
for(const path of ['/login','/signup','/settings']){await page.goto(WEB+path);await page.waitForTimeout(400);const bad=await page.locator('input,select,textarea').evaluateAll(els=>els.filter(el=>!(el.labels&&el.labels.length)&&!el.getAttribute('aria-label')&&!el.getAttribute('placeholder')).length);assert.equal(bad,0,`${path} unlabeled fields ${bad}`);}
console.log('form labels ok');
console.log('EDGE PASS');
await browser.close();
