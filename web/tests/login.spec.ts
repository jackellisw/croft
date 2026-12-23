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
const all = {
	scope: [{ body: unchosen }, { body: null }, { body: chosen }],
	plan: [{ body: plan }],
	approve: [{ body: read<Job>("job-running") }],
	job: [{ body: null }, { body: read<Job>("setup-login") }],
};

test("one login opens the apps that people use", async ({ page }) => {
	const asked = await pretend(page, all);
	await page.goto("/#/setup");
	await onTo(page, "Source");
	await page.locator("label").filter({ hasText: "Usenet" }).first().click();
	await onTo(page, "Accounts");
	// Seerr takes the login of Jellyfin, so there is only one to make.
	await expect(
		page.getByRole("heading", { name: "Your login", exact: true }),
	).toHaveCount(1);
	await button(page, "Add your login").click();
	await page.getByLabel("Name", { exact: true }).fill("sam");
	const password = page.getByLabel("New password");
	await expect(password).toHaveAttribute("type", "password");
	await password.fill("not for you");
	await button(page, "Add account").click();
	await expect(page.getByText("not for you")).toHaveCount(0);
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	const plans = asked.filter((a) => a.path === "plan");
	expect(plans.at(-1)?.body).toMatchObject({
		setup: { typed: { "login.name": "sam", "login.password": "not for you" } },
	});

	await page.getByLabel("Croft password").fill("a good one");
	await page.keyboard.press("Enter");
	await expect(title(page)).toHaveText("Your server is set up");
	// Nothing is left to do in the two apps, and there is for the others.
	await expect(page.getByRole("link", { name: "Open Radarr" })).toBeVisible();
	const left = page.getByRole("region", { name: "Left for you" });
	await expect(left.getByRole("link", { name: "Open Radarr" })).toBeVisible();
	for (const app of ["Jellyfin", "Seerr"])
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

// Plex has its accounts on its own website. Emby makes one like Jellyfin does. The app that
// brings the quality needs one too, whatever plays the films.
const choices = read<Choices>("choices");
for (const [app, logins, quality] of [
	["Plex", 0, null],
	["Plex", 1, choices.quality],
	["Emby", 1, null],
	["Emby", 1, choices.quality],
] as const)
	test(`somebody with ${app} is asked for ${logins} logins ${quality ? "with" : "without"} a quality`, async ({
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
		await expect(
			page.getByRole("heading", { name: "Your login", exact: true }),
		).toHaveCount(logins);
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
