import { expect, type Page, test } from "@playwright/test";
import type { Settings } from "@/model";
import type { Access } from "@/work";
import { button, no, pretend, read, strict, title } from "./pretend";

// Opening Croft from other devices at home, and signing in there.

test.beforeEach(strict);

const off: Access = { on: false, address: "", problem: "" };
const on: Access = { ...off, on: true, address: "http://192.168.1.5:4747" };
const shut = no(401, "Sign in first.");
const wrong = no(403, "That isn't the Croft password.");
const working = { body: read("picture-working") };

const password = (page: Page) =>
	page.getByLabel("Croft password", { exact: true });
const toggle = (page: Page) =>
	page.getByRole("switch", { name: "Open from other devices" });
const kept = (page: Page) => page.evaluate(() => localStorage.getItem("key"));

/** keys lists the key that came with each request for a path. */
function keys(page: Page, path: string) {
	const found: (string | undefined)[] = [];
	page.on("request", (r) => {
		if (new URL(r.url()).pathname === `/api/${path}`)
			found.push(r.headers()["x-croft-key"]);
	});
	return found;
}

test("another device sees nothing until it has signed in", async ({ page }) => {
	const sent = keys(page, "picture");
	const asked = await pretend(page, {
		scope: [shut, { body: { chosen: "croft", built: true, stacks: [] } }],
		picture: [working],
		job: [shut, { body: null }],
		signin: [
			wrong,
			no(409, "That was wrong too often. Wait half a minute, then try again."),
			{ body: { key: "a-key" } },
		],
	});
	await page.goto("/#/storage");
	await expect(title(page)).toHaveText("Sign in");
	await expect(page.getByText("Croft on this server")).toBeVisible();
	await expect(page.getByRole("navigation")).toHaveCount(0);
	await expect(button(page, "Sign in")).toBeDisabled();
	await expect(password(page)).toHaveAttribute("type", "password");

	await password(page).fill("a bad one");
	await password(page).press("Enter");
	await expect(page.getByRole("alert")).toHaveText(wrong.body.error);
	await expect(password(page)).toBeFocused();
	await expect(password(page)).toHaveValue("");

	await password(page).fill("a good one");
	await button(page, "Sign in").click();
	await expect(page.getByRole("alert")).toContainText("Wait half a minute");
	await expect(password(page)).toHaveValue("a good one");
	await button(page, "Sign in").click();

	// It goes on to the page that the person opened.
	await expect(title(page)).toHaveText("Storage");
	expect(sent).toEqual(["a-key"]);
	expect(asked.filter((a) => a.path === "signin").at(-1)?.body).toEqual({
		password: "a good one",
	});
	await page.reload();
	await expect(title(page)).toHaveText("Storage");
	expect(sent).toEqual(["a-key", "a-key"]);
});

test("a session that ends takes everything off the screen", async ({
	page,
}) => {
	await pretend(page, {
		picture: [working, shut],
		signin: [{ body: { key: "a-key" } }],
	});
	await page.goto("/");
	await expect(button(page, "Check now")).toBeVisible();
	await button(page, "Check now").click();
	await expect(title(page)).toHaveText("Sign in");
	await expect(page.getByText("Radarr")).toHaveCount(0);
});

test("access goes on with the password, and off without", async ({ page }) => {
	const asked = await pretend(page, {
		access: [
			{ body: off },
			no(403, "That isn't the Croft password. Nothing has changed."),
			{ body: { key: "a-key" } },
			{ body: on },
			{ body: on },
			{ body: { key: "" } },
			{ body: off },
		],
	});
	await page.goto("/#/settings");
	await expect(toggle(page)).not.toBeChecked();
	await expect(page.getByText("Only this server can open Croft")).toBeVisible();
	await expect(button(page, "Sign out")).toHaveCount(0);

	await toggle(page).click();
	const dialog = page.getByRole("dialog");
	await expect(dialog).toContainText("The connection isn't encrypted.");
	await password(page).fill("a bad one");
	await button(page, "Turn on").click();
	await expect(page.getByRole("alert")).toContainText("Nothing has changed");
	await password(page).fill("a good one");
	await button(page, "Turn on").click();
	await expect(dialog).toHaveCount(0);
	await expect(page.getByRole("status")).toHaveText(
		`Open ${on.address} on any device at home`,
	);
	await expect(toggle(page)).toBeChecked();
	await expect(page.getByText(on.address, { exact: true })).toBeVisible();
	expect(await kept(page)).toBe("a-key");

	await toggle(page).click();
	await expect(toggle(page)).not.toBeChecked();
	await expect(button(page, "Sign out")).toHaveCount(0);
	expect(await kept(page)).toBeNull();
	expect(
		asked.flatMap((a) => (a.path === "access" && a.body ? [a.body] : [])),
	).toEqual([
		{ on: true, password: "a bad one" },
		{ on: true, password: "a good one" },
		{ on: false, password: "" },
	]);
});

test("access needs a password first", async ({ page }) => {
	await pretend(page, {
		settings: [{ body: { ...read<Settings>("settings"), password: false } }],
	});
	await page.goto("/#/settings");
	await expect(toggle(page)).toBeDisabled();
	await expect(page.getByText("Set a password first")).toBeVisible();
});

test("Croft doesn't say that others can open it when they can't", async ({
	page,
}) => {
	const problem = "Croft can't use 192.168.1.5:4747.";
	await pretend(page, { access: [{ body: { ...on, address: "", problem } }] });
	await page.goto("/#/settings");
	await expect(page.getByText(problem)).toBeVisible();
	await expect(page.getByText("can open Croft")).toHaveCount(0);
});

test("signing out leaves nothing behind", async ({ page }) => {
	await page.addInitScript(() => localStorage.setItem("key", "a-key"));
	const sent = keys(page, "signout");
	await pretend(page, {
		access: [{ body: on }],
		signout: [{ body: { key: "" } }],
	});
	await page.goto("/#/settings");
	await button(page, "Sign out").click();
	await expect(title(page)).toHaveText("Sign in");
	expect(sent).toEqual(["a-key"]);
	expect(await kept(page)).toBeNull();
});

test("a new password signs this device in again", async ({ page }) => {
	await page.addInitScript(() => localStorage.setItem("key", "an-old-key"));
	const asked = await pretend(page, {
		access: [{ body: on }],
		password: [{ body: null }],
		signin: [{ body: { key: "a-new-key" } }],
	});
	await page.goto("/#/settings");
	await button(page, "Change the Croft password").click();
	await page.getByLabel("Current password").fill("a good one");
	await page.getByLabel("New password").fill("a longer one");
	await button(page, "Save password").click();
	await expect(page.getByRole("dialog")).toHaveCount(0);
	await expect(title(page)).toHaveText("Settings");
	expect(asked.find((a) => a.path === "signin")?.body).toEqual({
		password: "a longer one",
	});
	expect(await kept(page)).toBe("a-new-key");
});
