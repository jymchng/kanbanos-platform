// Ten everyday tasks in one browser session, against a real server and a
// throwaway database: DATABASE_URL=postgres://... npm run smoke
import { existsSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import puppeteer from "puppeteer-core";
import { startStack } from "./stack.mjs";

// The demo tenant that the migrations seed.
const WORKSPACE = "/workspaces/b0000000-0000-4000-8000-000000000001";
const BOARD = `${WORKSPACE}/boards/e0000000-0000-4000-8000-000000000001`;
const ALICE = "a1000000-0000-4000-8000-000000000001";
const PIXEL = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==";
const TIMEOUT_MS = 15_000;

function browserPath() {
  const known = ["/usr/bin/chromium", "/usr/bin/chromium-browser", "/usr/bin/google-chrome"];
  const found = process.env.CHROME_PATH ?? known.find((file) => existsSync(file));
  if (!found) throw new Error("No Chromium found. Set CHROME_PATH to the browser's executable.");
  return found;
}

const run = Date.now().toString(36);
const title = `Smoke ${run}`;
const other = `Second ${run}`;
const files = mkdtempSync(path.join(tmpdir(), "kanbanos-smoke-files-"));
const image = path.join(files, "smoke.png");
writeFileSync(image, Buffer.from(PIXEL, "base64"));

const startedAt = Date.now();
let stack;
let browser;
let failed = 0;
try {
  stack = await startStack();
  console.log(`built and started in ${Date.now() - startedAt} ms`);
  // Only the app itself is opened, so the sandbox, which containers lack, is not needed.
  browser = await puppeteer.launch({ executablePath: browserPath(), headless: true, args: ["--no-sandbox"] });
  const page = await browser.newPage();
  await page.setViewport({ width: 1366, height: 850 });
  page.setDefaultTimeout(TIMEOUT_MS);

  const problems = [];
  page.on("pageerror", (error) => problems.push(`page error: ${error.message}`));
  page.on("response", (response) => {
    if (response.status() >= 500) problems.push(`${response.status()} ${new URL(response.url()).pathname}`);
  });

  const open = (route) => page.goto(stack.url + route, { waitUntil: "domcontentloaded" });
  const see = (text, selector = "body") =>
    page.waitForFunction(
      (wanted, scope) =>
        [...document.querySelectorAll(scope)].some((node) => node.innerText?.toLowerCase().includes(wanted)),
      {},
      text.toLowerCase(),
      selector,
    );
  // Compared without case: some labels are upper-cased by the style sheet.
  const click = async (selector, text) => {
    const handle = await page.waitForFunction(
      (scope, wanted) =>
        [...document.querySelectorAll(scope)].find(
          (node) => (node.getAttribute("aria-label") ?? node.textContent).trim().toLowerCase() === wanted && !node.disabled,
        ),
      {},
      selector,
      text.toLowerCase(),
    );
    await handle.asElement().click();
  };
  const cardMenu = async (item) => {
    await page.locator(`[data-card-id][aria-label*="${title}"] button[aria-label^="Card menu"]`).click();
    await click("[role=menuitem]", item);
  };
  const createCard = async (name) => {
    await click("button", "New Task");
    const field = await page.waitForFunction(() =>
      [...document.querySelectorAll("[role=dialog] input")].find((input) => /title/i.test(input.labels?.[0]?.textContent ?? "")),
    );
    await field.asElement().type(name);
    await page.keyboard.press("Enter");
  };

  // A colleague's change: nobody is notified of what they do themselves.
  const assignToAliceAsBob = async (name) => {
    const call = async (method, route, token, body) => {
      const answer = await fetch(`${stack.url}/api/v1${route}`, {
        method,
        headers: { "Content-Type": "application/json", ...(token && { Authorization: `Bearer ${token}` }) },
        body: body && JSON.stringify(body),
      });
      if (!answer.ok) throw new Error(`${method} ${route}: ${answer.status}`);
      return (await answer.json()).data;
    };
    const { token } = await call("POST", "/auth/login", null, { tenant_slug: "acme", username: "bob", password: "password123" });
    const found = await call("GET", `/tasks?workspace_id=${WORKSPACE.split("/")[2]}&find=${encodeURIComponent(name)}`, token);
    const card = (found.items ?? found)[0];
    await call("PUT", `/tasks/${card.id}`, token, { assignee_ids: [ALICE], expected_version: card.version });
  };

  let number = 0;
  const task = async (name, steps) => {
    number += 1;
    const from = Date.now();
    try {
      await steps();
      console.log(`ok   ${number} ${name} (${Date.now() - from} ms)`);
    } catch (error) {
      failed += 1;
      const picture = path.join(tmpdir(), `kanbanos-smoke-${number}.png`);
      await page.screenshot({ path: picture }).catch(() => undefined);
      console.log(`FAIL ${number} ${name}: ${error.message}\n     ${picture}`);
    }
  };

  await open("/login");
  await page.waitForSelector("input[type=password]");
  const inputs = await page.$$("form input");
  for (const [index, value] of ["acme", "alice", "password123"].entries()) await inputs[index].type(value);
  await page.keyboard.press("Enter");
  await see("Engineering Kanban");
  await page.evaluate((id) => localStorage.setItem(`kanbanos_tour_done:${id}`, "1"), ALICE);
  await open(BOARD);

  await task("accept a card in triage", async () => {
    await createCard(other);
    await see("waits in triage");
    await open(`${WORKSPACE}/triage`);
    const accept = await page.waitForFunction((name) => {
      const row = [...document.querySelectorAll("li")].find((item) => item.innerText.includes(name));
      return row && [...row.querySelectorAll("button")].find((button) => button.textContent.trim() === "Accept");
    }, {}, other);
    await accept.asElement().click();
    await see("accepted.");
  });
  await task("create a card and put it on the board", async () => {
    await open(BOARD);
    await createCard(title);
    await click("button", "Put on board");
    await page.waitForSelector(`[data-card-id][aria-label*="${title}"]`);
  });
  await task("find it with Ctrl K and open it", async () => {
    await page.keyboard.down("Control");
    await page.keyboard.press("k");
    await page.keyboard.up("Control");
    await page.locator("[role=combobox]").fill(title);
    await see(title, "[role=option]");
    await page.keyboard.press("Enter");
    await see(title, "[role=dialog]");
  });
  await task("comment on it", async () => {
    await click("[role=tab]", "Comments");
    await page.locator("[role=dialog] textarea").fill("A smoke comment");
    await click("[role=dialog] button", "Comment");
    await see("A smoke comment", "[role=dialog] p, [role=dialog] li");
  });
  await task("attach an image", async () => {
    await click("[role=tab]", "Details");
    const input = await page.waitForSelector("[role=dialog] input[type=file]");
    await input.uploadFile(image);
    await see("smoke.png", "[role=dialog]");
  });
  await task("link another card", async () => {
    await page.locator("[aria-label='Search tasks to link']").fill(other);
    const found = await page.waitForFunction(
      (name) => [...document.querySelectorAll("[role=dialog] button")].find((button) => button.textContent.includes(name)),
      {},
      other,
    );
    await found.asElement().click();
    await page.waitForSelector("[aria-label^='Remove dependency']");
  });
  await task("move it", async () => {
    await click("[role=dialog] button", "Ready");
    await page.waitForFunction(
      () => ![...document.querySelectorAll("[role=dialog] button")].some((button) => button.textContent.trim() === "Ready"),
    );
  });
  await task("assign it from the card menu", async () => {
    await open(BOARD);
    await cardMenu("Assign…");
    await page.locator("::-p-aria([name='Bob Builder'][role='button'])").click();
    await see("Assignees updated");
  });
  await task("filter the board", async () => {
    await open(BOARD);
    await page.locator("input[placeholder='Search cards...']").fill(title);
    await page.waitForFunction(() => document.querySelectorAll("[data-card-id]").length === 1);
    // On a phone the open filter panel must leave the first card in sight.
    await page.setViewport({ width: 390, height: 844 });
    await page.locator("button::-p-text(Filters)").click();
    await page.waitForSelector("#board-filter-panel");
    await page.waitForFunction(() => document.querySelector("[data-card-id]")?.getBoundingClientRect().top < innerHeight - 100);
    await page.setViewport({ width: 1366, height: 850 });
  });
  await task("receive a notification", async () => {
    await open(WORKSPACE);
    const bell = "button[aria-label^='Notifications']";
    const unread = () => page.$eval(bell, (button) => Number(/\d+/.exec(button.getAttribute("aria-label"))?.[0] ?? 0));
    await see("Engineering Kanban", "main");
    const before = await unread();
    await assignToAliceAsBob(title);
    await page.waitForFunction(
      (selector, count) => Number(/\d+/.exec(document.querySelector(selector).getAttribute("aria-label"))?.[0] ?? 0) > count,
      {},
      bell,
      before,
    );
    await page.locator(bell).click();
    await see(`${title} was assigned to you`, "[role=dialog]");
  });

  for (const problem of problems) console.log(`FAIL ${problem}`);
  failed += problems.length;
} catch (error) {
  failed += 1;
  console.error(`FAIL ${error.message}`);
} finally {
  await browser?.close();
  stack?.stop();
  rmSync(files, { recursive: true, force: true });
}
console.log(`${failed ? `${failed} failed` : "all passed"} in ${Math.round((Date.now() - startedAt) / 1000)} s`);
process.exitCode = failed ? 1 : 0;
