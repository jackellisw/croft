import { expect, type Page, test } from "@playwright/test";
import type { Settings } from "@/model";
import type { Choices } from "@/setup";
import {
	building,
	button,
	chosen,
	no,
	pretend,
	read,
	strict,
	title,
	unchosen,
	wireGuard,
} from "./pretend";

test.beforeEach(strict);

const all = {
	scope: [{ body: unchosen }, { body: null }, { body: chosen }],
	plan: [{ body: read("setup-plan") }],
	approve: [{ body: building() }],
	job: [{ body: null }, { body: read("setup-ready") }],
};

const choice = (page: Page, name: string) =>
	page.getByText(name, { exact: true }).click();
const next = (page: Page) => button(page, "Continue").click();
const asks = (asked: { path: string; body: unknown }[]) =>
	asked.filter((a) => a.path === "plan").map((a) => a.body);

/** walk goes as far as one of the steps, and takes everything as it is. */
async function walk(
	page: Page,
	from: string,
	as: "extras" | "accounts" | "storage",
) {
	await page.goto("/#/setup");
	await next(page);
	await choice(page, from);
	await next(page);
	if (as === "extras") return;
	await next(page);
	if (as === "accounts") return;
	await button(page, "Skip the rest").click();
}

test("a new server goes from Home to running apps", async ({ page }) => {
	const asked = await pretend(page, all);
	await page.goto("/");
	await page.getByRole("link", { name: "Set up a new server" }).click();
	await expect(title(page)).toHaveText("How do you want to watch?");
	await choice(page, "Emby");
	await next(page);

	await expect(title(page)).toHaveText("Where do films come from?");
	await expect(title(page)).toBeFocused();
	// Nothing is chosen for the person.
	await expect(page.getByRole("radio", { checked: true })).toHaveCount(0);
	await expect(button(page, "Continue")).toBeDisabled();
	await choice(page, "Both");
	await next(page);

	await expect(page.getByRole("checkbox", { name: /^VPN/ })).toBeChecked();
	await next(page);

	// The VPN can't wait. Everything else can.
	await expect(button(page, "Continue")).toBeDisabled();
	await button(page, "Add your vpn").click();
	await page.getByLabel("WireGuard file").setInputFiles(wireGuard);
	await expect(page.getByText("Croft has home.conf")).toBeVisible();
	await expect(page.getByText("a-secret")).toHaveCount(0);
	// Half an account is no use, and an empty one is fine.
	await button(page, "Add your usenet provider").click();
	await expect(page.getByLabel("Connections allowed")).toHaveValue("10");
	await page.getByLabel("Server address").fill("news.example.com");
	await expect(page.getByText("Fill in the rest too")).toBeVisible();
	await expect(button(page, "Continue")).toBeDisabled();
	await page.getByLabel("Username").fill("sam");
	const password = page.getByLabel("Password", { exact: true });
	await expect(password).toHaveAttribute("type", "password");
	await password.fill("not for you");
	await button(page, "Add account").click();
	await button(page, "Skip the rest").click();

	await choice(page, "Another folder");
	await expect(button(page, "Continue")).toBeDisabled();
	await page.getByLabel("Folder", { exact: true }).fill("/data/films");
	await expect(page.getByText("/data/films/data/library")).toBeVisible();
	await next(page);

	await expect(title(page)).toHaveText("Ready to set up");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	// Nothing was chosen yet, so this chooses the new server, before anything else.
	expect(asked.filter((a) => a.path === "scope").map((a) => a.body)).toEqual([
		null,
		{ name: "croft" },
		null,
	]);
	expect(asks(asked)).toEqual([
		{
			kind: "setup",
			of: "",
			reads: false,
			setup: {
				folder: "/data/films",
				apps: [
					"emby",
					"seerr",
					"radarr",
					"sonarr",
					"prowlarr",
					"infinidysk-v2",
					"qbittorrent",
					"gluetun",
					"bazarr",
				],
				typed: {
					gluetun: wireGuard.buffer.toString(),
					"usenet-provider.address": "news.example.com",
					"usenet-provider.name": "sam",
					"usenet-provider.password": "not for you",
					"usenet-provider.connections": "10",
				},
			},
		},
	]);
	await expect(page.getByText("2 skipped, add later")).toBeVisible();
	const compose = page.getByText("name: croft");
	await expect(compose).toHaveCount(0);
	await page.getByRole("button", { name: /^Compose file/ }).click();
	await expect(compose).toBeVisible();
	// Another app may have the usual port, so Croft names each one.
	await page.getByRole("button", { name: /^Ports/ }).click();
	await expect(page.getByText("Jellyfin on port 8096")).toBeVisible();
	await button(page, "Show commands").click();
	await expect(page.getByText("docker pull").first()).toBeVisible();

	// What was typed is in no address, and nowhere in the browser.
	const kept = await page.evaluate(() =>
		JSON.stringify([
			location.href,
			{ ...localStorage },
			{ ...sessionStorage },
			history.state,
		]),
	);
	for (const secret of ["not for you", "a-secret", "sam"])
		expect(kept).not.toContain(secret);

	await page.getByLabel("Croft password").fill("a good one");
	await page.keyboard.press("Enter");
	await expect(title(page)).toHaveText("Setting up your server");
	await expect(page.getByText("You can close this page.")).toBeVisible();
	await expect(title(page)).toHaveText("Your server is set up");
	await expect(page.getByRole("link", { name: "Open Seerr" })).toHaveAttribute(
		"href",
		"http://localhost:5055",
	);
	await expect(page.getByText("http://")).toHaveCount(0);
	// How to do it is one tap away.
	await button(page, "What to do there").first().click();
	await expect(page.getByText("/data/library/films")).toBeVisible();
	await button(page, "Go to Home").click();
	await expect(page.getByRole("main")).toContainText("apps on this server");
});

test("the password is chosen here, if there is none yet", async ({ page }) => {
	const settings = read<Settings>("settings");
	const asked = await pretend(page, {
		...all,
		scope: [{ body: { ...chosen, built: false } }],
		settings: [{ body: { ...settings, password: false } }, { body: settings }],
	});
	await walk(page, "Usenet", "storage");
	await next(page);
	const set = button(page, "Set up my server");
	await expect(set).toBeDisabled();
	await page.getByLabel("Choose a Croft password").fill("long enough");
	await set.click();
	await expect(title(page)).toHaveText("Setting up your server");
	expect(asked.find((a) => a.path === "password")?.body).toEqual({
		current: "",
		next: "long enough",
	});
	expect(asked.find((a) => a.path === "approve")?.body).toMatchObject({
		password: "long enough",
	});
});

test("usenet needs no VPN, and no file", async ({ page }) => {
	const asked = await pretend(page, all);
	await walk(page, "Usenet", "extras");
	await expect(page.getByText("VPN for torrents")).toHaveCount(0);
	await next(page);
	await expect(button(page, "Add your vpn")).toHaveCount(0);
	await button(page, "Skip the rest").click();
	await next(page);
	await expect(page.getByText("What Croft will do")).toBeVisible();
	expect(asks(asked).at(-1)).toMatchObject({
		setup: {
			apps: [
				"jellyfin",
				"seerr",
				"radarr",
				"sonarr",
				"prowlarr",
				"infinidysk-v2",
				"bazarr",
			],
			typed: {},
		},
	});
});

test("Croft says what it can't enter", async ({ page }) => {
	await pretend(page, all);
	await walk(page, "Usenet", "extras");
	await choice(page, "Stream from usenet");
	await expect(
		page.getByText("SABnzbd saves films on your disk"),
	).toBeVisible();
	await next(page);
	await expect(page.getByText("You add your usenet provider")).toBeVisible();
	await expect(button(page, "Add your usenet provider")).toHaveCount(0);
});

test("a person who drops the VPN hears what that means", async ({ page }) => {
	const asked = await pretend(page, all);
	await walk(page, "Torrents", "extras");
	await choice(page, "VPN for torrents");
	await expect(page.getByText("see your home address")).toBeVisible();
	await next(page);
	await next(page);
	await next(page);
	await expect(page.getByText("What Croft will do")).toBeVisible();
	expect(JSON.stringify(asks(asked))).not.toContain("gluetun");
});

test("the choices are still there after going back", async ({ page }) => {
	const asked = await pretend(page, {
		...all,
		plan: [no(409, "You can't make /srv/media. Choose another folder.")],
	});
	await walk(page, "Usenet", "storage");
	await next(page);
	await expect(page.getByText("Croft can't build this yet")).toBeVisible();
	await expect(page.getByText("Choose another folder.")).toBeVisible();
	await expect(button(page, "Set up my server")).toBeDisabled();
	await button(page, "Change films from").click();
	await expect(page.getByRole("radio", { name: /^Usenet/ })).toBeChecked();
	// The browser's own back button does the same.
	await page.goBack();
	await expect(title(page)).toHaveText("Ready to set up");
	await button(page, "Back").click();
	await expect(title(page)).toHaveText("Where should it live?");
	expect(asked.some((a) => a.path === "approve")).toBe(false);
});

test("a file that is far too big isn't read", async ({ page }) => {
	await pretend(page, all);
	await walk(page, "Torrents", "accounts");
	await button(page, "Add your vpn").click();
	await page
		.getByLabel("WireGuard file")
		.setInputFiles({ ...wireGuard, buffer: Buffer.alloc(40_000) });
	await expect(page.getByRole("alert")).toHaveText(
		"This file is too big to be the right one.",
	);
	await expect(button(page, "Continue")).toBeDisabled();
});

test("Croft says why it can't build a server here", async ({ page }) => {
	const why = "Croft built a stack in /srv/media already.";
	await pretend(page, {
		...all,
		setup: [{ body: { ...read<Choices>("choices"), why } }],
	});
	await page.goto("/#/setup");
	await expect(
		page.getByRole("heading", { name: "Croft can't build a new server here" }),
	).toBeVisible();
	await expect(page.getByText(why)).toBeVisible();
	await expect(page.getByRole("radio")).toHaveCount(0);
});

test("a setup that fails says how far it got, and can be tried again", async ({
	page,
}) => {
	const job = building();
	await pretend(page, {
		...all,
		approve: [
			{
				body: {
					...job,
					running: false,
					say: "Step 14 of 27 didn't work. Port 8096 is taken.",
					steps: job.steps.map((s) =>
						s.state === "now" ? { ...s, state: "failed" } : s,
					),
				},
			},
		],
	});
	await walk(page, "Usenet", "storage");
	await next(page);
	await page.getByLabel("Croft password").fill("a good one");
	await page.keyboard.press("Enter");
	await expect(title(page)).toHaveText("Step 14 of 27 didn't work");
	await expect(page.getByText("Port 8096 is taken.")).toBeVisible();
	await button(page, "Try again").click();
	await expect(title(page)).toHaveText("Ready to set up");
	await expect(page.getByLabel("Croft password")).toHaveValue("");
});

test("a setup that is running is there again after a reload", async ({
	page,
}) => {
	await pretend(page, { ...all, job: [{ body: building() }] });
	await page.goto("/");
	await button(page, "See progress").click();
	await expect(page.getByText("Start them")).toBeVisible();
	await page.goto("/#/setup");
	await expect(title(page)).toHaveText("Setting up your server");
});
