import { expect, type Page, test } from "@playwright/test";
import type { Connected, Handoff, Owner, OwnerVisit, Picture } from "@/model";
import type { Job, Plan } from "@/work";
import {
	button,
	fits,
	no,
	pretend,
	type Reply,
	read,
	strict,
	title,
} from "./pretend";

test.beforeEach(strict);

const owner = read<Owner>("owner");
const setUp = read<Job>("setup-owner");
const running = read<Job>("job-owner-running");
const ready = read<Job>("job-owner");
const connected = read<Connected[]>("connected");
const maker = "https://app.plex.tv/auth/#!?clientID=made-up&code=made-up";

/** The usual picture, with Plex as its media server. */
const picture: Picture = JSON.parse(
	JSON.stringify(read<Picture>("picture-working"))
		.replaceAll("jellyfin", "plex")
		.replaceAll("Jellyfin", "Plex"),
);

const handOff = "Hand issue to agent";
const left =
	"Open SABnzbd at http://localhost:8080 to add your usenet provider.";

const code = (page: Page) => page.getByLabel("Or paste a claim code");

const visit = (state: OwnerVisit["state"], page?: string): Reply => ({
	body: { visit: "one", state, page },
});

type Answers = Parameters<typeof pretend>[1];

/** waiting is a new server that waits for the person to sign in. */
async function waiting(page: Page, more: Answers = {}) {
	await page
		.context()
		.route("https://app.plex.tv/**", (route) =>
			route.fulfill({ contentType: "text/html", body: "<h1>Sign in</h1>" }),
		);
	return pretend(page, {
		job: [{ body: setUp }],
		picture: [{ body: picture }],
		owner: [{ body: owner }],
		"owner/open": [visit("waiting", maker)],
		"owner/ask": [visit("waiting")],
		connected: [{ body: connected }],
		...more,
	});
}

const looks = {
	light: { scheme: "light", width: 1280, height: 900 },
	dark: { scheme: "dark", width: 1280, height: 900 },
	phone: { scheme: "light", width: 390, height: 844 },
	"dark phone": { scheme: "dark", width: 390, height: 844 },
} as const;

for (const [name, { scheme, ...size }] of Object.entries(looks))
	test.describe(`${name}`, () => {
		test.use({ colorScheme: scheme, viewport: size });

		test("the page asks for one sign-in", async ({ page }, info) => {
			await waiting(page);
			await page.goto("/#/setup");
			await expect(title(page)).toHaveText("Your apps are running");
			await expect(
				page.getByText("Sign in to Plex, and Croft connects the rest."),
			).toBeVisible();
			await expect(page.getByText("Opens Plex in a new tab")).toBeVisible();
			await expect(page.locator("main ol li")).toHaveText(
				owner.parts.map((part, i) => `${i + 1}${part}`),
			);
			await expect(button(page, "Do this later")).toBeVisible();
			// Nothing went wrong, so there is nothing to hand over.
			await expect(button(page, handOff)).toHaveCount(0);
			await fits(page, info);
		});

		for (const [state, says] of Object.entries({
			waiting: "Finish signing in to Plex in the other tab.",
			late: "That took too long. Try again, or paste a code.",
			refused: "Plex said no. Try again, or paste a code.",
			offline: "Croft can't reach Plex. Try again, or paste a code.",
			paste: "Plex gave Croft no code. Paste one instead.",
			other: "This Plex belongs to another account, so Croft left it alone.",
		}))
			test(`a sign-in that is ${state}`, async ({ page }, info) => {
				await waiting(page, {
					"owner/ask": [visit(state as OwnerVisit["state"])],
				});
				await page.goto("/#/setup");
				const opened = page.waitForEvent("popup");
				await button(page, "Sign in with Plex").click();
				await (await opened).waitForURL(maker);
				await expect(page.getByText(says)).toBeVisible();
				if (!["waiting", "other"].includes(state))
					await expect(code(page)).toBeFocused();
				await fits(page, info);
			});

		test("a code that was too old", async ({ page }, info) => {
			await waiting(page, {
				job: [
					{
						body: {
							...ready,
							worked: false,
							unfinished: true,
							more: [owner.code.late],
						},
					},
				],
			});
			await page.goto("/#/setup");
			await expect(page.getByRole("alert")).toHaveText(owner.code.late);
			await expect(page.getByText(owner.code.late)).toHaveCount(1);
			await expect(code(page)).toBeFocused();
			await expect(button(page, "Sign in with Plex")).toBeVisible();
			await expect(button(page, handOff)).toBeVisible();
			await fits(page, info);
		});

		test("Croft connects the apps", async ({ page }, info) => {
			await waiting(page, { job: [{ body: running }] });
			await page.goto("/#/setup");
			await expect(title(page)).toHaveText("Connecting your apps");
			await fits(page, info);
		});

		test("the server is ready", async ({ page }, info) => {
			await waiting(page, { job: [{ body: ready }], owner: [{ body: null }] });
			await page.goto("/#/setup");
			await expect(title(page)).toHaveText("Your server is ready");
			await expect(
				page.getByText("Croft tested every connection."),
			).toBeVisible();
			await expect(page.getByText("Films and Shows added")).toBeVisible();
			await expect(page.getByText("Ask for a film or show here")).toBeVisible();
			await expect(
				page.getByRole("link", { name: "Change language in Bazarr" }),
			).toHaveAttribute("href", /:6767\/settings\/languages$/);
			await fits(page, info);
		});

		test("something is left, and every app opens", async ({ page }, info) => {
			await waiting(page, {
				job: [{ body: { ...ready, finish: [left] } }],
				owner: [{ body: null }],
			});
			await page.goto("/#/setup");
			await expect(title(page)).toHaveText("Your server is set up");
			await expect(
				page.getByRole("region", { name: "Left for you" }).getByRole("link"),
			).toHaveText(["Open"]);
			for (const app of ["Seerr", "Plex", "Radarr", "Sonarr", "SABnzbd"])
				await expect(
					page.getByRole("link", { name: `Open ${app}` }),
				).toHaveCount(1);
			await expect(
				page.getByRole("link", { name: "Change language in Bazarr" }),
			).toBeVisible();
			await fits(page, info);
		});

		test("the same sign-in later", async ({ page }, info) => {
			await waiting(page, { job: [{ body: null }] });
			await page.goto("/");
			await page.getByRole("link", { name: "Sign in with Plex" }).click();
			await expect(title(page)).toHaveText("Finish setting up Plex");
			await fits(page, info);
		});
	});

test("one click does the rest, without a password", async ({ page }) => {
	const asked = await waiting(page, {
		job: [{ body: setUp }, { body: ready }],
		owner: [{ body: owner }, { body: null }],
		"owner/ask": [visit("waiting"), visit("offline"), visit("done")],
		plan: [{ body: read<Plan>("plan-owner") }],
		approve: [{ body: running }],
	});
	await page.goto("/#/setup");
	const opened = page.waitForEvent("popup");
	await button(page, "Sign in with Plex").click();
	const tab = await opened;
	await tab.waitForURL(maker);
	// The other page can't reach back into Croft.
	expect(await tab.evaluate(() => window.opener)).toBeNull();
	await expect(title(page)).toHaveText("Your server is ready", {
		timeout: 20_000,
	});
	const body = (path: string) => asked.find((a) => a.path === path)?.body;
	expect(body("plan")).toMatchObject({ kind: "owner" });
	expect(body("approve")).toMatchObject({
		password: "",
		typed: { visit: "one" },
	});
	await expect(page.getByLabel("Croft password")).toHaveCount(0);
});

test("a browser that opens no tab says so", async ({ page }) => {
	await waiting(page);
	await page.addInitScript(() => {
		window.open = () => null;
	});
	await page.goto("/#/setup");
	await button(page, "Sign in with Plex").click();
	await expect(page.getByText("Your browser blocked the tab.")).toBeVisible();
	await expect(
		page.getByRole("link", { name: "Open Plex's page" }),
	).toHaveAttribute("href", maker);
	await expect(code(page)).toBeFocused();
});

for (const [name, open, says] of [
	["offline", visit("offline"), "Croft can't reach Plex."],
	["changed", visit("paste"), "Plex gave Croft no code."],
	["silent", no(409, "Plex didn't answer."), "Plex didn't answer."],
] as const)
	test(`a sign-in that can't begin, ${name}`, async ({ page }) => {
		const asked = await waiting(page, { "owner/open": [open] });
		await page.goto("/#/setup");
		await button(page, "Sign in with Plex").click();
		await expect(page.getByText(says)).toBeVisible();
		await expect(code(page)).toBeFocused();
		expect(asked.filter((a) => a.path === "owner/ask")).toEqual([]);
	});

test("Croft stops asking when the person leaves", async ({ page }) => {
	const asked = await waiting(page);
	const asks = () => asked.filter((a) => a.path === "owner/ask").length;
	await page.goto("/#/setup");
	await button(page, "Sign in with Plex").click();
	await expect.poll(asks, { timeout: 10_000 }).toBeGreaterThan(0);
	await button(page, "Do this later").click();
	await expect(page.getByText("Finish setting up Plex")).toBeVisible();
	const before = asks();
	await page.waitForTimeout(3000);
	expect(asks()).toBe(before);
	// It is on the page of the app too.
	await page.goto("/#/apps/plex");
	await expect(
		page.getByRole("link", { name: "Sign in with Plex" }),
	).toHaveCount(owner.container === "plex" ? 1 : 0);
});

test("a claim code alone does the same", async ({ page }) => {
	const asked = await waiting(page, {
		plan: [{ body: read<Plan>("plan-owner") }],
		approve: [{ body: running }],
	});
	await page.goto("/#/setup");
	await expect(page.getByRole("link", { name: "Get a code" })).toHaveAttribute(
		"href",
		"https://plex.tv/claim",
	);
	await expect(page.getByText("It works for 4 minutes.")).toBeVisible();
	await expect(button(page, "Connect")).toBeDisabled();
	await code(page).fill("something else");
	await button(page, "Connect").click();
	await expect(page.getByRole("alert")).toHaveText(owner.code.wrong);
	await expect(code(page)).toBeFocused();
	expect(asked.filter((a) => a.path === "plan")).toEqual([]);
	await code(page).fill("  claim-made_up_1234 ");
	await button(page, "Connect").click();
	await expect(title(page)).toHaveText("Connecting your apps");
	expect(asked.find((a) => a.path === "approve")?.body).toMatchObject({
		password: "",
		typed: { "owner.code": "claim-made_up_1234" },
	});
	expect(asked.filter((a) => a.path.startsWith("owner/"))).toEqual([]);
});

test("after a restart, Croft asks for its password", async ({ page }, info) => {
	const plan = { ...read<Plan>("plan-owner"), granted: false };
	const asked = await waiting(page, {
		job: [{ body: null }],
		"owner/ask": [visit("done")],
		plan: [{ body: plan }],
		approve: [no(403, "That isn't the Croft password."), { body: running }],
	});
	await page.goto("/#/sign-in");
	await button(page, "Sign in with Plex").click();
	const dialog = page.getByRole("dialog");
	await expect(dialog).toContainText("Make the new Plex yours", {
		timeout: 10_000,
	});
	await fits(page, info);
	await dialog.getByLabel("Croft password").fill("a guess");
	await dialog.getByRole("button", { name: "Go on" }).click();
	await expect(dialog).toContainText("That isn't the Croft password.");
	await dialog.getByLabel("Croft password").fill("a good one");
	await dialog.getByRole("button", { name: "Go on" }).click();
	await expect(dialog).toContainText("You can close this");
	expect(
		asked.filter((a) => a.path === "approve").map((a) => a.body),
	).toMatchObject([
		{ password: "a guess", typed: { visit: "one" } },
		{ password: "a good one", typed: { visit: "one" } },
	]);
});

for (const [name, at] of [
	["in the setup", "/#/setup"],
	["later", "/#/sign-in"],
] as const)
	test(`a sign-in that failed goes to an agent, ${name}`, async ({ page }) => {
		const typed = "claim-made_up_1234";
		const failed = {
			...ready,
			worked: false,
			unfinished: true,
			more: ["Plex didn't let Croft in, and answered with HTTP status 401."],
		};
		const text = read<Handoff>("handoff-job");
		const asked = await waiting(page, {
			job: [{ body: failed }],
			handoff: [{ body: text }],
		});
		await page.goto(at);
		await expect(page.getByText("Plex didn't let Croft in")).toBeVisible();
		await code(page).fill(typed);
		await button(page, handOff).click();
		await expect(page.getByRole("dialog")).toContainText("Copy this");
		const sent = asked.filter((a) => a.path === "handoff");
		expect(sent.map((a) => a.body)).toEqual([{ job: failed.plan }]);
		expect(JSON.stringify(asked)).not.toContain(typed);
		await expect(page.getByRole("dialog")).not.toContainText(typed);
		await button(page, "Close").last().click();
		await expect(button(page, handOff)).toBeFocused();
	});

test("nobody signs in twice", async ({ page }) => {
	const asked = await waiting(page, {
		owner: [{ body: { ...owner, signed: true } }],
		plan: [{ body: read<Plan>("plan-owner") }],
		approve: [{ body: running }],
	});
	await page.goto("/#/setup");
	await button(page, "Go on").click();
	await expect(title(page)).toHaveText("Connecting your apps");
	expect(asked.filter((a) => a.path.startsWith("owner/"))).toEqual([]);
});

test("what isn't connected is never green", async ({ page }) => {
	await waiting(page, {
		job: [{ body: { ...ready, finish: [], more: [] } }],
		owner: [{ body: null }],
		connected: [
			{
				body: connected.map((c) =>
					c.app === "radarr" ? { ...c, to: ["sabnzbd"], missing: ["plex"] } : c,
				),
			},
		],
	});
	await page.goto("/#/setup");
	await expect(title(page)).toHaveText("Your server is set up");
	await expect(page.getByText("Not connected to Plex")).toBeVisible();
	await expect(page.getByText("Croft tested every connection.")).toHaveCount(0);
});
