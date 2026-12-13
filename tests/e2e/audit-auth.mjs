import { chromium } from "playwright";
import assert from "node:assert/strict";

const WEB = process.env.WEB_BASE ?? "http://localhost:3000";
const browser = await chromium.launch({ channel: "chrome" });
const ctx = await browser.newContext({ viewport: { width: 1100, height: 900 } });
const page = await ctx.newPage();

// The silent onboarding flow must never call speech synthesis.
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

const email = `authui${Date.now()}@vocalflow.test`;

// signup
await page.goto(`${WEB}/signup`);
await page.getByLabel(/Your name/).fill("Auth UI Owner");
await page.getByLabel(/Email/).fill(email);
await page.getByLabel(/Password/).fill("password123");
await page.getByRole("checkbox").check();
await page.getByRole("button", { name: "Create account" }).click();

// language gate (tap, no TTS)
await page.getByRole("button", { name: /English/ }).first().waitFor({ timeout: 20000 });
await page.getByRole("button", { name: /English/ }).first().click();

// company name by typing
await page.getByRole("heading", { name: "What is your business called?" }).waitFor({ timeout: 20000 });
await page.getByRole("button", { name: "Type answer" }).click();
await page.getByLabel("Business name").fill("Sharma Hardware");
await page.getByRole("button", { name: "Save and continue" }).click();

// industry
await page.getByRole("heading", { name: "What does your business sell?" }).waitFor({ timeout: 20000 });
await page.getByRole("button", { name: "Type answer" }).click();
await page.getByLabel("Industry").selectOption("hardware");
await page.getByRole("button", { name: "Save and continue" }).click();

// UPI
await page.getByRole("heading", { name: "What is your UPI ID?" }).waitFor({ timeout: 20000 });
await page.getByRole("button", { name: "Type answer" }).click();
await page.getByLabel("UPI ID").fill("sharma@okaxis");
await page.getByRole("button", { name: "Save and continue" }).click();

await page.waitForURL("**/app", { timeout: 20000 });
await page.getByText("Sharma Hardware").first().waitFor({ timeout: 20000 });
await page.getByText("Quick actions").first().waitFor({ timeout: 20000 });
assert.equal(await page.evaluate(() => window.__spoke ?? 0), 0, "onboarding must not speak");
console.log("signup -> silent card onboarding ok");

// sign out
await page.getByRole("button", { name: "Sign out" }).click();
await page.waitForURL(`${WEB}/`, { timeout: 10000 });
await page.goto(`${WEB}/app`);
await page.waitForTimeout(600);
assert.ok(page.url().includes("/login"), `app not guarded after signout: ${page.url()}`);
console.log("sign out + guard ok");

// login wrong + correct
await page.getByLabel("Email").fill(email);
await page.getByLabel("Password").fill("wrong-password");
await page.getByRole("button", { name: "Sign in", exact: true }).click();
await page.getByText(/Email or password is incorrect/).waitFor({ timeout: 10000 });
console.log("wrong password error ok");

await page.getByLabel("Password").fill("password123");
await page.getByRole("button", { name: "Sign in", exact: true }).click();
await page.waitForURL("**/app", { timeout: 15000 });
await page.getByText("Quick actions").waitFor({ timeout: 15000 });
console.log("login UI ok");
console.log("AUTH/ONBOARDING PASS", email);
await browser.close();
