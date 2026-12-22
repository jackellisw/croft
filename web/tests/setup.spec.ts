import { expect, type Page, test } from "@playwright/test";
import { button, fits, no, pretend, read, strict, title } from "./pretend";

test.beforeEach(strict);

const wireGuard = {
	name: "home.conf",
	mimeType: "text/plain",
	buffer: Buffer.from("[Interface]\nPrivateKey = a-secret\n"),
};

const all = {
	check: [{ body: read("nothing") }],
	setup: [{ body: read("choices") }],
	plan: [{ body: read("setup-plan") }],
	approve: [{ body: read("setup-ready") }],
	job: [{ body: null }, { body: read("setup-ready") }],
};

/** walk goes as far as one of the steps, and takes everything as it is. */
async function walk(page: Page, from: string, as: string) {
	await page.goto("/#/setup/choose");
	await page.getByRole("radio", { name: from }).click();
	await button(page, "Continue").click();
	if (as === "apps") return;
	await button(page, "Continue").click();
	if (from !== "Usenet")
		await page.getByLabel("WireGuard file").setInputFiles(wireGuard);
	if (as === "accounts") return;
	await button(page, "See the plan").click();
	await expect(button(page, "Approve this plan")).toBeVisible();
}

test("a new stack goes from Home to running apps", async ({ page }) => {
	const asked = await pretend(page, all);
	await page.goto("/");
	await button(page, "Set up a new stack").click();
	await expect(title(page)).toHaveText("How do you want to get films and TV?");
	// Nothing is chosen for the person.
	await expect(page.getByRole("radio", { checked: true })).toHaveCount(0);
	await expect(button(page, "Continue")).toBeDisabled();
	await page.getByRole("radio", { name: "Both" }).click();
	await button(page, "Continue").click();

	await expect(page.getByText("Jellyfin", { exact: false })).toBeVisible();
	await button(page, "Change: Watch").click();
	await page.getByRole("radio", { name: /^Emby/ }).click();
	await button(page, "Change: Keep files in").click();
	await page.getByLabel("Folder on your server").fill("/data/films");
	await button(page, "Continue").click();

	await expect(button(page, "See the plan")).toBeDisabled();
	await page.getByLabel("WireGuard file").setInputFiles(wireGuard);
	await expect(page.getByText("Croft has home.conf.")).toBeVisible();
	await expect(page.getByText("a-secret")).toHaveCount(0);
	// Half an account is no use, and an empty one is fine.
	await expect(page.getByLabel("Connections allowed")).toHaveValue("10");
	await page.getByLabel("Server address").fill("news.example.com");
	await expect(button(page, "See the plan")).toBeDisabled();
	await expect(page.getByText("Fill in the rest too")).toBeVisible();
	await page.getByLabel("Username").fill("sam");
	const password = page.getByLabel("Password", { exact: true });
	await expect(password).toHaveAttribute("type", "password");
	await password.fill("not for you");
	await button(page, "See the plan").click();

	await expect(title(page)).toHaveText("Here is everything Croft will create.");
	expect(asked.at(-1)?.body).toEqual({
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
			],
			typed: {
				gluetun: wireGuard.buffer.toString(),
				"usenet-provider.address": "news.example.com",
				"usenet-provider.name": "sam",
				"usenet-provider.password": "not for you",
				"usenet-provider.connections": "10",
			},
		},
	});
	await expect(page.getByText("Jellyfin on port 8096")).toBeVisible();
	await expect(page.getByText("name: croft")).toBeHidden();
	await button(page, "See the Compose file").click();
	await expect(page.getByText("name: croft")).toBeVisible();
	await button(page, "See every step").click();
	await expect(
		page.getByText("Put your WireGuard file in the settings of croft-gluetun"),
	).toBeVisible();

	await button(page, "Approve this plan").click();
	await page.getByLabel("Croft password").fill("a good one");
	await page.keyboard.press("Enter");
	await expect(title(page)).toHaveText("Your apps are running.");
	await expect(
		page.getByRole("link", { name: "http://localhost:8096" }),
	).toHaveAttribute("href", "http://localhost:8096");
	// What is left to do comes first. What Croft did is one tap away.
	const did = page.getByText("Add Radarr to Prowlarr, once both answer");
	await expect(did).toBeHidden();
	await button(page, "See what Croft did").click();
	await expect(did).toBeVisible();
});

test("usenet needs no VPN, and no file", async ({ page }) => {
	const asked = await pretend(page, all);
	await walk(page, "Usenet", "accounts");
	await expect(title(page)).toHaveText("Enter your accounts.");
	await expect(page.getByLabel("WireGuard file")).toHaveCount(0);
	await button(page, "See the plan").click();
	await expect(button(page, "Approve this plan")).toBeVisible();
	expect(asked.at(-1)?.body).toMatchObject({
		setup: {
			apps: [
				"jellyfin",
				"seerr",
				"radarr",
				"sonarr",
				"prowlarr",
				"infinidysk-v2",
			],
			typed: {},
		},
	});
});

test("Croft says what it can't enter", async ({ page }) => {
	await pretend(page, all);
	await walk(page, "Usenet", "apps");
	await button(page, "Change: Get from usenet").click();
	await page.getByRole("radio", { name: /^SABnzbd/ }).click();
	await button(page, "Continue").click();
	await expect(
		page.getByText("can’t enter your usenet provider for you yet"),
	).toBeVisible();
	await expect(page.getByLabel("Server address")).toHaveCount(0);
});

test("a person who drops the VPN hears what that means", async ({ page }) => {
	const asked = await pretend(page, all);
	await walk(page, "Torrents", "apps");
	await button(page, "Change: Hide your address").click();
	await page.getByRole("radio", { name: /^Don’t use a VPN/ }).click();
	await expect(page.getByText("Others see your home address")).toBeVisible();
	await button(page, "Continue").click();
	await button(page, "See the plan").click();
	await expect(button(page, "Approve this plan")).toBeVisible();
	expect(JSON.stringify(asked.at(-1)?.body)).not.toContain("gluetun");
});

test("the choices are still there after going back", async ({ page }) => {
	await pretend(page, {
		...all,
		plan: [no(409, "You can't make /srv/media. Choose another folder.")],
	});
	await page.goto("/#/setup/choose");
	await page.getByRole("radio", { name: "Usenet" }).click();
	await button(page, "Continue").click();
	await button(page, "Change: Get from usenet").click();
	await page.getByRole("radio", { name: /^SABnzbd/ }).click();
	await button(page, "Continue").click();
	await button(page, "See the plan").click();
	await expect(title(page)).toHaveText("Croft can’t build this yet.");
	await expect(page.getByText("Choose another folder.")).toBeVisible();
	await button(page, "Change your choices").click();
	await expect(page.getByText("SABnzbd")).toBeVisible();
	await page.goBack();
	await expect(title(page)).toHaveText("Croft can’t build this yet.");
});

test("a file that is far too big isn't read", async ({ page }) => {
	await pretend(page, all);
	await walk(page, "Torrents", "accounts");
	await page
		.getByLabel("WireGuard file")
		.setInputFiles({ ...wireGuard, buffer: Buffer.alloc(40_000) });
	await expect(page.getByRole("alert")).toHaveText(
		"This file is too big to be the right one.",
	);
	await expect(button(page, "See the plan")).toBeDisabled();
});

test("Croft doesn't build beside a stack that it built", async ({ page }) => {
	await pretend(page, {
		...all,
		setup: [
			{
				body: {
					...read("choices"),
					why: "Croft built a stack in /srv/media already.",
				},
			},
		],
	});
	await page.goto("/#/setup/apps");
	await expect(title(page)).toHaveText("Croft can’t build a stack here.");
	await expect(page.getByRole("radio")).toHaveCount(0);
});

const steps: Record<string, (page: Page) => Promise<void>> = {
	choose: async (page) => {
		await page.goto("/#/setup/choose");
		await page.getByRole("radio", { name: "Both" }).click();
	},
	apps: async (page) => {
		await walk(page, "Both", "apps");
		await button(page, "Change: Hide your address").click();
	},
	accounts: (page) => walk(page, "Both", "accounts"),
	review: (page) => walk(page, "Both", "review"),
	ready: async (page) => {
		await page.goto("/#/job");
	},
};

for (const width of [320, 390, 744, 1440]) {
	for (const colorScheme of ["light", "dark"] as const) {
		for (const [name, open] of Object.entries(steps)) {
			test(`${name} at ${width}px in ${colorScheme}`, async ({
				page,
			}, info) => {
				await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
				await page.setViewportSize({ width, height: 860 });
				await pretend(page, { ...all, job: [{ body: read("setup-ready") }] });
				await open(page);
				await expect(title(page)).toBeVisible();
				await fits(page, info);
			});
		}
	}
}
