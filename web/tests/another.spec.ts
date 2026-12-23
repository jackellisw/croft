import { expect, type Page, test } from "@playwright/test";
import {
	building,
	button,
	chosen,
	knowing,
	next,
	onTo,
	pretend,
	read,
	strict,
	title,
	unchosen,
} from "./pretend";

// A service that Croft doesn't know: a button, a form right there, and then a row.

test.beforeEach(strict);

const pick = (page: Page, name: string) =>
	page
		.locator("label")
		.filter({ has: page.getByText(name, { exact: true }) })
		.click();
const box = (page: Page, name: string) =>
	page.getByRole("checkbox", { name: new RegExp(`^${name}`) });
const form = (page: Page, name = "Another provider") =>
	page.getByRole("form", { name, exact: true });
const field = (page: Page, name: string) =>
	page.getByRole("form").getByLabel(name, { exact: true });
/** row is a service that the person added. */
const row = (page: Page, name: string) =>
	page
		.getByRole("main")
		.locator("div")
		.filter({ has: button(page, `Remove ${name}`) })
		.last();

/** open goes to the step with the usenet services. */
async function open(page: Page, player = "Jellyfin", found = knowing()) {
	const asked = await pretend(page, {
		scope: [{ body: unchosen }, { body: null }, { body: chosen }],
		setup: [{ body: found }],
		plan: [{ body: read("setup-plan") }],
	});
	await page.goto("/#/setup");
	await onTo(page, "Watch");
	await pick(page, player);
	await onTo(page, "Source");
	await pick(page, "Usenet");
	await onTo(page, "Usenet");
	return asked;
}

async function fill(page: Page, values: Record<string, string>) {
	for (const [name, value] of Object.entries(values))
		await field(page, name).fill(value);
}

const login = { Username: "sam", Password: "not for you" };

async function add(page: Page, address: string, more = {}, role?: string) {
	await button(page, "Add another provider").click();
	await fill(page, { "Server address": address, ...login, ...more });
	if (role) await field(page, "Use it as").selectOption(role);
	await button(page, "Add provider").click();
	await expect(form(page)).toHaveCount(0);
}

async function addIndexer(page: Page, address: string) {
	await button(page, "Add another indexer").click();
	await fill(page, { "Web address": address, "API key": "a key" });
	await button(page, "Add indexer").click();
	await expect(form(page, "Another indexer")).toHaveCount(0);
}

/** typed is what the last plan was asked for. */
async function typed(
	page: Page,
	asked: { path: string; body: unknown }[],
): Promise<Record<string, string>> {
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	const plans = asked.filter((a) => a.path === "plan").map((a) => a.body);
	const last = plans.at(-1) as { setup: { typed: Record<string, string> } };
	return last.setup.typed;
}

test("a provider that Croft doesn't know is typed in one place", async ({
	page,
}) => {
	const asked = await open(page);
	await pick(page, "Alpha");
	await button(page, "Add another provider").click();
	await expect(button(page, "Add another provider")).toHaveCount(0);
	await expect(field(page, "Server address")).toBeFocused();
	await expect(field(page, "Port")).toHaveValue("563");
	await expect(field(page, "Use it as")).toHaveValue("backup");
	await fill(page, {
		"Server address": " News.Example.com ",
		...login,
		Connections: "30",
	});
	await page.keyboard.press("Enter");

	await expect(button(page, "Edit news.example.com")).toBeFocused();
	await expect(row(page, "news.example.com")).toContainText(
		"Backup, 30 connections",
	);
	await expect(button(page, "Add another provider")).toBeVisible();
	// Only the one that Croft knows still needs a login.
	await onTo(page, "Accounts");
	await expect(button(page, "Add Alpha")).toBeVisible();
	await expect(page.getByText("news.example.com")).toHaveCount(0);
	await expect(page.getByText("You add your usenet provider")).toHaveCount(0);

	expect(await typed(page, asked)).toEqual({
		"usenet-provider@other.address": "news.example.com",
		"usenet-provider@other.name": "sam",
		"usenet-provider@other.password": "not for you",
		"usenet-provider@other.connections": "30",
	});
	await expect(
		page.getByText("Alpha, news.example.com", { exact: true }),
	).toBeVisible();
	await expect(page.getByText("not for you")).toHaveCount(0);
	const kept = await page.evaluate(() =>
		JSON.stringify([
			location.href,
			{ ...localStorage },
			{ ...sessionStorage },
			history.state,
		]),
	);
	expect(kept).not.toMatch(/not for you|sam|example/);
});

test("cancel leaves nothing behind", async ({ page }) => {
	const asked = await open(page);
	await button(page, "Add another provider").click();
	await fill(page, { "Server address": "news.example.com", ...login });
	await button(page, "Cancel").click();
	await expect(button(page, "Add another provider")).toBeFocused();
	await expect(page.getByText("news.example.com")).toHaveCount(0);
	await button(page, "Add another provider").click();
	await expect(field(page, "Server address")).toHaveValue("");
	await expect(field(page, "Password")).toHaveValue("");
	await button(page, "Cancel").click();
	expect(await typed(page, asked)).toEqual({});
});

test("an added service can change, and go", async ({ page }) => {
	const asked = await open(page);
	await add(page, "news.example.com", { Port: "443" });
	await add(page, "block.example.com");
	await button(page, "Edit news.example.com").click();
	await expect(field(page, "Server address")).toBeFocused();
	await expect(field(page, "Server address")).toHaveValue("news.example.com");
	await expect(field(page, "Port")).toHaveValue("443");
	await field(page, "Connections").fill("1");
	// Another form can't take the place of this one.
	await expect(button(page, "Edit block.example.com")).toHaveCount(0);
	await expect(button(page, "Add another provider")).toHaveCount(0);
	await button(page, "Cancel").click();
	await expect(button(page, "Edit news.example.com")).toBeFocused();
	await expect(row(page, "news.example.com")).toContainText(
		"Main, 10 connections",
	);
	await button(page, "Edit news.example.com").click();
	await fill(page, { "Server address": "fast.example.com", Connections: "1" });
	await button(page, "Save").click();
	await expect(button(page, "Edit fast.example.com")).toBeFocused();
	await expect(row(page, "fast.example.com")).toContainText(
		"Main, 1 connection",
	);
	await button(page, "Remove block.example.com").click();
	await expect(button(page, "Add another provider")).toBeFocused();
	expect(await typed(page, asked)).toEqual({
		"usenet-provider@other.address": "fast.example.com:443",
		"usenet-provider@other.name": "sam",
		"usenet-provider@other.password": "not for you",
		"usenet-provider@other.connections": "1",
	});
});

test("there is always one main provider", async ({ page }) => {
	const asked = await open(page);
	const says = async (roles: Record<string, string>) => {
		for (const [name, role] of Object.entries(roles))
			await expect(row(page, name)).toContainText(role);
	};
	await add(page, "a.example.com");
	await says({ "a.example.com": "Main" });
	await add(page, "b.example.com", {}, "Main");
	await add(page, "c.example.com");
	await says({
		"a.example.com": "Backup",
		"b.example.com": "Main",
		"c.example.com": "Backup",
	});
	// Changing one's mind in the form changes nothing for the others.
	await button(page, "Edit c.example.com").click();
	await field(page, "Use it as").selectOption("Main");
	await field(page, "Use it as").selectOption("Backup");
	await button(page, "Save").click();
	await says({ "a.example.com": "Backup", "b.example.com": "Main" });
	await button(page, "Edit b.example.com").click();
	await field(page, "Use it as").selectOption("Backup");
	await button(page, "Save").click();
	await says({ "a.example.com": "Main", "b.example.com": "Backup" });
	await button(page, "Edit b.example.com").click();
	await field(page, "Use it as").selectOption("Main");
	await button(page, "Save").click();
	await button(page, "Remove b.example.com").click();
	await says({ "a.example.com": "Main", "c.example.com": "Backup" });
	// The next one gets the place of the one that went, but not its role.
	await add(page, "d.example.com");
	await says({ "a.example.com": "Main", "d.example.com": "Backup" });
	const sent = await typed(page, asked);
	expect(sent).toMatchObject({
		"usenet-provider@other.role": "main",
		"usenet-provider@other-2.address": "d.example.com",
		"usenet-provider@other-2.role": "backup",
		"usenet-provider@other-3.role": "backup",
	});
});

test("a service with a name can be the main one again", async ({ page }) => {
	await open(page);
	await pick(page, "Alpha");
	await add(page, "news.example.com", {}, "Main");
	await expect(row(page, "news.example.com")).toContainText("Main");
	await button(page, "Remove news.example.com").click();
	await pick(page, "Bravo");
	await onTo(page, "Accounts");
	await button(page, "Add Alpha").click();
	await expect(page.getByLabel("Use it as")).toHaveValue("main");
});

test("a wrong address is said beside the field", async ({ page }) => {
	await open(page);
	await pick(page, "Alpha");
	await button(page, "Add another provider").click();
	await fill(page, login);
	const address = field(page, "Server address");
	const submit = button(page, "Add provider");
	await submit.click();
	await expect(address).toBeFocused();
	await expect(address).toHaveAccessibleDescription("Fill this in");
	for (const [value, say] of [
		["https://news.example.com", "Leave out https://"],
		["news example.com", "An address has no spaces"],
		["news.example.com:443", "The port has its own field"],
		["news.example.com/x", "Use a name such as news.example.com"],
		// Croft takes every server once.
		["NEWS.alpha.example.com", "You have this one already"],
	] as const) {
		await address.fill(value);
		await submit.click();
		await expect(address).toHaveAccessibleDescription(say);
		await expect(address).toHaveValue(value);
	}
	await address.fill("news.example.com");
	await expect(address).not.toHaveAttribute("aria-invalid");
	await fill(page, { Port: "70000", Connections: "0", Password: " x" });
	await submit.click();
	await expect(field(page, "Port")).toBeFocused();
	await expect(field(page, "Port")).toHaveAccessibleDescription(
		"A number from 1 to 65535",
	);
	await expect(field(page, "Connections")).toHaveAccessibleDescription(
		"A number from 1 to 500",
	);
	await expect(field(page, "Password")).toHaveAccessibleDescription(
		"No space at the start or the end",
	);
	await fill(page, { Port: "119", Connections: "5", Password: "x" });
	await expect(field(page, "Port")).toHaveAccessibleDescription(
		"This port has no encryption",
	);
	await submit.click();
	await expect(row(page, "news.example.com")).toBeVisible();
});

test("the address of an indexer is a website, without its key", async ({
	page,
}) => {
	const asked = await open(page);
	await button(page, "Add another indexer").click();
	const address = field(page, "Web address");
	await expect(address).toBeFocused();
	await expect(field(page, "Port")).toHaveCount(0);
	await expect(field(page, "Use it as")).toHaveCount(0);
	await field(page, "API key").fill("a key");
	for (const [value, say] of [
		["", "Fill this in"],
		["ftp://example.com", "Use an address such as https://example.com"],
		["https//example.com", "Use an address such as https://example.com"],
		["indexer .example.com", "An address has no spaces"],
		[
			"https://example.com/api?apikey=x",
			"Only the address, without a key in it",
		],
	] as const) {
		await address.fill(value);
		await button(page, "Add indexer").click();
		await expect(address).toHaveAccessibleDescription(say);
	}
	await address.fill("indexer.example.com:8080/one/");
	await button(page, "Add indexer").click();
	await expect(row(page, "indexer.example.com")).toContainText("API key added");
	// Two on one server have different names.
	await addIndexer(page, "https://indexer.example.com/two");
	await expect(row(page, "indexer.example.com:8080/one")).toBeVisible();
	await expect(row(page, "indexer.example.com/two")).toBeVisible();
	await button(page, "Add another indexer").click();
	await fill(page, {
		"Web address": "indexer.example.com/two/",
		"API key": "b",
	});
	await button(page, "Add indexer").click();
	await expect(address).toHaveAccessibleDescription(
		"You have this one already",
	);
	await button(page, "Cancel").click();
	expect(await typed(page, asked)).toEqual({
		"usenet-indexer@other.address": "https://indexer.example.com:8080/one",
		"usenet-indexer@other.key": "a key",
		"usenet-indexer@other-2.address": "https://indexer.example.com/two",
		"usenet-indexer@other-2.key": "a key",
	});
});

test("a form that is half filled in stays until the person decides", async ({
	page,
}) => {
	await open(page);
	await button(page, "Add another provider").click();
	await fill(page, { "Server address": "news.example.com" });
	await button(page, "Continue").click();
	await expect(title(page)).toHaveText("What do you use for usenet?");
	await expect(page.getByText("Finish it, or press Cancel.")).toBeVisible();
	await expect(field(page, "Username")).toBeFocused();
	await fill(page, login);
	// It is all there now, but nobody has added it yet.
	await button(page, "Continue").click();
	await expect(button(page, "Add provider")).toBeFocused();
	await expect(page.getByText("Press Add provider to keep it.")).toBeVisible();

	// Going back keeps it too, and so does the browser's own button.
	await button(page, "Back").click();
	await expect(title(page)).toHaveText("Where does it all come from?");
	await next(page);
	await expect(field(page, "Password")).toHaveValue("not for you");
	await page.goBack();
	await expect(title(page)).toHaveText("Where does it all come from?");
	await page.goForward();
	await expect(field(page, "Server address")).toHaveValue("news.example.com");
	await button(page, "Add provider").click();
	await next(page);
	await expect(title(page)).toHaveText("Anything extra?");
	await button(page, "Back").click();
	await expect(row(page, "news.example.com")).toContainText(
		"Main, 10 connections",
	);
});

test("an empty form is no reason to stop", async ({ page }) => {
	await open(page);
	await button(page, "Add another indexer").click();
	await next(page);
	await expect(title(page)).toHaveText("Anything extra?");
	await button(page, "Back").click();
	await expect(button(page, "Add another indexer")).toBeVisible();
	await expect(page.getByRole("form")).toHaveCount(0);
});

test("without anything else to ask, there is no accounts step", async ({
	page,
}) => {
	// The app that brings the quality would want a login, and so would most others. Here
	// only the one that streams does.
	const found = knowing();
	const apps = found.apps.map((a) => ({
		...a,
		accounts: a.accounts.filter(
			(id) => id !== "login" || a.id === "infinidysk-v2",
		),
	}));
	const asked = await open(page, "Plex", { ...found, apps, quality: null });
	const names = () => page.locator("header li").allTextContents();
	await add(page, "news.example.com");
	await addIndexer(page, "indexer.example.com");
	await next(page);
	// The app that streams wants a login, and the one that saves doesn't.
	expect(await names()).toContain("Accounts");
	await pick(page, "Stream from usenet");
	expect(await names()).not.toContain("Accounts");
	const sent = await typed(page, asked);
	expect(Object.keys(sent)).toHaveLength(6);
	await expect(button(page, "Change accounts")).toHaveCount(0);
	await button(page, "Change providers").click();
	await expect(row(page, "news.example.com")).toBeVisible();
	await expect(row(page, "indexer.example.com")).toBeVisible();
});

test("after a setup, nothing that was typed is left", async ({ page }) => {
	const job = read("setup-ready");
	await pretend(page, {
		scope: [{ body: unchosen }, { body: null }, { body: chosen }],
		setup: [{ body: knowing() }],
		plan: [{ body: read("setup-plan") }],
		approve: [{ body: building() }],
		job: [{ body: null }, { body: job }],
	});
	await page.goto("/#/setup");
	await onTo(page, "Source");
	await pick(page, "Usenet");
	await onTo(page, "Usenet");
	await pick(page, "Alpha");
	await add(page, "news.example.com");
	await onTo(page, "Review");
	await page.getByLabel("Croft password").fill("a good one");
	await page.keyboard.press("Enter");
	await expect(title(page)).toHaveText("Your server is set up");
	await page.goto("/#/");
	await page.goto("/#/setup/usenet");
	await expect(page.getByText("news.example.com")).toHaveCount(0);
});

for (const height of [600, 844])
	test(`the bars never cover the field to type in, ${height} pixels high`, async ({
		page,
	}) => {
		await page.setViewportSize({ width: 390, height });
		await open(page);
		const clear = async (name: string) => {
			await expect(field(page, name)).toBeFocused();
			const at = await field(page, name).boundingBox();
			const above = await page.locator("header").boundingBox();
			const below = await page.locator("footer").boundingBox();
			if (!at || !above || !below) throw new Error("it isn't on the page");
			expect(at.y).toBeGreaterThanOrEqual(above.y + above.height);
			expect(at.y + at.height).toBeLessThanOrEqual(below.y);
		};
		await button(page, "Add another indexer").click();
		await clear("Web address");
		await page.keyboard.press("Tab");
		await clear("API key");
		await button(page, "Cancel").click();
		await button(page, "Add another provider").click();
		await clear("Server address");
		await button(page, "Add provider").click();
		await clear("Server address");
	});

test("the keyboard does it all", async ({ page }) => {
	await open(page);
	await box(page, "Alpha").focus();
	await page.keyboard.press("Space");
	await expect(box(page, "Alpha")).toBeChecked();
	await button(page, "Add another provider").focus();
	await page.keyboard.press("Enter");
	for (const text of ["news.example.com", "", "sam", "not for you"]) {
		if (text) await page.keyboard.type(text);
		await page.keyboard.press("Tab");
	}
	await page.keyboard.press("Enter");
	await expect(button(page, "Edit news.example.com")).toBeFocused();
	await page.keyboard.press("Tab");
	await page.keyboard.press("Enter");
	await expect(button(page, "Add another provider")).toBeFocused();
	await expect(page.getByText("news.example.com")).toHaveCount(0);
});
