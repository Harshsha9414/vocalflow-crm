import { chromium } from "playwright";
import assert from "node:assert/strict";

const API = process.env.API_BASE ?? "http://localhost:8080";
const WEB = process.env.WEB_BASE ?? "http://localhost:3000";
const uniq = (p) => `${p}+${Date.now()}${Math.floor(Math.random() * 1000)}@vocalflow.test`;

const browser = await chromium.launch({ channel: "chrome" });

async function uiSignup(page, name) {
  await page.goto(`${WEB}/signup`);
  await page.getByLabel(/Your name/).fill(name);
  await page.getByLabel(/Email/).fill(uniq("onb"));
  await page.getByLabel(/Password/).fill("password123");
  await page.getByRole("checkbox").check();
  await page.getByRole("button", { name: "Create account" }).click();
}

// 1. Skip every card. This is the "get me to the dashboard" path.
{
  const ctx = await browser.newContext();
  const page = await ctx.newPage();
  await uiSignup(page, "Skip Owner");
  await page.getByRole("button", { name: /English/ }).first().waitFor({ timeout: 20000 });

  await page.getByRole("button", { name: "Skip this step" }).click();
  await page.getByRole("heading", { name: "What is your business called?" }).waitFor({ timeout: 20000 });
  await page.getByRole("button", { name: "Skip this step" }).click();
  await page.getByRole("heading", { name: "What does your business sell?" }).waitFor({ timeout: 20000 });
  await page.getByRole("button", { name: "Skip this step" }).click();
  await page.getByRole("heading", { name: "What is your UPI ID?" }).waitFor({ timeout: 20000 });
  await page.getByRole("button", { name: "Skip UPI for now" }).click();

  await page.waitForURL("**/app", { timeout: 20000 });
  await page.getByText("Quick actions").first().waitFor({ timeout: 20000 });
  await page.getByText("Skip Owner's Shop").first().waitFor({ timeout: 20000 });
  console.log("PASS skip-all -> dashboard");
  await ctx.close();
}

// 2. Typed card path, and assert the page never calls speech synthesis.
{
  const ctx = await browser.newContext();
  const page = await ctx.newPage();
  await page.addInitScript(() => {
    window.__spoke = 0;
    try {
      const synth = window.speechSynthesis;
      if (synth) {
        const orig = synth.speak.bind(synth);
        synth.speak = (...args) => {
          window.__spoke += 1;
          return orig(...args);
        };
      }
    } catch {
      /* optional */
    }
  });
  await uiSignup(page, "Typed Owner");
  await page.getByRole("button", { name: /English/ }).first().click();

  await page.getByRole("heading", { name: "What is your business called?" }).waitFor({ timeout: 20000 });
  await page.getByRole("button", { name: "Type answer" }).click();
  await page.getByLabel("Business name").fill("Sharma Hardware");
  await page.getByRole("button", { name: "Save and continue" }).click();

  await page.getByRole("heading", { name: "What does your business sell?" }).waitFor({ timeout: 20000 });
  await page.getByRole("button", { name: "Type answer" }).click();
  await page.getByLabel("Industry").selectOption("hardware");
  await page.getByRole("button", { name: "Save and continue" }).click();

  await page.getByRole("heading", { name: "What is your UPI ID?" }).waitFor({ timeout: 20000 });
  await page.getByRole("button", { name: "Type answer" }).click();
  await page.getByLabel("UPI ID").fill("sharma at okaxis");
  await page.getByRole("button", { name: "Save and continue" }).click();

  await page.waitForURL("**/app", { timeout: 20000 });
  await page.getByText("Sharma Hardware").first().waitFor({ timeout: 20000 });
  await page.getByText("Quick actions").first().waitFor({ timeout: 20000 });
  assert.equal(await page.evaluate(() => window.__spoke ?? 0), 0, "onboarding must not speak");
  console.log("PASS typed card -> dashboard, zero speech calls");
  await ctx.close();
}

// 3. Real LLM extraction through the new endpoint, then a server-side skip.
{
  const ctx = await browser.newContext();
  const email = uniq("llm");
  const signup = await ctx.request.post(`${API}/v1/auth/signup`, {
    data: {
      email,
      password: "password123",
      name: "LLM Owner",
      consent_accepted: true,
      consent_version: "2026-11-29",
    },
  });
  assert.equal(signup.status(), 201, `signup ${signup.status()}`);

  const lang = await ctx.request.patch(`${API}/v1/me/business`, {
    data: { ui_language: "en", voice_language: "en" },
  });
  assert.ok(lang.ok(), `language ${lang.status()}`);

  const interp = await ctx.request.post(`${API}/v1/onboarding/interpret`, {
    data: {
      step: "company_name",
      transcript: "mera dukaan ka naam Sharma Hardware hai",
      language: "hinglish",
    },
  });
  const body = await interp.json();
  assert.equal(interp.status(), 200, `interpret ${interp.status()} ${JSON.stringify(body)}`);
  console.log("interpret:", JSON.stringify(body));
  assert.equal(body.valid, true, "parse did not produce a valid name");
  assert.match(body.value, /Sharma\s+Hardware/i, `unexpected name ${body.value}`);

  const skip = await ctx.request.post(`${API}/v1/onboarding/skip`, {
    data: { step: "company_name" },
  });
  assert.ok(skip.ok(), `skip ${skip.status()} ${await skip.text()}`);
  const me = await skip.json();
  assert.equal(me.onboarding.step, "industry");
  assert.equal(me.business.name, "LLM Owner's Shop");
  console.log("PASS LLM interpret + server skip");
  await ctx.close();
}

await browser.close();
console.log("ALL ONBOARDING CHECKS PASSED");
