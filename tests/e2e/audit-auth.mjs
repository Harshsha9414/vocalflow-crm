import { chromium } from 'playwright';
import assert from 'node:assert/strict';
const WEB='http://localhost:3000';
const browser=await chromium.launch({channel:'chrome'});
const ctx=await browser.newContext({permissions:['microphone'],viewport:{width:1100,height:900}});
const page=await ctx.newPage();
let current='/tmp/onb_en.wav';
await page.addInitScript(() => {
  const orig=navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
  window.__fakeMicStream=null;
  navigator.mediaDevices.getUserMedia=async (c)=>{
    if(!c||!c.audio) return orig(c);
    if(window.__fakeMicStream) return window.__fakeMicStream;
    const ac=new AudioContext(); await ac.resume();
    const res=await fetch('/e2e-speech.wav');
    const buf=await ac.decodeAudioData(await res.arrayBuffer());
    const src=ac.createBufferSource(); src.buffer=buf; src.loop=true;
    const dest=ac.createMediaStreamDestination(); src.connect(dest); src.start();
    window.__fakeMicStream=dest.stream; return dest.stream;
  };
});
await page.route('**/e2e-speech.wav', route=>route.fulfill({path:current,contentType:'audio/wav'}));
const email=`authui${Date.now()}@vocalflow.test`;
// signup
await page.goto(WEB+'/signup');
await page.getByLabel(/Your name/).fill('Auth UI Owner');
await page.getByLabel(/Email/).fill(email);
await page.getByLabel(/Password/).fill('password123');
await page.getByRole('checkbox').check();
await page.getByRole('button',{name:'Create account'}).click();
await page.getByRole('heading',{name:'Which language should I use?'}).waitFor({timeout:20000});
assert.equal(await page.locator('input').count(),0,'onboarding has text input');
console.log('signup -> voice onboarding ok');
async function answer(file, expected, nextHeading){
  current=file;
  await page.goto(WEB+'/onboarding');
  await page.getByRole('button',{name:/Tap and answer/}).waitFor({timeout:15000});
  await page.getByRole('button',{name:/Tap and answer/}).click();
  await page.getByText('I heard').waitFor({timeout:30000});
  await page.getByText(expected,{exact:true}).first().waitFor({timeout:30000});
  await page.getByRole('button',{name:/Yes, that's right/}).click();
  if(nextHeading) await page.getByRole('heading',{name:nextHeading}).waitFor({timeout:30000});
  console.log('voice onboarding:',expected);
}
await answer('/tmp/onb_en.wav','English','What is your business called?');
await answer('/tmp/onb_name.wav','Sharma Hardware','What does your business sell?');
await answer('/tmp/onb_ind.wav','Hardware','What is your UPI ID?');
await answer('/tmp/onb_upi.wav',/sharma@ok/i,null);
await page.getByText('Sharma Hardware').first().waitFor({timeout:20000});
console.log('voice onboarding complete');
// sign out
await page.getByRole('button',{name:'Sign out'}).click();
await page.waitForURL(WEB+'/',{timeout:10000});
await page.goto(WEB+'/app'); await page.waitForTimeout(600);
assert.ok(page.url().includes('/login'),'app not guarded after signout: '+page.url());
console.log('sign out + guard ok');
// login wrong + correct
await page.getByLabel('Email').fill(email); await page.getByLabel('Password').fill('wrong-password'); await page.getByRole('button',{name:'Sign in',exact:true}).click();
await page.getByText(/Email or password is incorrect/).waitFor({timeout:10000});
console.log('wrong password error ok');
await page.getByLabel('Password').fill('password123'); await page.getByRole('button',{name:'Sign in',exact:true}).click();
await page.waitForURL('**/app',{timeout:15000});
await page.getByText('Quick actions').waitFor({timeout:15000});
console.log('login UI ok');
console.log('AUTH/ONBOARDING PASS',email);
await browser.close();
