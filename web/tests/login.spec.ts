import { expect, test } from "@playwright/test";
import type { Choices } from "@/setup";
import type { Job, Plan } from "@/work";
import {
	button,
	chosen,
	fits,
	onTo,
	pretend,
	read,
	strict,
	title,
	unchosen,
} from "./pretend";

test.beforeEach(strict);

const plan = read<Plan>("setup-login-plan");
const one = "One login for your apps";
const home = "Open on your home network";
const all = {
	scope: [{ body: unchosen }, { body: null }, { body: chosen }],
	plan: [{ body: plan }],
	approve: [{ body: read<Job>("job-running") }],
	job: [{ body: null }, { body: read<Job>("setup-login") }],
};

test("one login opens the apps that people use", async ({ page }, info) => {
	const asked = await pretend(page, all);
	await page.goto("/#/setup");
	await onTo(page, "Source");
	await page.locator("label").filter({ hasText: "Usenet" }).first().click();
	await onTo(page, "Accounts");
	// Seerr takes the login of Jellyfin, so there is only one to make.
	await expect(
		page.getByRole("heading", { name: one, exact: true }),
	).toHaveCount(1);
	// It says which apps get it, and that they open at home.
	await expect(page.getByText(/^Jellyfin, .*Radarr/)).toHaveCount(1);
	await expect(page.getByRole("switch", { name: home })).toBeChecked();
	await fits(page, info);
	await page.getByLabel("Name", { exact: true }).fill("sam");
	const password = page.getByLabel("New password");
	await expect(password).toHaveAttribute("type", "password");
	// Half a login is no use.
	await expect(
		page.getByText("Fill in both, or leave both empty."),
	).toBeVisible();
	await expect(button(page, "Continue")).toBeDisabled();
	await password.fill("not for you");
	await expect(page.getByText("not for you")).toHaveCount(0);
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	const plans = asked.filter((a) => a.path === "plan");
	expect(plans.at(-1)?.body).toMatchObject({
		setup: {
			open: true,
			typed: { "login.name": "sam", "login.password": "not for you" },
		},
	});

	await page.getByLabel("Croft password").fill("a good one");
	await page.keyboard.press("Enter");
	await expect(title(page)).toHaveText("Your server is set up");
	// Radarr has its login too now. Prowlarr still needs indexers.
	const left = page.getByRole("region", { name: "Left for you" });
	await expect(left.getByRole("link", { name: "Open Prowlarr" })).toBeVisible();
	for (const app of ["Jellyfin", "Seerr", "Radarr"])
		await expect(left.getByRole("link", { name: `Open ${app}` })).toHaveCount(
			0,
		);
	const kept = await page.evaluate(() =>
		JSON.stringify([
			location.href,
			{ ...localStorage },
			{ ...sessionStorage },
			history.state,
		]),
	);
	expect(kept).not.toContain("not for you");
	const others = asked.filter((a) => a.path !== "plan");
	expect(JSON.stringify(others)).not.toContain("not for you");
});

test("the apps can stay on the server, also with a login", async ({ page }) => {
	const asked = await pretend(page, all);
	await page.goto("/#/setup");
	await onTo(page, "Source");
	await page.locator("label").filter({ hasText: "Usenet" }).first().click();
	await onTo(page, "Accounts");
	await page.getByRole("switch", { name: home }).click();
	await page.getByLabel("Name", { exact: true }).fill("sam");
	await page.getByLabel("New password").fill("not for you");
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	expect(asked.filter((a) => a.path === "plan").at(-1)?.body).toMatchObject({
		setup: { open: false },
	});
});

// Plex has its accounts on its own website. Emby makes one like Jellyfin does. The app that
// brings the quality takes the login too, whatever plays the films.
const choices = read<Choices>("choices");
for (const [app, takes, quality] of [
	["Plex", false, null],
	["Plex", false, choices.quality],
	["Emby", true, null],
	["Emby", true, choices.quality],
] as const)
	test(`the one login ${takes ? "is" : "isn't"} for ${app}, ${quality ? "with" : "without"} a quality`, async ({
		page,
	}) => {
		await pretend(page, {
			...all,
			setup: [{ body: { ...choices, quality } }],
		});
		await page.goto("/#/setup");
		await onTo(page, "Watch");
		await page.locator("label").filter({ hasText: app }).first().click();
		await onTo(page, "Source");
		await page.locator("label").filter({ hasText: "Torrents" }).first().click();
		await onTo(page, "Accounts");
		const card = page.getByRole("heading", { name: one, exact: true });
		await expect(card).toHaveCount(1);
		const names = card.locator("xpath=following::span[1]/span[1]");
		await expect(names).toHaveText(/Radarr, /);
		const apps = (await names.textContent()) ?? "";
		expect(apps.includes(app)).toBe(takes);
		expect(apps.includes("Profilarr")).toBe(!!quality);
	});

test("somebody else was faster, and the last screen says what is left", async ({
	page,
}, info) => {
	await pretend(page, {
		job: [{ body: read<Job>("setup-login-missed") }],
	});
	await page.goto("/#/setup");
	await expect(title(page)).toHaveText("Your server is set up");
	await expect(
		page.getByText("Jellyfin has another login already"),
	).toBeVisible();
	await expect(
		page.getByRole("link", { name: "Open Jellyfin" }),
	).toHaveAttribute("href", "http://localhost:8096");
	await expect(page.getByRole("link", { name: "Open Seerr" })).toBeVisible();
	await fits(page, info);
});
