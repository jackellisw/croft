import { readFileSync } from "node:fs";
import AxeBuilder from "@axe-core/playwright";
import { expect, type Page, type Route, test } from "@playwright/test";

// The answers come from the Go code, through "go test ./web -update".
const read = (name: string) =>
	JSON.parse(
		readFileSync(new URL(`${name}.json`, import.meta.url), "utf8"),
	) as Record<string, unknown>;

type Reply = { status?: number; body: unknown };

const send = (route: Route, { status = 200, body }: Reply) =>
	route.fulfill({
		status,
		contentType: "application/json",
		body: JSON.stringify(body),
	});

const no = (status: number, error: string) => ({ status, body: { error } });

/** pretend answers in place of Croft. Each list is used in order, and its last answer stays. */
async function pretend(
	page: Page,
	answers: { [path: string]: Reply[] | undefined },
) {
	const asked: { path: string; body: unknown }[] = [];
	await page.clock.setFixedTime("2026-12-21T21:32:30Z");
	await page.route("/api/*", (route) => {
		const path = new URL(route.request().url()).pathname.slice(5);
		const list = answers[path] ?? [
			path === "check" ? { body: read("fixable") } : { body: null },
		];
		const before = asked.filter((a) => a.path === path).length;
		asked.push({ path, body: route.request().postDataJSON() });
		return send(route, list[Math.min(before, list.length - 1)] as Reply);
	});
	return asked;
}

test.beforeEach(({ page }) => {
	page.on("pageerror", (e) => expect.soft(e.message).toBe(""));
	page.on("console", (m) => {
		if (m.type() === "error" && !/status of (403|409|500)/.test(m.text()))
			expect.soft(m.text()).toBe("");
	});
});

const title = (page: Page) => page.getByRole("heading", { level: 1 });
const button = (page: Page, name: string) =>
	page.getByRole("button", { name, exact: true });

test("a problem is fixed from Home, and only with the password", async ({
	page,
}) => {
	const asked = await pretend(page, {
		plan: [{ body: read("plan") }],
		approve: [
			no(403, "That isn't the Croft password. Nothing has changed."),
			{ body: read("job-running") },
		],
		job: [
			{ body: null },
			{ body: read("job-running") },
			{ body: read("job-worked") },
		],
	});
	await page.goto("/");
	await expect(
		page.getByText("You see every step before anything changes."),
	).toBeVisible();
	await button(page, "Fix this").click();

	await expect(title(page)).toHaveText(
		"Clear the dead mount, then start rclone again.",
	);
	await expect(page.getByRole("banner")).toContainText(
		"Nothing has changed yet",
	);
	expect(asked.filter((a) => a.path === "plan")).toEqual([
		{ path: "plan", body: { kind: "fix", of: "rclone/running", reads: true } },
	]);
	await expect(page.getByText("docker start rclone")).toBeHidden();
	await page.getByRole("button", { name: "Exact command" }).nth(1).click();
	await expect(page.getByText("docker start rclone")).toBeVisible();
	await expect(page.getByText("reads about 1 MB of a film")).toBeVisible();
	await expect(page.getByLabel("Croft password")).toHaveCount(0);

	await button(page, "Approve this plan").click();
	const password = page.getByLabel("Croft password");
	await expect(password).toBeFocused();
	await page.keyboard.press("Enter");
	expect(asked.some((a) => a.path === "approve")).toBe(false);

	await password.fill("a bad one");
	await page.keyboard.press("Enter");
	await expect(page.getByRole("alert")).toHaveText(
		"That isn’t the Croft password. Nothing has changed.",
	);
	await expect(password).toBeFocused();
	await expect(password).toHaveValue("");

	await password.fill("a good one");
	await button(page, "Approve and run").click();
	await expect(title(page)).toHaveText("Fixing it.");
	await expect(page.getByRole("banner")).toContainText("Step 2 of 3");
	await expect(title(page)).toHaveText("Fixed.");
	expect(asked.filter((a) => a.path === "approve").map((a) => a.body)).toEqual([
		{ plan: read("plan").id, password: "a bad one" },
		{ plan: read("plan").id, password: "a good one" },
	]);
	// This fix has no way back.
	await expect(button(page, "Put it back")).toHaveCount(0);
	await button(page, "Back to Home").click();
	await expect(title(page)).toContainText("Streamed films won’t play");
});

test("a person can leave out the part that reads a film", async ({ page }) => {
	const asked = await pretend(page, {
		plan: [
			{ body: read("plan") },
			{ body: { ...read("plan"), id: "another", reads: false } },
		],
	});
	await page.goto("/#/fix/rclone%2Frunning");
	await button(page, "Don’t read a film").click();
	await expect(page.getByText("Croft doesn’t read a film")).toBeVisible();
	expect(asked.at(-1)?.body).toEqual({
		kind: "fix",
		of: "rclone/running",
		reads: false,
	});
});

test("a plan that is out of date needs a new look", async ({ page }) => {
	const asked = await pretend(page, {
		plan: [{ body: read("plan") }],
		approve: [no(409, "your stack changed since Croft made this plan")],
	});
	await page.goto("/#/fix/rclone%2Frunning");
	await button(page, "Approve this plan").click();
	await page.getByLabel("Croft password").fill("a good one");
	await page.keyboard.press("Enter");
	await expect(page.getByRole("alert")).toHaveText(
		"Your stack changed since Croft made this plan.",
	);
	await button(page, "Make a new plan").click();
	await expect(button(page, "Approve this plan")).toBeVisible();
	expect(asked.filter((a) => a.path === "plan")).toHaveLength(2);
});

test("Croft says why it can't make a plan", async ({ page }) => {
	await pretend(page, { plan: [no(409, "nothing to undo")] });
	await page.goto("/#/undo/");
	await expect(title(page)).toHaveText("Croft can’t do this.");
	await expect(page.getByText("Nothing to undo.")).toBeVisible();
	await expect(button(page, "Approve this plan")).toHaveCount(0);
});

test("a step that fails is the break in the line", async ({ page }) => {
	await pretend(page, { job: [{ body: read("job-back") }] });
	await page.goto("/#/job");
	await expect(title(page)).toHaveText("Step 2 of 2 didn’t work.");
	await expect(
		page.getByText("Croft put back how it was.", { exact: false }),
	).toBeVisible();
	const failed = page.getByRole("listitem").filter({
		hasText: "Start container rclone",
	});
	await expect(failed).toContainText("Failed");
	await expect(button(page, "Put it back")).toHaveCount(0);
});

test("an update that worked can be put back", async ({ page }) => {
	const asked = await pretend(page, {
		job: [{ body: { ...read("job-worked"), kind: "update", can_undo: true } }],
		plan: [{ body: { ...read("plan"), kind: "undo" } }],
	});
	await page.goto("/#/job");
	await button(page, "Put it back").click();
	await expect(button(page, "Approve this plan")).toBeVisible();
	expect(asked.at(-1)?.body).toEqual({ kind: "undo", of: "", reads: false });
});

test("updates are offered one app at a time", async ({ page }) => {
	const asked = await pretend(page, {
		updates: [{ body: read("updates") }],
		plan: [no(500, "the registry didn't answer")],
	});
	await page.goto("/");
	expect(asked.some((a) => a.path === "updates")).toBe(false);
	await button(page, "Look for updates").click();
	await expect(title(page)).toHaveText("Two apps have updates.");
	await expect(page.getByText("Croft can’t update rclone.")).toBeVisible();
	await expect(
		page.getByText("Seerr and Sonarr are up to date."),
	).toBeVisible();
	await page.getByRole("button", { name: /^Radarr/ }).click();
	await expect(page.getByText("The registry didn’t answer.")).toBeVisible();
	expect(asked.at(-1)?.body).toMatchObject({ kind: "update", of: "radarr" });
	await page.goBack();
	await expect(title(page)).toHaveText("Two apps have updates.");
});

test("Home leads back to a change that is running", async ({ page }) => {
	await pretend(page, { job: [{ body: read("job-running") }] });
	await page.goto("/");
	await expect(button(page, "Fix this")).toBeVisible();
	await expect(button(page, "Look for updates")).toHaveCount(0);
	await page
		.getByRole("button", { name: "Croft is changing something" })
		.click();
	await expect(title(page)).toHaveText("Fixing it.");
});

const views: {
	name: string;
	at: string;
	answers: Parameters<typeof pretend>[1];
	before?: (page: Page) => Promise<void>;
}[] = [
	{ name: "fixable", at: "/", answers: {} },
	{ name: "plan", at: "/#/fix/a", answers: { plan: [{ body: read("plan") }] } },
	{
		name: "wrong password",
		at: "/#/fix/a",
		answers: {
			plan: [{ body: read("plan") }],
			approve: [no(403, "That isn't the Croft password. Nothing has changed.")],
		},
		before: async (page) => {
			await button(page, "Approve this plan").click();
			await page.getByLabel("Croft password").fill("a bad one");
			await page.keyboard.press("Enter");
			await expect(page.getByRole("alert")).toBeVisible();
		},
	},
	...["job-running", "job-worked", "job-back"].map((name) => ({
		name,
		at: "/#/job",
		answers: { job: [{ body: read(name) }] },
	})),
	{
		name: "updates",
		at: "/#/updates",
		answers: { updates: [{ body: read("updates") }] },
	},
];

for (const width of [320, 390, 744, 1440]) {
	for (const colorScheme of ["light", "dark"] as const) {
		for (const { name, at, answers, before } of views) {
			test(`${name} at ${width}px in ${colorScheme}`, async ({
				page,
			}, info) => {
				await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
				await page.setViewportSize({ width, height: 860 });
				await pretend(page, answers);
				await page.goto(at);
				await expect(title(page)).toBeVisible();
				await before?.(page);
				const wider = await page.evaluate(
					() => document.documentElement.scrollWidth - innerWidth,
				);
				expect(wider, "pixels past the edge of the screen").toBeLessThanOrEqual(
					0,
				);
				const { violations } = await new AxeBuilder({ page }).analyze();
				expect(violations.map((v) => `${v.id}: ${v.nodes[0]?.html}`)).toEqual(
					[],
				);
				await page.screenshot({
					path: info.outputPath("page.png"),
					fullPage: true,
				});
			});
		}
	}
}
