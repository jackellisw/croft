import { expect, type Page, test } from "@playwright/test";
import type { Opening, Picture } from "@/model";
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

const found = read<Opening>("open");
const open = found.apps.map((a) => a.pack);

/** home is a stack that Croft built. Only the apps that people use open from other devices. */
function home(): Picture {
	const seen = read<Picture>("picture-working");
	const apps = seen.apps.map((a) => {
		const everywhere = ["jellyfin", "seerr"].includes(a.pack);
		return {
			...a,
			id: `croft-${a.pack}`,
			everywhere,
			at: everywhere ? "" : "127.0.0.1",
		};
	});
	const radarr = apps.find((a) => a.pack === "radarr");
	if (radarr)
		apps.push({
			...radarr,
			id: "croft-maintainerr",
			pack: "maintainerr",
			name: "Maintainerr",
			port: 6246,
		});
	return { ...seen, apps };
}

const world = (more: { [path: string]: Reply[] } = {}) => ({
	picture: [{ body: home() }],
	open: [{ body: found }],
	...more,
});

const link = (page: Page, name: string) =>
	page.getByRole("main").getByRole("link", { name, exact: true });
const only = "Opens only on the server itself";

test("a person on the server itself can open every app", async ({ page }) => {
	await pretend(page, world());
	await page.goto("/#/apps/croft-radarr");
	await expect(link(page, "Open")).toHaveAttribute(
		"href",
		"http://localhost:7878",
	);
	await expect(page.getByText(only)).toBeVisible();
	await page.goto("/#/apps/croft-jellyfin");
	await expect(title(page)).toHaveText("Jellyfin");
	await expect(link(page, "Open")).toHaveCount(1);
	await expect(page.getByText(only)).toHaveCount(0);
});

test.describe("from another device", () => {
	const server = `http://localhost:${process.env.CROFT_TEST_PORT ?? 4748}`;
	test.use({ baseURL: "http://beelink.local" });
	test.beforeEach(({ page }) =>
		page.route("http://beelink.local/**", async (route) => {
			const { pathname } = new URL(route.request().url());
			await route.fulfill({
				response: await route.fetch({ url: server + pathname }),
			});
		}),
	);

	test("no link is dead", async ({ page }, info) => {
		await pretend(page, world());
		await page.goto("/#/apps");
		await expect(title(page)).toHaveText("Apps");
		await expect(page.getByText("Server only").first()).toBeVisible();
		await expect(
			page.locator('a[href="http://beelink.local:8096"]'),
		).toHaveCount(1);
		for (const path of ["/apps", "/", "/requests", "/apps/croft-radarr"]) {
			await page.goto(`/#${path}`);
			await expect(title(page)).toBeVisible();
			const links = await page
				.locator('a[target="_blank"]')
				.evaluateAll((all) => all.map((a) => (a as HTMLAnchorElement).href));
			for (const href of links.filter((l) => /:\d+/.test(l)))
				expect(href).toMatch(/^http:\/\/beelink\.local:(8096|5055)\b/);
			expect(links.join(" ")).not.toContain("localhost");
		}
		await expect(page.getByText(only)).toBeVisible();
		await expect(link(page, "Open")).toHaveCount(0);
		await fits(page, info);
	});

	test("the last screen of a setup has no dead link either", async ({
		page,
	}, info) => {
		const job = read<Job>("setup-login");
		const connected = home().apps.map((a) => ({
			app: a.id,
			to: ["croft-prowlarr"],
			missing: [],
			added: [],
			shortcut:
				a.pack === "bazarr"
					? { say: "Change language", path: "/settings/languages" }
					: null,
		}));
		await pretend(
			page,
			world({ job: [{ body: job }], connected: [{ body: connected }] }),
		);
		await page.goto("/#/setup");
		await expect(title(page)).toHaveText("Your server is set up");
		await expect(link(page, "Open Jellyfin")).toHaveAttribute(
			"href",
			"http://beelink.local:8096",
		);
		// These two answer only on the server: one is done, and one is left for the person.
		for (const app of ["Radarr", "Prowlarr"])
			await expect(link(page, `Open ${app}`)).toHaveCount(0);
		await expect(
			page.getByRole("link", { name: "Change language" }),
		).toHaveCount(0);
		await expect(page.getByText("On the server only").first()).toBeVisible();
		for (const a of await page.locator('a[target="_blank"]').all())
			await expect(a).toHaveAttribute(
				"href",
				/^http:\/\/beelink\.local:(8096|5055)\b/,
			);
		await fits(page, info);
	});

	test("one login opens the apps of a running stack", async ({
		page,
	}, info) => {
		const plan = read<Plan>("plan-open");
		const asked = await pretend(
			page,
			world({
				plan: [{ body: plan }],
				approve: [{ body: read<Job>("job-running") }],
				job: [{ body: null }, { body: read<Job>("job-open") }],
			}),
		);
		await page.goto("/#/apps/croft-radarr");
		await button(page, "Open on my network").click();
		await expect(
			page.getByRole("heading", { name: "Open these on your home network?" }),
		).toBeVisible();
		await expect(
			page.getByText(found.apps.map((a) => a.name).join(", "), { exact: true }),
		).toHaveCount(1);
		await expect(page.getByText("They restart once")).toBeVisible();
		await expect(button(page, "See the plan")).toBeDisabled();
		await page.getByLabel("Name", { exact: true }).fill("sam");
		await page.getByLabel("New password").fill("not for you");
		await fits(page, info);
		await button(page, "See the plan").click();

		const dialog = page.getByRole("dialog");
		await expect(dialog).toContainText("Open your apps on your home network");
		await expect(dialog).toContainText("Every one asks for a login first.");
		await expect(dialog).toContainText(
			"Let your other devices at home open Radarr, Sonarr, Prowlarr, SABnzbd and Bazarr",
		);
		expect(asked.filter((a) => a.path === "plan").at(-1)?.body).toMatchObject({
			kind: "open",
			typed: { "login.name": "sam", "login.password": "not for you" },
		});
		await fits(page, info);
		await page.getByLabel("Croft password").fill("a good one");
		await button(page, "Open them").click();
		await expect(dialog).toContainText(
			read<Job>("job-open").say.replace(/\.$/, ""),
		);

		// The page has forgotten the password, and only the plan ever got it.
		const kept = await page.evaluate(() =>
			JSON.stringify([
				location.href,
				{ ...localStorage },
				{ ...sessionStorage },
				history.state,
				document.documentElement.outerHTML,
				[...document.querySelectorAll("input")].map((i) => i.value),
			]),
		);
		expect(kept).not.toContain("not for you");
		const others = asked.filter((a) => a.path !== "plan");
		expect(JSON.stringify(others)).not.toContain("not for you");
	});

	test("an app that can't take a login says why it stays", async ({
		page,
	}, info) => {
		await pretend(page, world());
		await page.goto("/#/apps/croft-maintainerr");
		await expect(page.getByText(only)).toBeVisible();
		await expect(page.getByText(found.stay[0]?.why ?? "none")).toBeVisible();
		await expect(button(page, "Open on my network")).toHaveCount(0);
		await fits(page, info);
	});

	for (const [who, answer, why] of [
		[
			"a stack that Croft didn't build",
			{ body: { why: "Croft didn't build this stack.", apps: [], stay: [] } },
			"Croft didn't build this stack.",
		],
		[
			"a stack that Croft can't read",
			no(500, "Croft can't read the Compose file."),
			"Croft can't read the Compose file.",
		],
	] as const)
		test(`${who} gets the reason, and no button`, async ({ page }) => {
			await pretend(page, world({ open: [answer] }));
			await page.goto("/#/apps/croft-radarr");
			await expect(page.getByText(only)).toBeVisible();
			await expect(page.getByText(why)).toBeVisible();
			await expect(button(page, "Open on my network")).toHaveCount(0);
			await expect(link(page, "Open")).toHaveCount(0);
		});
});

test("the plan names every app that will open", () => {
	const say = read<Plan>("plan-open")
		.steps.map((s) => s.say)
		.join(" ");
	for (const app of found.apps) expect(say).toContain(app.name);
	expect(open).not.toContain("maintainerr");
	expect(JSON.stringify(read("plan-open"))).not.toContain("a good one");
});
