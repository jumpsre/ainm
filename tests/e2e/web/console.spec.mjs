// The console in a real browser, against the real API, database and 3x-ui
// panel: an admin signs in for the first time, sets up the resources, gives
// a user an IP, reclaims it and confirms the upstream was disabled; then
// registers the 3x-ui panel, gives a user a credential synchronised from it,
// reclaims it, and after ops disable the client in 3x-ui sees the
// synchronisation release the IP. Nothing is mocked.
import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { newPassword } from "../lib/accounts.mjs";
import { freshCode } from "../lib/totp.mjs";
import { addClient, addInbound, addSharedInbound, legacy, recorded, setClientEnabled, xui } from "../lib/xui.mjs";

const state = JSON.parse(readFileSync(process.env.E2E_STATE, "utf8"));
const NUMBER = { light: 1, dark: 2, phone: 3 };

/** With E2E_SCREENSHOTS set, saves what the page shows there as <layout>-<name>.png (docs/plan/M3f-plan.md 4.6). */
async function shoot(page, layout, name) {
  const dir = process.env.E2E_SCREENSHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: join(dir, `${layout}-${name}.png`) });
}

/**
 * What the page is still doing, in the browser: lists that are loading, their progress bar (which stays a
 * moment after the load and dims the rows, docs/plan/M3n-plan.md 2.2), and animations and transitions that
 * will end but have not. Ones that repeat for ever, like the placeholder rows' pulse, never end and don't count.
 */
function unsettled() {
  const name = (el) => (el ? `${el.tagName.toLowerCase()}${el.id ? `#${el.id}` : ""}${typeof el.className === "string" && el.className ? `.${el.className.trim().split(/\s+/).join(".")}` : ""}` : "?");
  const waiting = [];
  for (const el of document.querySelectorAll('[aria-busy="true"]')) waiting.push(`busy: ${name(el)}`);
  for (const el of document.querySelectorAll('[data-testid="list-progress"]')) waiting.push(`progress bar in: ${name(el.parentElement)}`);
  for (const animation of document.getAnimations()) {
    if (animation.playState !== "running" && !animation.pending) continue;
    if (animation.effect?.getComputedTiming().endTime === Infinity) continue;
    waiting.push(`${animation.transitionProperty ? `transition of ${animation.transitionProperty}` : `animation ${animation.animationName ?? animation.id}`} on: ${name(animation.effect?.target)}`);
  }
  return waiting;
}

/** Fails on accessibility problems that axe rates serious or critical, in the page once it has come to rest. */
async function scan(page, where) {
  await expect.poll(() => page.evaluate(unsettled), { message: `${where}: the page did not come to rest for the accessibility scan; still waiting for`, timeout: 10_000 }).toEqual([]);
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]).analyze();
  const grave = results.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(grave.map((v) => `${where}: ${v.id} (${v.impact}) — ${v.help}: ${v.nodes.map((n) => n.target.join(" ")).slice(0, 3).join(" | ")}`)).toEqual([]);
}

test("first sign-in, resources, allocation, reclaim and release, by hand and through 3x-ui", async ({ page }, info) => {
  const layout = info.project.name;
  const account = state.browser[layout];
  const n = NUMBER[layout];
  const names = { node: `web-node-${layout}`, credential: `web-cred-${layout}`, user: `web-user-${layout}`, ips: [`192.0.2.${n}1`, `192.0.2.${n}2`] };
  const api = async (path) => {
    const res = await page.request.get(`/admin/v1${path}`);
    expect(res.status(), path).toBe(200);
    return res.json();
  };
  const phone = layout === "phone";
  // Moves through the console the way a person does: the side navigation, or the menu drawer on a phone.
  const open = async (name, heading = name) => {
    if (phone) {
      await page.getByRole("button", { name: "Menu" }).click();
      await page.getByRole("dialog").getByRole("link", { name, exact: true }).click();
    } else {
      await page.getByRole("navigation", { name: "Main navigation" }).getByRole("link", { name, exact: true }).click();
    }
    await expect(page.getByRole("heading", { name: heading, level: 1 })).toBeVisible();
  };
  const dialog = (name) => page.getByRole("dialog", { name });
  // A drawer against its side of the screen, once it has slid in: the details of a record on the right,
  // 480px wide or the whole width of a phone; the phone's menu on the left (docs/plan/M3m-plan.md 2).
  const against = async (drawer, side) => {
    const width = page.viewportSize().width;
    await expect.poll(async () => {
      const box = await drawer.boundingBox();
      return side === "left" ? Math.round(box.x) : Math.round(width - box.x - box.width);
    }, { message: `the drawer is against the ${side} edge` }).toBe(0);
    if (side === "right") expect(Math.round((await drawer.boundingBox()).width), "the details drawer's width").toBe(phone ? width : 480);
  };
  // A record's action (10-ui-ux 4.2.1, 4.5): a button in the row or card, or else in its More menu.
  // On a phone, a table row shows no action of its own, only its Actions menu; a card (M3i) shows
  // its actions as a wide row does.
  const act = async (name, subject) => {
    const seen = (l) => l.filter({ visible: true });
    const shown = page.getByRole("button", { name, exact: true });
    const more = page.getByRole("button", { name: `More actions: ${subject}`, exact: true });
    const actions = page.getByRole("button", { name: `Actions: ${subject}`, exact: true });
    await expect(seen(shown).or(seen(more)).or(seen(actions)).first()).toBeVisible();
    if (phone && (await seen(actions).count()) > 0) await expect(seen(shown)).toHaveCount(0);
    else if ((await seen(shown).count()) > 0) return seen(shown).first().click();
    await ((await seen(more).count()) > 0 ? seen(more) : seen(actions)).first().click();
    await page.getByRole("menuitem", { name, exact: true }).click();
  };
  // A drop-down filter: in the filter bar, or on a phone in the Filters panel, applied with Show results (10-ui-ux 4.2.2).
  const setFilter = async (label, value) => {
    if (!phone) return page.getByLabel(label, { exact: true }).selectOption(value);
    // A filter a phone shows on the page (the audit log's time, M3k) is picked there.
    const onPage = page.locator("main").getByLabel(label, { exact: true });
    if ((await onPage.count()) > 0 && (await onPage.first().isVisible())) return onPage.first().selectOption(value);
    await page.getByRole("button", { name: /^Filters/ }).click();
    const sheet = dialog("Filters");
    // In the panel a filter is a drop-down, or a group of choices (M3k).
    const group = sheet.getByRole("group", { name: label, exact: true });
    if ((await group.count()) > 0) await group.locator(`label:has(input[value="${value}"])`).click();
    else await sheet.getByLabel(label, { exact: true }).selectOption(value);
    await sheet.getByRole("button", { name: "Show results" }).click();
    await expect(sheet).toBeHidden();
  };
  // On a phone a card list has no table and the page does not scroll sideways (10-ui-ux 4.5, M3i).
  const cardsFit = async (where) => {
    await expect(page.getByRole("table"), `${where}: no table on a phone`).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), `${where}: no sideways scrolling`).toBe(true);
    // Each card or row lies within the width of the screen.
    const outside = await page.locator("main article, main ul[aria-label] > li").evaluateAll((all) => all.filter((e) => { const b = e.getBoundingClientRect(); return b.left < 0 || b.right > window.innerWidth; }).length);
    expect(outside, `${where}: every card within the screen`).toBe(0);
    await expect(page.locator("main article, main ul[aria-label] > li").first(), `${where}: a card in view`).toBeInViewport();
  };
  // A record of a page that is a card list on a phone (IP pool, IP allocations, devices): its card there, its row elsewhere.
  const record = (text) => page.getByRole(phone ? "article" : "row").filter({ hasText: text });
  // The same view in Chinese as well, for the report (docs/plan/M3h-plan.md 3), only when screenshots are kept.
  // `again` puts back what a reload closes, such as an open menu.
  const shootBoth = async (name, again) => {
    await shoot(page, layout, name);
    if (!process.env.E2E_SCREENSHOTS) return;
    for (const lang of ["zh", "en"]) {
      await page.evaluate((l) => localStorage.setItem("anm.lang", l), lang);
      await page.reload();
      await page.locator("h1").first().waitFor();
      await page.waitForLoadState("networkidle");
      if (lang === "zh") {
        if (again) await again();
        await shoot(page, layout, `${name}-zh`);
        if (again) await page.keyboard.press("Escape");
      }
    }
  };
  // On a phone every table fits the screen: no column is pushed out of sight (10-ui-ux 4.5, M3h).
  const tablesFit = async (where) => {
    for (const box of await page.locator('[role="region"]:has(table)').all()) {
      const { scroll, client } = await box.evaluate((e) => ({ scroll: e.scrollWidth, client: e.clientWidth }));
      expect(scroll, `${where}: the table needs no sideways scrolling`).toBeLessThanOrEqual(client);
    }
  };
  // The list a page leads back to: the breadcrumb on a wide screen, the arrow by the title on a phone.
  const back = async (label, list) => {
    if (phone) await page.getByRole("link", { name: label }).click();
    else await where.getByRole("link", { name: list }).click();
    await expect(page.getByRole("heading", { name: list, level: 1 })).toBeVisible();
  };

  // The page's top bar on a phone: one line, 56px, the page's name on one line too (10-ui-ux 4.1.1).
  const oneLineHeader = async (whole) => {
    const bar = await page.locator("header").boundingBox();
    expect(Math.round(bar.height), "the top bar is 56px high").toBe(56);
    const current = page.getByRole("navigation", { name: "Where you are" }).locator('[aria-current="page"]');
    const { height, lineHeight, fits } = await current.evaluate((e) => ({ height: e.getBoundingClientRect().height, lineHeight: parseFloat(getComputedStyle(e).lineHeight), fits: e.scrollWidth <= e.clientWidth }));
    expect(height, "the page's name takes one line").toBeLessThanOrEqual(lineHeight * 1.5);
    if (whole) expect(fits, "a short page name is not cut off").toBe(true);
  };

  // ---- First sign-in: one-time password, new password, authenticator, recovery codes.
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  // Users of the desktop client are told where they sign in.
  await expect(page.getByText("This sign-in is for administrators. Users sign in from the desktop client.")).toBeVisible();
  await scan(page, "sign-in");
  await page.getByLabel("Username").fill(account.username);
  await page.getByLabel("Password").fill(account.initialPassword);
  await page.getByRole("button", { name: "Continue" }).click();

  await expect(page.getByRole("heading", { name: "Set a new password" })).toBeVisible();
  await scan(page, "new password");
  const password = newPassword(account.username);
  await page.getByLabel("New password", { exact: true }).fill(password);
  await page.getByLabel("Repeat the new password").fill(password);
  await page.getByRole("button", { name: "Continue" }).click();

  await expect(page.getByRole("heading", { name: "Set up two-factor sign-in" })).toBeVisible();
  const secret = (await page.getByTestId("totp-secret").textContent()).trim();
  expect(secret).toMatch(/^[A-Z2-7]{16,}$/);
  await scan(page, "two-factor setup");
  await page.getByLabel("6-digit code").fill(await freshCode(secret));
  await page.getByRole("button", { name: "Verify" }).click();

  await expect(page.getByRole("heading", { name: "Save your recovery codes" })).toBeVisible();
  await expect(page.locator("code")).toHaveCount(8);
  await scan(page, "recovery codes");
  await page.getByRole("button", { name: "I have saved them" }).click();

  // ---- The console, in the layout and theme of this run.
  await expect(page.getByRole("heading", { name: "Operations console", level: 1 })).toBeVisible();
  await expect(page.getByRole("region", { name: "Overview" })).toBeVisible();
  const background = await page.evaluate(() => {
    const [r, g, b] = getComputedStyle(document.body).backgroundColor.match(/[\d.]+/g).map(Number);
    return (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255;
  });
  if (layout === "dark") expect(background, "a dark page in the dark theme").toBeLessThan(0.25);
  else expect(background, "a light page in the light theme").toBeGreaterThan(0.75);
  if (phone) {
    // No sideways scrolling at the width of a phone, and the navigation is behind the menu button.
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    await expect(page.getByRole("navigation", { name: "Main navigation" })).toBeHidden();
  }
  await scan(page, "dashboard");

  // ---- The frame (10-ui-ux 4.1.1): where the admin is, and the account menu.
  const where = page.getByRole("navigation", { name: "Where you are" });
  await expect(where.getByText("Operations console")).toHaveAttribute("aria-current", "page");
  // The group too, except on a phone, where the page's name alone is shown (10-ui-ux 4.1.1).
  if (phone) await expect(where.getByText("Overview")).toBeHidden();
  else await expect(where.getByText("Overview")).toBeVisible();
  const accountMenu = async () => {
    // On a phone the account menu is at the foot of the drawer.
    if (phone) await page.getByRole("button", { name: "Menu" }).click();
    const frame = phone ? page.getByRole("dialog", { name: "AI Network Manager" }) : page.locator("aside");
    const account = frame.getByTestId("current-admin").locator("xpath=ancestor::button[1]");
    // In view without scrolling, in the drawer too: the list scrolls, the account menu stays at the foot.
    await expect(account).toBeInViewport({ ratio: 1 });
    await account.click();
    await expect(page.getByRole("menu")).toBeVisible();
    // As wide as the account card above it.
    const [card, menu] = [await account.boundingBox(), await page.getByRole("menu").boundingBox()];
    expect(Math.abs(card.width - menu.width), "the account menu is as wide as the card").toBeLessThanOrEqual(1);
  };
  await shoot(page, layout, "console");
  if (phone) await oneLineHeader(false);
  else {
    // The whole navigation fits a 1440×900 screen: its last item and the account menu are in view.
    await expect(page.getByRole("navigation", { name: "Main navigation" }).getByRole("link", { name: "System settings" })).toBeInViewport({ ratio: 1 });
  }
  if (phone) {
    await page.getByRole("button", { name: "Menu" }).click();
    const drawer = page.getByRole("dialog");
    await expect(drawer.getByRole("navigation", { name: "Main navigation" }).getByRole("link", { name: "Operations console" })).toHaveAttribute("aria-current", "page");
    await against(drawer, "left");
    await shoot(page, layout, "drawer");
    await scan(page, "navigation drawer");
    await page.keyboard.press("Escape");
    await expect(drawer).toBeHidden();
  } else {
    await expect(page.getByRole("navigation", { name: "Main navigation" }).getByRole("link", { name: "Operations console" })).toHaveAttribute("aria-current", "page");
  }
  await accountMenu();
  await expect(page.getByRole("menuitem", { name: "My account" })).toBeVisible();
  await shoot(page, layout, "account-menu");
  await scan(page, "account menu");
  await page.keyboard.press("Escape");
  await expect(page.getByRole("menu")).toBeHidden();
  if (phone) await page.keyboard.press("Escape");
  await page.getByRole("button", { name: /^Theme: / }).click();
  await expect(page.getByRole("menuitemradio")).toHaveCount(3);
  await scan(page, "theme menu");
  await page.keyboard.press("Escape");

  // ---- A node, and a credential on it.
  await open("Nodes");
  await page.getByRole("button", { name: "Add node" }).first().click();
  let form = dialog("Add node");
  await form.getByLabel("Name", { exact: true }).fill(names.node);
  await form.getByLabel("Protocol").selectOption("shadowsocks");
  await form.getByLabel("Server address").fill("node.example.test");
  await form.getByLabel("Port").fill("8388");
  // Shadowsocks has an encryption method and none of the TLS settings.
  await expect(form.getByLabel("Transport security")).toHaveCount(0);
  await expect(form.getByRole("button", { name: "Save" })).toBeDisabled();
  await form.getByLabel("Encryption method").selectOption("aes-256-gcm");
  await scan(page, "node form");
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form).toBeHidden();
  await expect(page.getByRole("table", { name: "Nodes" }).getByText(names.node)).toBeVisible();

  await open("Credentials");
  await page.getByRole("button", { name: "Add credential" }).first().click();
  form = dialog("Add credential");
  await form.getByLabel("Node").selectOption({ label: names.node });
  await form.getByLabel("Label").fill(names.credential);
  await form.getByLabel("Secret").fill(`pw-${layout}-${Date.now()}`);
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form).toBeHidden();
  const credentialRow = page.getByRole("row").filter({ hasText: names.credential });
  await expect(credentialRow).toBeVisible();
  // The secret is not on the page. Its column is left out on a phone; on a wide screen the mask and
  // its button are on one line.
  if (!phone) {
    await expect(credentialRow.getByLabel("Hidden")).toBeVisible();
    const [mask, eye] = [await credentialRow.getByLabel("Hidden").boundingBox(), await credentialRow.getByRole("button", { name: "Show secret" }).boundingBox()];
    expect(Math.abs(mask.y + mask.height / 2 - (eye.y + eye.height / 2)), "the mask and its button are on one line").toBeLessThanOrEqual(4);
  }
  await expect(page.getByText(`pw-${layout}-`)).toHaveCount(0);
  await scan(page, "credentials");

  // ---- Import two IPs: the pre-check first, nothing stored until the confirmation.
  await open("IP pool");
  await page.getByRole("link", { name: "Import many" }).click();
  await expect(page.getByRole("heading", { name: "Import IP resources" })).toBeVisible();
  // A file, chosen with the console's own button (the browser's control is hidden), is checked the same way.
  await expect(page.getByRole("button", { name: "Choose a CSV file" })).toBeVisible();
  await page.getByLabel("Or upload a CSV file").setInputFiles({ name: `pool-${layout}.csv`, mimeType: "text/csv", buffer: Buffer.from(`192.0.2.${n}7,File ${layout} A,US\n192.0.2.${n}8,File ${layout} B,US\n`) });
  await expect(page.getByText(`pool-${layout}.csv`)).toBeVisible();
  await page.getByRole("button", { name: "Check" }).click();
  await expect(page.getByRole("status")).toContainText("Rows that can be imported: 2; rows that cannot: 0");
  await expect(page.getByRole("table", { name: "Pre-check report" }).getByRole("row")).toHaveCount(3);
  if (phone) await tablesFit("import pre-check");
  await page.getByRole("button", { name: "Back to edit" }).click();
  await page.getByLabel("Paste the rows").fill(`${names.ips[0]},Web ${layout} A,US\n${names.ips[1]},Web ${layout} B,US\nnot-an-address`);
  await page.getByLabel("Link every row to a node").selectOption({ label: names.node });
  await page.getByRole("button", { name: "Check" }).click();
  await expect(page.getByRole("status")).toContainText("Rows that can be imported: 2; rows that cannot: 1");
  await expect(page.getByRole("table", { name: "Pre-check report" }).getByRole("row")).toHaveCount(4);
  expect((await api(`/ips?q=192.0.2.${n}`)).items, "the pre-check stored nothing").toEqual([]);
  await scan(page, "import pre-check");
  await page.getByRole("button", { name: "Import the rows (2)" }).click();
  await expect(page.getByRole("status")).toContainText("Rows imported: 2; not imported: 1");
  expect((await api(`/ips?q=192.0.2.${n}`)).items.map((i) => i.address).sort()).toEqual(names.ips);
  await back("Back to the IP pool", "IP pool");

  // The first one is marked available, as after a check of the line.
  const ip = names.ips[0];
  await page.getByLabel("Search").fill(ip);
  await act(`Change status of ${ip}`, ip);
  form = dialog(`Change the status of ${ip}`);
  await form.getByLabel("New status").selectOption("available");
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form).toBeHidden();
  await expect(record(ip).getByText("Available")).toBeVisible();
  // An edit from the row's actions: on a phone through its Actions menu.
  await act(`Edit ${ip}`, ip);
  form = dialog("Edit IP");
  await form.getByLabel("City").fill(`City ${layout}`);
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form).toBeHidden();
  expect((await api(`/ips?q=${ip}`)).items[0].city).toBe(`City ${layout}`);
  await scan(page, "IP pool");
  if (phone) await oneLineHeader(true);
  // Every row of the pool: the actions on one line, and a row's menu whole on the screen, the last row's too.
  await page.getByLabel("Search").fill("");
  const pool = phone ? page.getByRole("list", { name: "IP pool" }) : page.getByRole("table", { name: "IP pool" });
  const poolItems = pool.getByRole(phone ? "article" : "row");
  await expect(poolItems.filter({ hasText: names.ips[1] })).toBeVisible();
  // On a phone the pool is cards, not a table (10-ui-ux 4.5, M3i).
  if (phone) await expect(page.getByRole("table")).toHaveCount(0);
  if (!phone) {
    for (const r of await poolItems.all()) {
      const tops = await r.getByRole("button").evaluateAll((all) => [...new Set(all.filter((b) => b.offsetParent).map((b) => Math.round(b.getBoundingClientRect().top)))]);
      expect(tops.length, "the actions of a row are on one line").toBeLessThanOrEqual(1);
    }
  }
  await poolItems.last().getByRole("button", { name: /^More actions: / }).click();
  await expect(page.getByRole("menu")).toBeInViewport({ ratio: 1 });
  await shoot(page, layout, "ips-row-menu");
  await scan(page, "a row's actions menu");
  await page.keyboard.press("Escape");
  await expect(page.getByRole("menu")).toBeHidden();

  // ---- A user, whose initial password is shown once.
  await open("Users");
  await page.getByRole("button", { name: "Create user" }).first().click();
  form = dialog("Create user");
  await form.getByLabel("Username").fill(names.user);
  await scan(page, "user form");
  await form.getByRole("button", { name: "Save" }).click();
  const shown = await page.getByTestId("one-time-secret").textContent();
  expect(shown.length).toBeGreaterThanOrEqual(10);
  await page.getByRole("button", { name: "I have saved it" }).click();
  await expect(page.getByText(shown)).toHaveCount(0);
  await expect(page.getByRole("link", { name: names.user })).toBeVisible();
  await scan(page, "users");
  // Filtered, then a user opened: "back" finds the list filtered as it was (M3n).
  await page.getByRole("searchbox", { name: "Search" }).fill(names.user);
  await expect(page).toHaveURL(new RegExp(`/users\\?q=${names.user}$`));
  await page.getByRole("link", { name: names.user }).click();
  await expect(page.getByRole("heading", { name: names.user, level: 1 })).toBeVisible();
  await page.goBack();
  await expect(page).toHaveURL(new RegExp(`/users\\?q=${names.user}$`));
  await expect(page.getByRole("searchbox", { name: "Search" })).toHaveValue(names.user);
  await page.getByRole("link", { name: names.user }).click();
  await expect(page.getByRole("heading", { name: names.user, level: 1 })).toBeVisible();
  // The breadcrumb ends with the user, under a link to the list (on a phone, the user alone).
  await expect(where.locator('[aria-current="page"]')).toHaveText(names.user);
  if (!phone) await expect(where.getByRole("link", { name: "Users" })).toHaveAttribute("href", "/users");
  await shoot(page, layout, "user-breadcrumb");
  await scan(page, "user detail");
  // The header shows Edit; the hard-to-undo actions are in More, in the danger color (10-ui-ux 4.3).
  const header = page.getByRole("heading", { name: names.user, level: 1 }).locator("..");
  await expect(header.getByRole("button")).toHaveCount(2);
  await expect(header.getByRole("button", { name: "Edit", exact: true })).toBeVisible();
  // Found by its kind rather than its name, so it opens in either language.
  const more = async () => {
    await header.locator('button[aria-haspopup="menu"]').click();
    await expect(page.getByRole("menu")).toBeVisible();
  };
  await expect(header.getByRole("button", { name: `More actions: ${names.user}` })).toBeVisible();
  await more();
  await expect(page.getByRole("menuitem")).toHaveText(["Reset password", "Sign out everywhere", "Disable user"]);
  await expect(page.getByRole("menu")).toBeInViewport({ ratio: 1 });
  await scan(page, "user detail, More");
  await shootBoth("user-more", more);
  await page.keyboard.press("Escape");
  await expect(page.getByRole("menu")).toBeHidden();

  // ---- Allocate the IP to the user through the wizard.
  await open("IP allocations");
  await page.getByRole("button", { name: "Allocate an IP" }).first().click();
  const wizard = dialog("Allocate an IP");
  await wizard.getByLabel("Find a user").fill(names.user);
  await wizard.getByRole("radio", { name: new RegExp(`^${names.user}`) }).check();
  await wizard.getByRole("button", { name: "Continue" }).click();
  await wizard.getByLabel("Find an available IP").fill(ip);
  await wizard.getByRole("radio", { name: new RegExp(ip.replaceAll(".", "\\.")) }).check();
  await wizard.getByRole("radio", { name: names.credential }).check();
  await scan(page, "allocation wizard");
  await wizard.getByRole("button", { name: "Continue" }).click();
  await wizard.getByRole("switch", { name: "Make this the user's default IP" }).check();
  await wizard.getByRole("button", { name: "Continue" }).click();
  await expect(wizard).toContainText(ip);
  await wizard.getByRole("button", { name: "Allocate" }).click();
  await expect(page.getByText(`${ip} is allocated to ${names.user}.`)).toBeVisible();
  const row = record(ip);
  await expect(row.getByText("In effect")).toBeVisible();
  expect((await api(`/ips?q=${ip}`)).items[0].status).toBe("allocated");

  // ---- Reclaim: the allocation waits for the upstream, and the IP is still held.
  await act(`Reclaim ${ip}`, ip);
  const reclaim = dialog(`Reclaim ${ip} from ${names.user}?`);
  await expect(reclaim.getByRole("button", { name: "Reclaim" })).toBeDisabled();
  await reclaim.getByLabel("Reason (kept in the audit log)").fill(`browser run ${layout}`);
  await reclaim.getByRole("button", { name: "Reclaim" }).click();
  const after = dialog("Reclaimed. One step is left");
  await expect(after).toContainText(`The credential was removed from the configuration of ${names.user}.`);
  await expect(after).toContainText(`Now disable credential ${names.credential} on node ${names.node} on the proxy server.`);
  await expect(after).toContainText(`${ip} stays held and cannot be allocated again.`);
  await scan(page, "after reclaim");
  await after.getByRole("button", { name: "Done" }).click();
  await expect(row.getByText("Waiting for upstream")).toBeVisible();
  await expect(page.getByRole("status").filter({ hasText: "waiting for the credential to be disabled upstream" })).toContainText("Only then is the IP released.");
  // Its one action is a button on one line of a row's height; on a phone, a button of the card, in view.
  if (phone) await expect(row.getByRole("button", { name: `Confirm disabled: ${ip}` })).toBeInViewport({ ratio: 1 });
  else {
    const confirmButton = await row.getByRole("button", { name: `Confirm disabled: ${ip}` }).boundingBox();
    expect(confirmButton.height, "the button is on one line").toBeLessThanOrEqual(33);
    const rowTops = await row.getByRole("button").evaluateAll((all) => [...new Set(all.filter((b) => b.offsetParent).map((b) => Math.round(b.getBoundingClientRect().top)))]);
    expect(rowTops.length, "the row's buttons are on one line").toBeLessThanOrEqual(1);
  }
  if (phone) await cardsFit("IP allocations");
  // The console calls it out too, and leads to the allocations that wait.
  await open("Operations console");
  const calledOut = page.getByRole("status").filter({ hasText: "waiting for the credential to be disabled upstream" });
  await expect(calledOut).toContainText("Only then is the IP released.");
  await scan(page, "console with a notice");
  await shootBoth("console-notice");
  await page.getByRole("status").filter({ hasText: "waiting for the credential to be disabled upstream" }).getByRole("link", { name: "Show these allocations" }).click();
  await expect(page.getByRole("heading", { name: "IP allocations", level: 1 })).toBeVisible();
  await expect(page).toHaveURL(/\/allocations\?status=revoking$/);
  if (phone) await expect(page.getByRole("button", { name: "Filters (1)" })).toBeVisible();
  else await expect(page.getByLabel("Status", { exact: true })).toHaveValue("revoking");
  await expect(row.getByText("Waiting for upstream")).toBeVisible();
  await shootBoth("allocations-waiting");
  // Back to all of them: the address follows the filter.
  await setFilter("Status", "");
  await expect(page).toHaveURL(/\/allocations$/);
  let held = (await api(`/ips?q=${ip}`)).items[0];
  expect(held.status, "the IP is not released by reclaiming alone").toBe("allocated");
  expect((await api(`/allocations?ip_id=${held.id}`)).items.map((a) => a.status)).toEqual(["revoking"]);

  // ---- An admin confirms the credential was disabled upstream: only now is the IP free.
  await act(`Confirm disabled: ${ip}`, ip);
  const confirm = dialog(`Is credential ${names.credential} disabled on node ${names.node}?`);
  await expect(confirm).toContainText("recorded in the audit log under your name");
  await confirm.getByRole("button", { name: "Yes, it is disabled" }).click();
  await expect(page.getByText(`${ip} is available again.`)).toBeVisible();
  await expect(row.getByText("Reclaimed")).toBeVisible();
  held = (await api(`/ips?q=${ip}`)).items[0];
  expect(held.status, "the IP is released after the confirmation").toBe("available");
  const allocation = (await api(`/allocations?ip_id=${held.id}`)).items[0];
  expect([allocation.status, allocation.upstream_disabled_confirmed_by]).toEqual(["revoked", account.username]);
  await scan(page, "allocations");

  // The audit log has the reclaim, with the reason that was typed.
  await open("Audit log");
  // Actions are picked by their names (M3i): the reclaim, done today.
  await setFilter("Action", "allocation.revoke");
  await setFilter("Time", "today");
  const reclaimed = phone
    ? page.getByRole("list", { name: "Audit log" }).getByRole("button", { name: /^Details:\s?Reclaim an IP/ }).first()
    : page.getByRole("table", { name: "Audit log" }).getByRole("row").filter({ hasText: "allocation.revoke" }).first();
  await expect(reclaimed).toBeVisible();
  await expect(reclaimed).toContainText("Reclaim an IP");
  // Who did it is a column of its own from the md width up; on a phone it is in the details the row opens.
  if (!phone) await expect(reclaimed.getByText(account.username)).toBeVisible();
  else {
    await reclaimed.click();
    await expect(dialog("Details")).toContainText(account.username);
    await page.keyboard.press("Escape");
    await expect(dialog("Details")).toBeHidden();
  }
  await scan(page, "audit log, filtered");
  await page.getByRole("button", { name: "Clear filters" }).first().click();
  // Everything again: the drop-downs back at all, and entries of other actions listed.
  if (!phone) {
    await expect(page.getByLabel("Action", { exact: true })).toHaveValue("");
    await expect(page.getByLabel("Time", { exact: true })).toHaveValue("");
    await expect(page.getByRole("table", { name: "Audit log" }).getByRole("row").filter({ hasText: "allocation.create" }).first()).toBeVisible();
  } else {
    await expect(page.getByRole("button", { name: "Filters", exact: true })).toBeVisible();
  }
  if (phone) {
    await cardsFit("audit log");
    // Failed requests only, picked in the Filters panel (M3i).
    // The panel's button, found by its kind so it opens in either language for the screenshots.
    const openFilters = () => page.locator('main button[aria-haspopup="dialog"]').click();
    await openFilters();
    await scan(page, "filters panel");
    await shootBoth("audit-filters-panel", openFilters);
    // Taking screenshots reloads the page, which closes the panel; without them it is still open.
    if (!(await dialog("Filters").isVisible())) await openFilters();
    // Today, from the time's choices, and the failed ones, from the result's segments (M3k).
    await dialog("Filters").getByRole("group", { name: "Time" }).getByText("Today", { exact: true }).click();
    await dialog("Filters").getByRole("group", { name: "Result" }).getByText("Failed", { exact: true }).click();
    await dialog("Filters").getByRole("button", { name: "Show results" }).click();
    await expect(dialog("Filters")).toBeHidden();
    await expect(page.locator("main").getByLabel("Time", { exact: true })).toHaveValue("today");
    await expect(page.getByRole("button", { name: "Remove the filter Result: Failed" })).toBeVisible();
    const rows = page.getByRole("list", { name: "Audit log" }).getByRole("listitem");
    await expect(rows.first()).toBeVisible();
    for (const r of await rows.all()) await expect(r).toContainText("Failed");
    await page.getByRole("button", { name: "Clear filters" }).first().click();
  } else {
    // At 1440 wide the search box, every filter and the clear button sit on one line (M3k).
    const tops = [];
    for (const control of [page.getByRole("searchbox", { name: "Object or request ID" }),...["Time", "Action", "Kind of object", "Who", "Result"].map((l) => page.getByLabel(l, { exact: true }))]) tops.push(Math.round((await control.boundingBox()).y));
    // Within a few pixels (a select sits inside its bordered box, the search box is the box), far less than a second line.
    expect(Math.max(...tops) - Math.min(...tops), `the audit filters on one line: ${tops}`).toBeLessThanOrEqual(4);
    await shootBoth("audit-filter-bar");

    // ---- The bar does not move (M3n): each control keeps its place and width whatever is picked, in either language.
    const controls = () => page.locator('main input[type="search"], main select').evaluateAll((all) => all.map((e) => { const b = e.parentElement.getBoundingClientRect(); return [Math.round(b.x), Math.round(b.y), Math.round(b.width)]; }));
    const before = await controls();
    const action = page.getByLabel("Action", { exact: true });
    const longest = await action.locator("option").evaluateAll((os) => os.reduce((a, o) => (o.textContent.length > a.textContent.length ? o : a)).value);
    await action.selectOption(longest);
    await page.getByLabel("Result", { exact: true }).selectOption("failure");
    await expect(page.getByRole("button", { name: "Clear filters" }).first()).toBeVisible();
    expect(await controls(), "the controls stay where they were").toEqual(before);
    await expect(action, "the whole name on hover").toHaveAttribute("title", /.+/);
    await page.getByRole("button", { name: "Clear filters" }).first().click();
    for (const lang of ["zh", "en"]) {
      await page.evaluate((l) => localStorage.setItem("anm.lang", l), lang);
      await page.reload();
      await page.locator("main select").first().waitFor();
      const boxes = await controls();
      console.log(`[m3n] ${layout} ${lang} audit filter boxes at ${page.viewportSize().width}px (x, y, width): ${JSON.stringify(boxes)}`);
      // What each box needs, measured in the page's own fonts: the label and "All" as it opens, the label and its longest
      // option picked (semibold); and how many options do not fit and end in an ellipsis (docs/plan/M3n-plan.md 2.3).
      const natural = await page.locator("main select").evaluateAll((all) =>
        all.map((select) => {
          const box = select.parentElement;
          const label = box.querySelector("label");
          const pen = document.createElement("canvas").getContext("2d");
          const style = (el, weight) => { const s = getComputedStyle(el); return `${weight ?? s.fontWeight} ${s.fontSize} ${s.fontFamily}`; };
          pen.font = style(label);
          const labelWidth = pen.measureText(label.textContent).width;
          const s = getComputedStyle(box);
          const frame = parseFloat(s.paddingLeft) + parseFloat(s.paddingRight) + parseFloat(s.columnGap || "0") + parseFloat(s.borderLeftWidth) + parseFloat(s.borderRightWidth);
          const need = (text, weight) => { pen.font = style(select, weight); return Math.ceil(labelWidth + pen.measureText(text).width + frame); };
          const options = [...select.options].map((o) => o.textContent);
          const width = box.getBoundingClientRect().width;
          return { label: label.textContent, width: Math.round(width), all: need(options[0], 400), longest: Math.max(...options.slice(1).map((o) => need(o, 600))), cut: options.slice(1).filter((o) => need(o, 600) > width).length, of: options.length - 1 };
        }),
      );
      console.log(`[m3n] ${layout} ${lang} audit filter widths needed (px): ${JSON.stringify(natural)}`);
      for (const n of natural) expect(n.all, `"${n.label}" fits unfiltered in ${n.width}px (${lang})`).toBeLessThanOrEqual(n.width);
      const ys = boxes.map((b) => b[1]);
      expect(Math.max(...ys) - Math.min(...ys), `the audit filters on one line in ${lang}`).toBeLessThanOrEqual(4);
      await expect(page.locator('main button[aria-haspopup="dialog"][aria-expanded]'), `no More filters at 1440 in ${lang}`).toHaveCount(0);
    }

    // A custom time range: set in its panel, applied from there (M3n 2.4).
    await page.getByLabel("Time", { exact: true }).selectOption("custom");
    const custom = dialog("Custom time range");
    await expect(custom.getByLabel("From")).toBeFocused();
    await custom.getByLabel("From").fill("2026-01-01T00:00");
    await custom.getByLabel("Until").fill("2020-01-01T00:00");
    await custom.getByRole("button", { name: "Apply" }).click();
    await expect(custom).toContainText("The end is before the start.");
    await custom.getByLabel("Until").fill("2099-01-01T00:00");
    await scan(page, "custom time range");
    await shoot(page, layout, "audit-custom-range");
    await custom.getByRole("button", { name: "Apply" }).click();
    await expect(custom).toBeHidden();
    await expect(page.getByLabel("Time", { exact: true })).toHaveValue("custom");
    await expect(page.getByLabel("Time", { exact: true }).locator("option:checked")).toHaveText("2026-01-01 00:00 – 2099-01-01 00:00");
    await expect(page).toHaveURL(/range=custom&from=.+&to=.+/);
    await expect(page.locator("main table tbody tr").first()).toBeVisible();

    // Narrower, the last filters not in force go into More filters; the time range in force stays.
    const size = page.viewportSize();
    await page.setViewportSize({ width: 1024, height: size.height });
    const more = page.getByRole("button", { name: /^More filters \(\d\)$/ });
    await expect(more).toBeVisible();
    await expect(page.getByLabel("Time", { exact: true })).toBeVisible();
    await more.click();
    await expect(dialog("More filters")).toBeVisible();
    await scan(page, "more filters");
    await shoot(page, layout, "audit-more-filters");
    await page.keyboard.press("Escape");
    await expect(dialog("More filters")).toBeHidden();
    await expect(more).toBeFocused();
    await page.setViewportSize(size);
    await page.getByRole("button", { name: "Clear filters" }).first().click();
    await expect(page).toHaveURL(/\/audit$/);
  }
  await scan(page, "audit log");

  // ---- An object's ID or a request's in the one search (M3l): the reclaimed allocation, then the request that reclaimed it.
  const reclaimEntry = (await api(`/audit-logs?action=allocation.revoke&resource_id=${allocation.id}`)).items[0];
  const ofAllocation = (await api(`/audit-logs?object_or_request_id=${allocation.id}`)).items;
  const ofRequest = (await api(`/audit-logs?object_or_request_id=${reclaimEntry.request_id}`)).items;
  expect(ofAllocation.length).toBeGreaterThan(1);
  expect(ofRequest.length).toBeGreaterThan(0);
  expect(ofRequest.every((e) => e.request_id === reclaimEntry.request_id)).toBe(true);
  // Found by their kind, not their name, so they are found in either language for the screenshots.
  const auditRows = () => page.locator(phone ? "main ul[aria-label] > li" : "main table tbody tr");
  // Typed on a wide screen; on a phone in the Filters panel, which says a malformed ID is wrong as it is typed.
  const searchFor = async (id, malformedFirst) => {
    if (!phone) return page.locator('main input[type="search"]').fill(id);
    await page.locator('main button[aria-haspopup="dialog"]').click();
    const field = page.getByRole("dialog").locator('input:not([type="radio"])').first();
    if (malformedFirst) {
      await field.fill("0193a000-zz");
      await expect(field).toHaveAttribute("aria-invalid", "true");
      return;
    }
    await field.fill(id);
    await page.getByRole("dialog").getByRole("button").filter({ hasText: /Show results|查看结果/ }).click();
  };
  if (phone) {
    await searchFor("", true);
    await expect(dialog("Filters")).toContainText("An ID looks like 0193a000-0000-7000-8000-000000000001.");
    await scan(page, "filters panel, malformed ID");
    await shootBoth("audit-id-panel", () => searchFor("", true));
    if (!(await dialog("Filters").isVisible())) await page.locator('main button[aria-haspopup="dialog"]').click();
    await dialog("Filters").getByLabel("Object or request ID").fill(allocation.id);
    await expect(dialog("Filters")).not.toContainText("An ID looks like");
    await dialog("Filters").getByRole("button", { name: "Show results" }).click();
    await expect(dialog("Filters")).toBeHidden();
  } else await searchFor(allocation.id);
  // The allocation's entries, its creation and its reclaim among them, and no others.
  await expect(auditRows()).toHaveCount(ofAllocation.length);
  await (phone ? page.getByRole("button", { name: /^Details:\s?Reclaim an IP/ }) : page.getByRole("button", { name: "Details of Reclaim an IP" })).first().click();
  await expect(dialog("Details")).toContainText(reclaimEntry.request_id);
  await against(dialog("Details"), "right");
  await scan(page, "audit details");
  await shoot(page, layout, "audit-details");
  await dialog("Details").getByRole("button", { name: "Show every entry of this request" }).click();
  await expect(dialog("Details")).toBeHidden();
  await expect(auditRows()).toHaveCount(ofRequest.length);
  if (phone) await expect(page.getByRole("button", { name: `Remove the filter Object or request ID: ${reclaimEntry.request_id.slice(0, 8)}` })).toBeVisible();
  else await expect(page.getByRole("searchbox", { name: "Object or request ID" })).toHaveValue(reclaimEntry.request_id);
  await scan(page, "audit log, one request");
  // Shot only once the list is the request's: the search applies after a short pause.
  await shootBoth("audit-request", async () => {
    await searchFor(reclaimEntry.request_id);
    await expect(auditRows()).toHaveCount(ofRequest.length);
  });
  // The screenshots reload the page, which drops the search; without them it is still in force.
  if (await page.getByRole("button", { name: "Clear filters" }).first().isVisible()) await page.getByRole("button", { name: "Clear filters" }).first().click();

  // ---- Filters kept in the address (M3n): a reload and "back" keep them, the menu starts afresh.
  if (phone) {
    await page.locator('main button[aria-haspopup="dialog"]').click();
    await dialog("Filters").getByRole("group", { name: "Result" }).getByText("Success", { exact: true }).click();
    await dialog("Filters").getByLabel("Who", { exact: true }).selectOption({ label: account.username });
    await dialog("Filters").getByRole("button", { name: "Show results" }).click();
    await expect(dialog("Filters")).toBeHidden();
  } else {
    await page.getByLabel("Result", { exact: true }).selectOption("success");
    await page.getByLabel("Who", { exact: true }).selectOption({ label: account.username });
  }
  await expect(page).toHaveURL(/\/audit\?actor=[0-9a-f-]{36}&result=success$/);
  const filteredAt = page.url();
  const stillFiltered = async (where) => {
    await expect(page, where).toHaveURL(filteredAt);
    if (phone) {
      await expect(page.getByRole("button", { name: "Remove the filter Result: Success" }), where).toBeVisible();
      await expect(page.getByRole("button", { name: `Remove the filter Who: ${account.username}` }), where).toBeVisible();
    } else {
      await expect(page.getByLabel("Result", { exact: true }), where).toHaveValue("success");
      await expect(page.getByLabel("Who", { exact: true }).locator("option:checked"), where).toHaveText(account.username);
    }
    await expect(auditRows().first(), where).toBeVisible();
  };
  await page.reload();
  await stillFiltered("after a reload");
  await open("IP pool");
  await page.goBack();
  await stillFiltered("after going back");
  await scan(page, "audit log, filters from the address");
  await open("Audit log");
  await expect(page).toHaveURL(/\/audit$/);
  if (!phone) await expect(page.getByLabel("Result", { exact: true })).toHaveValue("");
  else await expect(page.getByRole("button", { name: "Filters", exact: true })).toBeVisible();

  // Typed one key at a time, an ID is not called wrong before typing pauses, and the list is never asked for without it.
  if (!phone) {
    const asked = [];
    const record = (request) => {
      if (request.url().includes("/admin/v1/audit-logs?")) asked.push(new URL(request.url()).searchParams);
    };
    page.on("request", record);
    const box = page.getByRole("searchbox", { name: "Object or request ID" });
    await box.pressSequentially(reclaimEntry.request_id.slice(0, 20), { delay: 40 });
    await expect(page.getByText("An ID looks like")).toHaveCount(0);
    await box.pressSequentially(reclaimEntry.request_id.slice(20), { delay: 40 });
    await expect(auditRows()).toHaveCount(ofRequest.length);
    // One character less: the error once typing pauses, the request's entries still listed.
    await box.press("Backspace");
    await expect(page.getByText("An ID looks like")).toBeVisible();
    await expect(auditRows()).toHaveCount(ofRequest.length);
    page.off("request", record);
    expect(asked.length, "the list was asked for once the ID was whole").toBeGreaterThan(0);
    expect(asked.every((q) => q.get("object_or_request_id") === reclaimEntry.request_id), "never without the ID typed").toBe(true);
    await page.getByRole("button", { name: "Clear filters" }).first().click();
  }

  // ---- Who held the reclaimed IP: a record's details, on the right as well (M3m).
  await open("IP pool");
  await page.getByLabel("Search").fill(ip);
  await act(`History of ${ip}`, ip);
  const history = dialog(`Who held ${ip}`);
  await expect(history).toContainText(names.user);
  await against(history, "right");
  await scan(page, "IP history");
  await shoot(page, layout, "ip-history");
  await history.getByRole("button", { name: "Close" }).click();
  await expect(history).toBeHidden();

  // ---- 3x-ui: ops create an inbound and a client in the panel; the admin registers the panel.
  const synced = { panel: `web-panel-${layout}`, inbound: `web-inbound-${layout}`, ip: `192.0.2.${n}5` };
  const client = await addClient(await addInbound(synced.inbound), `web-client-${layout}`);
  // And one whose account everyone shares, which the platform leaves out.
  const shared = { remark: `web-shared-${layout}` };
  shared.id = await addSharedInbound(shared.remark);
  const sharedItem = `${shared.remark} (#${shared.id}, http): its protocol has no account per client`;
  await open("3x-ui panels");
  await expect(page.getByText("The platform only reads from a panel")).toBeVisible();
  await page.getByRole("button", { name: "Register panel" }).first().click();
  form = dialog("Register panel");
  await form.getByLabel("Name", { exact: true }).fill(synced.panel);
  await form.getByLabel("Panel address").fill(xui.proxy);
  await form.getByLabel("API token").fill(xui.syncToken);
  await form.getByLabel("Address clients connect to").fill("proxy.e2e.test");
  await scan(page, "panel form");
  await form.getByRole("button", { name: "Save" }).click();
  // Registering needs a fresh confirmation of identity; the sign-in may still count as one.
  const registered = page.getByText("The panel was registered and is being synchronised.");
  const reauth = dialog("Confirm it's you");
  // Signing in does not count as a recent confirmation, so it is always asked for here.
  await expect(reauth).toBeVisible();
  await scan(page, "confirm it's you");
  await reauth.getByRole("button", { name: "Use your password instead" }).click();
  await reauth.getByLabel("Password").fill(password);
  await reauth.getByRole("button", { name: "Verify" }).click();
  await expect(registered).toBeVisible();
  await expect(form).toBeHidden();
  expect(await page.content(), "the token is not on the page").not.toContain(xui.syncToken);
  const panelRow = page.getByRole("row").filter({ hasText: synced.panel });
  await act(`Sync now: ${synced.panel}`, synced.panel);
  const result = dialog(`Synchronisation of ${synced.panel}`);
  await expect(result.getByRole("status")).toContainText("Inbounds that are nodes");
  // The inbounds left out are listed at once, with why.
  await expect(result.getByRole("listitem").filter({ hasText: shared.remark })).toHaveText(sharedItem);
  await scan(page, "synchronisation result");
  await result.getByRole("button", { name: "Done" }).click();
  await expect(panelRow.getByText("Up to date")).toBeVisible();
  // The list stays with the panel, folded away until asked for.
  await panelRow.getByText(/Inbounds skipped: \d+/).click();
  await expect(panelRow.getByRole("listitem").filter({ hasText: shared.remark })).toHaveText(sharedItem);
  await scan(page, "3x-ui panels");

  // Moving the panel to another host asks for its token again: the stored one is not sent elsewhere.
  // (The API suites moved a panel of their own there earlier, so the record is compared, not expected empty.)
  const elsewhereBefore = recorded({ elsewhere: true }).length;
  await act(`Edit ${synced.panel}`, synced.panel);
  form = dialog("Edit panel");
  await form.getByLabel("Panel address").fill(xui.elsewhere);
  const hostChanged = form.getByText("The address is on another host. Enter that panel's token: the current token is only ever sent to the host it was entered for.");
  await expect(hostChanged).toBeVisible();
  await expect(form.getByRole("button", { name: "Save" })).toBeDisabled();
  await scan(page, "panel moved to another host");
  // The same host with another path keeps the token.
  await form.getByLabel("Panel address").fill(`${xui.proxy}/`);
  await expect(hostChanged).toBeHidden();
  await expect(form.getByRole("button", { name: "Save" })).toBeEnabled();
  await form.getByRole("button", { name: "Cancel" }).click();
  await expect(form).toBeHidden();
  expect(recorded({ elsewhere: true }).length, "the other host was not asked").toBe(elsewhereBefore);

  // What came from the panel is shown as such and cannot be changed here.
  await open("Nodes");
  // Where the node comes from is shown at every width: in its column, or on a phone in the name cell.
  // Each is in the row twice, one copy hidden by CSS; exactly one may be visible.
  const nodeRow = page.getByRole("row").filter({ hasText: synced.inbound });
  await expect(nodeRow.getByText("3x-ui", { exact: true }).filter({ visible: true })).toHaveCount(1);
  await expect(nodeRow.getByText(synced.panel, { exact: true }).filter({ visible: true })).toHaveCount(1);
  // No changes are offered for it: it says Read-only, and where it is changed (10-ui-ux 4.2.1, M3h).
  await expect(nodeRow.getByText("Read-only", { exact: true })).toBeVisible();
  await expect(nodeRow.getByText("Read-only", { exact: true })).toHaveAccessibleDescription("Synced from 3x-ui; change it in the panel");
  await expect(nodeRow.getByRole("button")).toHaveCount(0);
  await shoot(page, layout, "nodes-synced");
  await open("Credentials");
  const clientRow = page.getByRole("row").filter({ hasText: client.email });
  // Its state on the panel is shown at every width, phone included.
  await expect(clientRow.getByText("Working", { exact: true }).filter({ visible: true })).toHaveCount(1);
  await expect(clientRow.getByText("Read-only", { exact: true })).toBeVisible();
  await expect(clientRow.getByText("Read-only", { exact: true })).toHaveAccessibleDescription("Synced from 3x-ui; change it in the panel");
  await expect(page.getByText("Credentials synchronised from a 3x-ui panel are read-only here")).toBeVisible();
  await shootBoth("credentials");
  await expect(page.getByRole("button", { name: `Edit ${client.email}` })).toHaveCount(0);
  await expect(page.getByRole("button", { name: `Delete ${client.email}` })).toHaveCount(0);
  await scan(page, "synchronised credentials");

  // An IP on the synchronised node.
  await open("IP pool");
  await page.getByRole("link", { name: "Import many" }).click();
  await page.getByLabel("Paste the rows").fill(`${synced.ip},Web ${layout} 3x-ui,US`);
  await page.getByLabel("Link every row to a node").selectOption({ label: synced.inbound });
  await page.getByRole("button", { name: "Check" }).click();
  await page.getByRole("button", { name: "Import the rows (1)" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Rows imported" })).toContainText("Rows imported: 1; not imported: 0");
  await back("Back to the IP pool", "IP pool");
  await page.getByLabel("Search").fill(synced.ip);
  await act(`Change status of ${synced.ip}`, synced.ip);
  form = dialog(`Change the status of ${synced.ip}`);
  await form.getByLabel("New status").selectOption("available");
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form).toBeHidden();

  // Allocate the synchronised credential, then reclaim it.
  await open("IP allocations");
  await page.getByRole("button", { name: "Allocate an IP" }).first().click();
  await wizard.getByLabel("Find a user").fill(names.user);
  await wizard.getByRole("radio", { name: new RegExp(`^${names.user}`) }).check();
  await wizard.getByRole("button", { name: "Continue" }).click();
  await wizard.getByLabel("Find an available IP").fill(synced.ip);
  await wizard.getByRole("radio", { name: new RegExp(synced.ip.replaceAll(".", "\\.")) }).check();
  await wizard.getByRole("radio", { name: client.email }).check();
  await wizard.getByRole("button", { name: "Continue" }).click();
  await wizard.getByRole("button", { name: "Continue" }).click();
  await wizard.getByRole("button", { name: "Allocate" }).click();
  await expect(page.getByText(`${synced.ip} is allocated to ${names.user}.`)).toBeVisible();
  const syncedRow = record(synced.ip);
  await act(`Reclaim ${synced.ip}`, synced.ip);
  const reclaimSynced = dialog(`Reclaim ${synced.ip} from ${names.user}?`);
  await reclaimSynced.getByLabel("Reason (kept in the audit log)").fill(`browser run ${layout}, 3x-ui`);
  await reclaimSynced.getByRole("button", { name: "Reclaim" }).click();
  const todo = dialog("Reclaimed. One step is left");
  await expect(todo).toContainText(`Now disable client ${client.email} on ${synced.panel} in 3x-ui.`);
  await expect(todo).toContainText("Nobody has to confirm it here");
  await scan(page, "after reclaiming a synchronised credential");
  await todo.getByRole("button", { name: "Done" }).click();
  // No statement is asked for: the synchronisation will see the client disabled.
  await expect(syncedRow).toContainText(`Disable client ${client.email} on ${synced.panel} in 3x-ui.`);
  await expect(page.getByRole("button", { name: `Confirm disabled: ${synced.ip}` })).toHaveCount(0);
  expect((await api(`/ips?q=${synced.ip}`)).items[0].status, "the IP is held until 3x-ui says the client is disabled").toBe("allocated");

  // Ops disable the client in 3x-ui. A synchronisation (here started from the row) releases the IP.
  await setClientEnabled(client, false);
  await act(`Sync now: ${synced.panel}`, synced.ip);
  await expect(page.getByText(/Reclaimed allocations released: \d+\./)).toBeVisible();
  await expect(syncedRow.getByText("Reclaimed")).toBeVisible();
  const freed = (await api(`/ips?q=${synced.ip}`)).items[0];
  expect(freed.status, "the IP is released by the synchronisation").toBe("available");
  const releasedBySync = (await api(`/allocations?ip_id=${freed.id}`)).items[0];
  expect([releasedBySync.status, releasedBySync.upstream_disabled_confirmed_by]).toEqual(["revoked", "sync"]);
  // The credential now shows as disabled on the panel, at every width.
  await open("Credentials");
  await expect(page.getByRole("row").filter({ hasText: client.email }).getByText("Disabled on the panel", { exact: true }).filter({ visible: true })).toHaveCount(1);
  await scan(page, "allocations after the synchronisation");

  // Switch the panel off, so the next layout's run sees only its own panel.
  await open("3x-ui panels");
  await act(`Disable ${synced.panel}`, synced.panel);
  const stop = dialog(`Stop synchronising ${synced.panel}?`);
  await scan(page, "stop synchronising");
  await stop.getByRole("button", { name: "Disable" }).click();
  await expect(stop).toBeHidden();
  // Switched off is its status (a column, or on a phone a badge by the name); it offers no Sync now.
  await expect(panelRow.getByText("Disabled", { exact: true }).filter({ visible: true })).toHaveCount(1);
  await expect(page.getByRole("button", { name: `Sync now: ${synced.panel}` })).toHaveCount(0);
  // A panel that is no longer read still says how old its data is.
  await expect(panelRow).toContainText("Data as of");

  // ---- A 3x-ui 3.4 panel: its single token can do everything there, and the console says so.
  const old = `web-legacy-${layout}`;
  await addClient(await addInbound(`web-legacy-inbound-${layout}`, legacy), `web-legacy-client-${layout}`, legacy);
  await page.getByRole("button", { name: "Register panel" }).first().click();
  form = dialog("Register panel");
  await expect(form.getByLabel("API token")).toHaveAccessibleDescription(/3x-ui 3\.4 has a single token with full admin rights/);
  await form.getByLabel("Name", { exact: true }).fill(old);
  await form.getByLabel("Panel address").fill(legacy.proxy);
  await form.getByLabel("API token").fill(legacy.syncToken);
  await form.getByLabel("Address clients connect to").fill("legacy.e2e.test");
  await form.getByRole("button", { name: "Save" }).click();
  // The confirmation of identity above may still count; ask again only if the server wants it.
  const again = dialog("Confirm it's you");
  await expect(registered.or(again)).toBeVisible();
  if (await again.isVisible()) {
    await again.getByRole("button", { name: "Use your password instead" }).click();
    await again.getByLabel("Password").fill(password);
    await again.getByRole("button", { name: "Verify" }).click();
  }
  await expect(form).toBeHidden();
  const oldRow = page.getByRole("row").filter({ hasText: old });
  await expect(oldRow.getByText("Full-access token")).toBeVisible();
  // What that means is said once, above the table, not in the row.
  const fullAccess = page.getByRole("status").filter({ hasText: "Panels with a full-access token:" });
  await expect(fullAccess).toContainText("The token of this 3x-ui version can do everything on the panel.");
  await expect(page.getByText(/The token of this 3x-ui version can do everything/)).toHaveCount(1);
  await expect(oldRow).not.toContainText("can do everything");
  if (phone) await tablesFit("3x-ui panels");
  await shootBoth("panels");
  // The 3.12 panel, whose token is the scoped one, has no such warning.
  await expect(panelRow.getByText("Full-access token")).toHaveCount(0);
  expect(await page.content(), "the token is not on the page").not.toContain(legacy.syncToken);
  await scan(page, "3x-ui panels with a 3.4 panel");
  await act(`Disable ${old}`, old);
  await dialog(`Stop synchronising ${old}?`).getByRole("button", { name: "Disable" }).click();
  await expect(oldRow.getByText("Disabled", { exact: true }).filter({ visible: true })).toHaveCount(1);

  // ---- The default network policy: change it, add a rule, store it after the confirmation.
  await open("Network policy");
  const beforePolicy = await api("/policies/default");
  const lease = String(beforePolicy.sync.offline_lease_hours === 36 ? 37 : 36);
  const ruleValue = `policy-${layout}.example.test`;
  await expect(page.getByLabel("Offline lease")).toHaveValue(String(beforePolicy.sync.offline_lease_hours));
  await scan(page, "network policy");
  const save = page.getByRole("button", { name: "Save" });
  await expect(save).toBeDisabled();
  await page.getByLabel("Offline lease").fill("0");
  await expect(page.getByText("Enter a whole number from 1 to 168.")).toBeVisible();
  await expect(save).toBeDisabled();
  await page.getByLabel("Offline lease").fill(lease);
  await page.getByRole("switch", { name: "WebRTC leak" }).setChecked(!beforePolicy.diagnostics.critical.includes("webrtc"));
  await page.getByRole("button", { name: "Add rule" }).click();
  const added = page.getByRole("group", { name: `Rule ${beforePolicy.rules.length + 1}`, exact: true });
  await added.getByLabel("Matches").selectOption("DOMAIN-SUFFIX");
  await added.getByLabel("Value").fill(ruleValue);
  await added.getByLabel("Send to").selectOption("DIRECT");
  await save.click();
  const replace = dialog("Replace the default policy?");
  await expect(replace).toContainText("Every user gets a new configuration version");
  await scan(page, "policy confirmation");
  expect((await api("/policies/default")).version, "nothing is stored before the confirmation").toBe(beforePolicy.version);
  await replace.getByRole("button", { name: "Replace the policy" }).click();
  await expect(page.getByText("The policy was replaced.")).toBeVisible();
  const afterPolicy = await api("/policies/default");
  expect(afterPolicy.version, "the version moves on").toBeGreaterThan(beforePolicy.version);
  expect(afterPolicy.updated_by).toBe(account.username);
  expect(afterPolicy.sync.offline_lease_hours).toBe(Number(lease));
  expect(afterPolicy.diagnostics.critical.includes("webrtc")).toBe(!beforePolicy.diagnostics.critical.includes("webrtc"));
  expect(afterPolicy.rules).toEqual([...beforePolicy.rules, { type: "DOMAIN-SUFFIX", value: ruleValue, target: "DIRECT" }]);
  // Everything that was not touched is as it was.
  for (const key of ["mode", "ipv6", "dns", "reconnect"]) expect(afterPolicy[key], key).toEqual(beforePolicy[key]);
  await expect(page.getByText(new RegExp(`^Version ${afterPolicy.version}, last changed by ${account.username.replace(".", "\\.")} on `))).toBeVisible();
  await expect(save).toBeDisabled();

  // ---- The remaining pages open with real data and pass the scan.
  // Devices and the sign-in log are a card list and compact rows on a phone (M3i); the others are tables.
  const listOf = (name) => page.getByRole(phone ? "list" : "table", { name });
  for (const [name, landmark] of [
    // The contract suite, which ran before, left one device.
    ["Devices", listOf("Devices")],
    ["Sign-in log", listOf("Sign-in log")],
    ["Admins and roles", page.getByRole("table", { name: "Admins and roles" })],
    ["System settings", page.getByLabel("Site name")],
  ]) {
    await open(name);
    await expect(landmark).toBeVisible();
    await scan(page, name);
    if (phone && name === "Devices") await shootBoth("devices-cards");
    if (phone && name === "Admins and roles") {
      // What each role may do, a card per role on a phone (M3i), for the report (M3k).
      const roleCards = () => page.locator("main ul[aria-label]").last().scrollIntoViewIfNeeded();
      await expect(page.getByRole("list", { name: "What each role may do" })).toBeVisible();
      await roleCards();
      await shootBoth("admins-role-cards", roleCards);
      await page.evaluate(() => window.scrollTo(0, 0));
    }
    if (phone) await (["Devices", "Sign-in log"].includes(name) ? cardsFit(name) : tablesFit(name));
  }
  // The sign-in log's result is in view on a phone too.
  await open("Sign-in log");
  const firstSignIn = phone ? listOf("Sign-in log").getByRole("listitem").first() : listOf("Sign-in log").getByRole("row").nth(1);
  await expect(firstSignIn.getByText(/^(Success|Failed)$/)).toBeInViewport({ ratio: 1 });
  if (phone) await shootBoth("login-logs");
  // The rest of the lists fit a phone as well: cards where the page has them, tables that need no sideways scrolling elsewhere.
  if (phone) {
    for (const name of ["IP pool", "IP allocations", "Audit log"]) {
      await open(name);
      await expect(page.getByRole("list", { name }).first()).toBeVisible();
      await cardsFit(name);
      if (name === "IP pool") await shootBoth("ips-cards");
      if (name === "Audit log") await shootBoth("audit-rows");
    }
    for (const name of ["Users", "Nodes", "3x-ui panels", "Credentials"]) {
      await open(name);
      await expect(page.getByRole("table").first()).toBeVisible();
      await tablesFit(name);
    }
  } else {
    // ---- Admins and roles (M3i): what each role may do, and an admin cannot disable itself.
    await open("Admins and roles");
    const matrix = page.getByRole("table", { name: "What each role may do" });
    await expect(matrix).toBeVisible();
    const superColumn = await matrix.getByRole("columnheader").allTextContents();
    const at = superColumn.indexOf("Super admin");
    expect(at, "a column for super admins").toBeGreaterThan(0);
    for (const r of await matrix.locator('tbody tr:has(th[scope="row"])').all()) {
      await expect(r.getByRole("cell").nth(at - 1), "a super admin has every permission").toHaveText("Yes");
    }
    await page.getByRole("button", { name: `More actions: ${account.username}`, exact: true }).click();
    const own = page.getByRole("menuitem", { name: `Disable ${account.username}`, exact: true });
    await expect(own).toHaveAttribute("aria-disabled", "true");
    await expect(own).toHaveAccessibleDescription(/cannot be done to your own account/);
    await scan(page, "admins, own More menu");
    await shootBoth("admins-roles");
    await page.keyboard.press("Escape");
    // The grid itself, for the report (M3k).
    const toMatrix = () => page.locator("main table").last().scrollIntoViewIfNeeded();
    await toMatrix();
    await shootBoth("admins-matrix", toMatrix);
    // Back to the top: the pages after this are measured from it (without screenshots nothing reloads to reset it).
    await page.evaluate(() => window.scrollTo(0, 0));
    // The server refuses it too: after a fresh confirmation of identity, with the CSRF token of the session.
    const me = await (await page.request.get("/admin/v1/auth/me")).json();
    const headers = { "X-CSRF-Token": me.csrf_token, "Content-Type": "application/json" };
    expect((await page.request.post("/admin/v1/auth/reauth", { headers, data: { password } })).status(), "confirmed it's me").toBe(204);
    const refused = await page.request.post(`/admin/v1/admins/${me.admin.id}/disable`, { headers });
    expect(refused.status()).toBe(409);
    expect((await refused.json()).error.code).toBe("SELF_PROTECTED");
    expect((await page.request.get("/admin/v1/auth/me")).status(), "still signed in").toBe(200);
    // A title sits at the same place on every page, with a button beside it or not (10-ui-ux 4.2.0).
    const tops = [];
    for (const name of ["Users", "Devices", "System settings"]) {
      await open(name);
      tops.push((await page.getByRole("heading", { level: 1 }).boundingBox()).y);
    }
    expect(Math.max(...tops) - Math.min(...tops), "titles at the same height").toBeLessThanOrEqual(1);
    // A form is no wider than a form needs, with the unit after a number's box.
    const settings = page.getByLabel("Site name").locator("xpath=ancestor::form[1]");
    expect((await settings.boundingBox()).width, "the settings form is at most 672px wide").toBeLessThanOrEqual(672);
    await expect(page.getByText("No changes yet")).toBeVisible();
    await shootBoth("settings");
  }
  // On a shorter screen the list scrolls, and the page that opens is in view in it.
  if (!phone) {
    await page.setViewportSize({ width: 1440, height: 600 });
    await page.goto("/settings");
    const current = page.getByRole("navigation", { name: "Main navigation" }).getByRole("link", { name: "System settings" });
    await expect(current).toHaveAttribute("aria-current", "page");
    await expect(current).toBeInViewport({ ratio: 1 });
    await shoot(page, layout, "sidebar-short-screen");
    await page.setViewportSize({ width: 1440, height: 900 });
  }
  // My account is in the account menu.
  await accountMenu();
  await page.getByRole("menuitem", { name: "My account" }).click();
  await expect(page.getByRole("heading", { name: "My account", level: 1 })).toBeVisible();
  await expect(page.getByRole("table", { name: "Where you are signed in" })).toBeVisible();
  await scan(page, "My account");
  if (phone) await tablesFit("My account");

  // ---- Every action and kind of record in the audit log has a name in the console (docs/plan/M3i-plan.md 5.3).
  // The layouts share one database; the one that runs last sees every entry of the run.
  const vocabulary = JSON.parse(readFileSync(new URL("../../../apps/admin-web/src/pages/audit/audit-vocabulary.json", import.meta.url), "utf8"));
  const known = new Set(vocabulary.groups.flatMap((g) => g.actions));
  const unnamed = new Set();
  let cursor = "";
  do {
    const pageOfLog = await api(`/audit-logs?page_size=100${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`);
    for (const e of pageOfLog.items) {
      if (!known.has(e.action) && !/^[A-Z]+ \//.test(e.action)) unnamed.add(`action ${e.action}`);
      if (e.resource_type && !vocabulary.resources.includes(e.resource_type)) unnamed.add(`resource ${e.resource_type}`);
    }
    cursor = pageOfLog.next_cursor ?? "";
  } while (cursor);
  expect([...unnamed], "audit actions and kinds of record without a name").toEqual([]);

  // ---- Sign out, from the account menu: the console is closed again.
  await accountMenu();
  await page.getByRole("menuitem", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  expect((await page.request.get("/admin/v1/auth/me")).status()).toBe(401);
});
