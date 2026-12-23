import { expect, type Page, test } from "@playwright/test";
import type { Choices } from "@/setup";
import {
	button,
	chosen,
	fits,
	next,
	onTo,
	pretend,
	read,
	strict,
	title,
	unchosen,
} from "./pretend";

test.beforeEach(strict);

const all = {
	scope: [{ body: unchosen }, { body: null }, { body: chosen }],
	plan: [{ body: read("setup-plan") }],
};

const pick = (page: Page, name: string) =>
	page
		.locator("label")
		.filter({ has: page.getByText(name, { exact: true }) })
		.click();
const answer = (page: Page, name: string) =>
	page.getByRole("radio", { name: new RegExp(`^${name}`) });
const steps = (page: Page) => page.locator("header li").allTextContents();

type Asked = Awaited<ReturnType<typeof pretend>>;
const setups = (asked: Asked) =>
	asked
		.filter((a) => a.path === "plan")
		.map((a) => (a.body as { setup: Record<string, unknown> }).setup);

/** walk takes films from usenet, and then goes on to a step. */
async function walk(page: Page, step: string) {
	await page.goto("/#/setup");
	await onTo(page, "Source");
	await pick(page, "Usenet");
	await onTo(page, step);
}

async function addLogin(page: Page) {
	await button(page, "Add your login").click();
	await page.getByLabel("Name", { exact: true }).fill("sam");
	await page.getByLabel("New password").fill("not for you");
	await button(page, "Add account").click();
}

/** row is the line about the quality on the last step. */
const row = (page: Page) =>
	page
		.getByRole("main")
		.locator("div")
		.filter({ has: button(page, "Change quality") })
		.last();

test("the best quality is there without a choice", async ({ page }) => {
	const asked = await pretend(page, all);
	await walk(page, "Quality");
	await expect(title(page)).toHaveText("How good should it look?");
	await expect(page.getByRole("radio")).toHaveCount(3);
	await expect(answer(page, "4K best")).toBeChecked();
	// Croft's own words, because no film is sure to have these two.
	await expect(answer(page, "4K best")).toHaveAccessibleName(
		/with Dolby Vision and Atmos if there is one About 75 GB a film$/,
	);
	await next(page);
	await expect(title(page)).toHaveText("Add your accounts");
	await addLogin(page);
	await onTo(page, "Review");
	await expect(row(page)).toContainText("4K best, with Profilarr");
	await expect(
		page.getByRole("complementary", { name: "Your setup" }),
	).toContainText("8 apps");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	// Croft adds the app for it by itself, so the page sends only the quality.
	expect(setups(asked)).toEqual([
		expect.objectContaining({
			quality: "best",
			apps: expect.not.arrayContaining(["profilarr"]),
		}),
	]);
});

test("another quality stays after going back and forward", async ({ page }) => {
	const asked = await pretend(page, all);
	await walk(page, "Quality");
	// The arrow keys work too.
	await answer(page, "4K best").focus();
	await page.keyboard.press("ArrowDown");
	await expect(answer(page, "4K lighter")).toBeChecked();
	await button(page, "Back").click();
	await expect(title(page)).toHaveText("Anything extra?");
	await next(page);
	await expect(answer(page, "4K lighter")).toBeChecked();
	await onTo(page, "Accounts");
	await addLogin(page);
	await onTo(page, "Review");
	await expect(row(page)).toContainText("4K lighter, with Profilarr");

	await button(page, "Change quality").click();
	await expect(title(page)).toHaveText("How good should it look?");
	await pick(page, "1080p");
	await onTo(page, "Review");
	await expect(row(page)).toContainText("1080p, with Profilarr");
	await expect
		.poll(() => setups(asked).map((s) => s.quality))
		.toEqual(["lighter", "small"]);
});

test("Croft promises no quality without the login that it needs", async ({
	page,
}, info) => {
	const asked = await pretend(page, all);
	await page.goto("/#/setup");
	// With Plex, no other app would ask for a login.
	await onTo(page, "Watch");
	await pick(page, "Plex");
	await walk(page, "Accounts");
	await expect(button(page, "Add your login")).toBeVisible();
	await onTo(page, "Review");
	await expect(row(page)).toContainText("4K best, but it needs your login");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	expect(setups(asked)[0]).toMatchObject({ quality: "best", typed: {} });
	await fits(page, info);
});

test("nobody is asked if no app can use the answer", async ({ page }) => {
	const asked = await pretend(page, all);
	await page.goto("/#/setup");
	expect(await steps(page)).toContain("Quality");
	await pick(page, "Films and TV");
	await pick(page, "Music");
	expect(await steps(page)).not.toContain("Quality");
	await onTo(page, "Source");
	await pick(page, "Usenet");
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	await expect(button(page, "Change quality")).toHaveCount(0);
	expect(setups(asked)[0]).not.toHaveProperty("quality");
});

test("nobody is asked if no app can bring it about", async ({ page }) => {
	const found = { ...read<Choices>("choices"), quality: null };
	const asked = await pretend(page, { ...all, setup: [{ body: found }] });
	await walk(page, "Review");
	expect(await steps(page)).not.toContain("Quality");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	expect(setups(asked)[0]).not.toHaveProperty("quality");
});
