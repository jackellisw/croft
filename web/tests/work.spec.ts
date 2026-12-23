import { expect, type Page, test } from "@playwright/test";
import type { Event, Journey, Picture, Settings, Update } from "@/model";
import type { Plan } from "@/work";
import { button, chosen, no, pretend, read, strict, title } from "./pretend";

// Plans and what becomes of them: fixes, updates, restarts and undoing.

test.beforeEach(strict);

const broken = read<Picture>("picture-broken");
const working = read<Picture>("picture-working");
const plan = read<Plan>("plan");
const settings = read<Settings>("settings");
const problem = broken.problems.find((p) => p.action?.kind === "fix");
const wrong = no(403, "That isn't the Croft password. Nothing has changed.");

const dialog = (page: Page) => page.getByRole("dialog");
const heading = (page: Page) => dialog(page).getByRole("heading").first();
const password = (page: Page) => page.getByLabel("Croft password");
type Asked = Awaited<ReturnType<typeof pretend>>;
const bodies = (asked: Asked, path: string) =>
	asked.filter((a) => a.path === path).map((a) => a.body);

const start = async (page: Page, answers: Parameters<typeof pretend>[1]) => {
	const asked = await pretend(page, {
		picture: [{ body: broken }],
		...answers,
	});
	await page.goto("/");
	return asked;
};

test("a problem is fixed from Home, and only with the password", async ({
	page,
}) => {
	const asked = await start(page, {
		picture: [{ body: broken }, { body: working }],
		approve: [wrong, { body: read("job-running") }],
		job: [
			{ body: null },
			{ body: read("job-running") },
			{ body: read("job-worked") },
		],
	});
	await button(page, "Fix it").click();
	await expect(heading(page)).toHaveText(
		"Clear the dead mount, then start rclone again",
	);
	expect(bodies(asked, "plan")).toEqual([
		{ kind: "fix", of: problem?.id, reads: true },
	]);
	const command = dialog(page).getByText("docker start rclone");
	await expect(command).toHaveCount(0);
	await button(page, "Show commands").click();
	await expect(command).toBeVisible();
	await expect(dialog(page)).toContainText("Can't be undone");
	await expect(dialog(page)).toContainText("Reads about 1 MB");

	const fix = dialog(page).getByRole("button", { name: "Fix it" });
	await expect(fix).toBeDisabled();
	await expect(password(page)).toHaveAttribute("type", "password");
	await password(page).press("Enter");
	expect(bodies(asked, "approve")).toEqual([]);

	await password(page).fill("a bad one");
	await page.keyboard.press("Enter");
	await expect(page.getByRole("alert")).toHaveText(
		"That isn't the Croft password. Nothing has changed.",
	);
	await expect(password(page)).toBeFocused();
	await expect(password(page)).toHaveValue("");

	await password(page).fill("a good one");
	await fix.click();
	await expect(dialog(page)).toContainText("Croft carries on");
	await expect(heading(page)).toHaveText("Fixed");
	expect(bodies(asked, "approve")).toEqual([
		{ plan: plan.id, password: "a bad one" },
		{ plan: plan.id, password: "a good one" },
	]);
	// This fix has no way back.
	await expect(button(page, "Undo")).toHaveCount(0);
	await button(page, "Done").click();
	// Croft has looked again by now.
	await expect(title(page)).toHaveText(working.headline);
	expect(page.url()).not.toContain("good");
	const kept = await page.evaluate(() =>
		JSON.stringify([{ ...localStorage }, { ...sessionStorage }]),
	);
	expect(kept).not.toContain("good");
});

test("a person can leave out the part that reads a film", async ({ page }) => {
	const asked = await start(page, {
		plan: [{ body: plan }, { body: { ...plan, id: "another", reads: false } }],
	});
	await button(page, "Fix it").click();
	const film = page.getByRole("switch", { name: "Test a film at the end" });
	await expect(film).toBeChecked();
	await film.click();
	await expect(film).not.toBeChecked();
	await expect(dialog(page)).toContainText("won't know whether films play");
	expect(bodies(asked, "plan").at(-1)).toEqual({
		kind: "fix",
		of: problem?.id,
		reads: false,
	});
});

test("a plan that is out of date needs a new look", async ({ page }) => {
	const asked = await start(page, {
		approve: [no(409, "your stack changed since Croft made this plan")],
	});
	await button(page, "Fix it").click();
	await password(page).fill("a good one");
	await page.keyboard.press("Enter");
	await expect(page.getByRole("alert")).toHaveText(
		"Your stack changed since Croft made this plan.",
	);
	await button(page, "Make a new plan").click();
	await expect(page.getByRole("alert")).toHaveCount(0);
	await expect(password(page)).toBeVisible();
	expect(bodies(asked, "plan")).toHaveLength(2);
});

test("Croft says why it can't make a plan", async ({ page }) => {
	await start(page, { plan: [no(409, "the image of rclone is gone")] });
	await button(page, "Fix it").click();
	await expect(heading(page)).toHaveText("Croft can't do this");
	await expect(dialog(page)).toContainText("The image of rclone is gone.");
	await expect(password(page)).toHaveCount(0);
});

test("the first change asks for a new password, and goes on", async ({
	page,
}) => {
	const asked = await start(page, {
		settings: [{ body: { ...settings, password: false } }, { body: settings }],
		approve: [{ body: read("job-worked") }],
	});
	await button(page, "Fix it").click();
	const choose = page.getByLabel("Choose a Croft password");
	const fix = dialog(page).getByRole("button", { name: "Fix it" });
	await choose.fill("short");
	await expect(fix).toBeDisabled();
	await choose.fill("long enough");
	await fix.click();
	await expect(heading(page)).toHaveText("Fixed");
	expect(bodies(asked, "password")).toEqual([
		{ current: "", next: "long enough" },
	]);
	expect(bodies(asked, "approve")).toEqual([
		{ plan: plan.id, password: "long enough" },
	]);
});

test("a step that fails says so, and what Croft put back", async ({ page }) => {
	await start(page, { approve: [{ body: read("job-back") }] });
	await button(page, "Fix it").click();
	await password(page).fill("a good one");
	await page.keyboard.press("Enter");
	await expect(heading(page)).toContainText("Step 2 of 2 didn't work");
	await expect(dialog(page)).toContainText("Croft put back how it was.");
	const failed = dialog(page).getByRole("listitem").filter({
		hasText: "Start rclone",
	});
	await expect(failed).toContainText("Failed");
	await expect(button(page, "Undo")).toHaveCount(0);
});

test("a change that has a way back can be undone from Activity", async ({
	page,
}) => {
	const [newest, ...older] = read<Event[]>("activity");
	const asked = await start(page, {
		plan: [{ body: { ...plan, kind: "undo" } }],
	});
	await page.goto(`/#/activity?pick=${newest?.id}`);
	await expect(title(page)).toHaveText("Activity");
	await expect(button(page, "Undo")).toHaveCount(1);
	await button(page, "Undo").click();
	await expect(password(page)).toBeVisible();
	expect(bodies(asked, "plan")).toEqual([
		{ kind: "undo", of: "", reads: false },
	]);
	await page.keyboard.press("Escape");
	await page.goto(`/#/activity?pick=${older[0]?.id}`);
	await expect(
		page.getByRole("heading", { name: "Restart Jellyfin" }),
	).toBeVisible();
	await expect(button(page, "Undo")).toHaveCount(0);
});

test("updates are offered one app at a time", async ({ page }) => {
	const updates = read<Update[]>("updates");
	const asked = await start(page, {
		plan: [no(500, "the registry didn't answer")],
	});
	await page.goto("/#/apps");
	for (const u of updates)
		await expect(button(page, `Update ${u.app}`)).toHaveCount(u.newer ? 1 : 0);
	await button(page, "Update Radarr").click();
	await expect(dialog(page)).toContainText("The registry didn't answer.");
	expect(bodies(asked, "plan").at(-1)).toMatchObject({
		kind: "update",
		of: "radarr",
	});
	await page.keyboard.press("Escape");
	// An app that Croft can't update says why on its own page.
	const refused = updates.find((u) => u.why);
	await page.goto(`/#/apps/${refused?.container}`);
	await expect(page.getByText(refused?.why ?? "")).toBeVisible();
});

test("an app is restarted from its own page, if that does no harm", async ({
	page,
}) => {
	const asked = await start(page, { picture: [{ body: working }] });
	await page.goto("/#/apps/radarr");
	await button(page, "Restart").click();
	await expect(password(page)).toBeVisible();
	expect(bodies(asked, "plan")).toEqual([
		expect.objectContaining({ kind: "restart", of: "radarr" }),
	]);
	await page.keyboard.press("Escape");
	// Radarr would lose its films now, because the mount below it is dead.
	await start(page, {});
	await page.goto("/#/apps/radarr");
	await page.reload();
	await expect(title(page)).toHaveText("Radarr");
	await expect(button(page, "Restart")).toHaveCount(0);
});

const without = (id: string): Picture => ({
	...working,
	apps: working.apps.filter((a) => a.id !== id),
});

test("an app that downloads finishes first, unless it has to go now", async ({
	page,
}) => {
	const asked = await start(page, {
		picture: [{ body: working }, { body: without("sabnzbd") }],
		plan: [{ body: read("plan-finish") }, { body: read("plan-remove") }],
		approve: [{ body: read("job-removed") }],
	});
	await page.goto("/#/apps/sabnzbd");
	await button(page, "Remove").click();
	await expect(heading(page)).toHaveText("Remove SABnzbd");
	const steps = dialog(page).getByRole("listitem");
	await expect(page.getByLabel("Let it finish first")).toBeChecked();
	await expect(steps).toHaveText([/Send nothing new to SABnzbd/, /Check/]);
	await expect(button(page, "Stop new downloads")).toBeDisabled();

	await page.getByText("Remove it now").click();
	await expect(steps).toHaveText([
		/Take SABnzbd out of the apps that use it/,
		/Stop SABnzbd and remove it/,
		/Check/,
	]);
	await expect(dialog(page)).toContainText("Stay in your stack's folder");
	expect(bodies(asked, "plan")).toEqual([
		{ kind: "remove", of: "sabnzbd", reads: false, now: false },
		{ kind: "remove", of: "sabnzbd", reads: false, now: true },
	]);
	await button(page, "Show commands").click();
	await expect(dialog(page)).toContainText("Remove SABnzbd from Radarr");
	await expect(dialog(page)).toContainText("not with yours");

	await password(page).fill("a good one");
	await dialog(page).getByRole("button", { name: "Remove" }).click();
	await expect(heading(page)).toHaveText("SABnzbd is gone");
	const { id } = read<Plan>("plan-remove");
	expect(bodies(asked, "approve")).toEqual([
		{ plan: id, password: "a good one" },
	]);
	await button(page, "Done").click();
	await expect(title(page)).toHaveText("Apps");
});

test("an app that finishes first stays for now", async ({ page }) => {
	await start(page, {
		picture: [{ body: working }],
		plan: [{ body: read("plan-finish") }],
		approve: [{ body: read("job-finishes") }],
	});
	await page.goto("/#/apps/sabnzbd");
	await button(page, "Remove").click();
	await password(page).fill("a good one");
	await button(page, "Stop new downloads").click();
	await expect(heading(page)).toHaveText("SABnzbd gets nothing new");
	await button(page, "Done").click();
	await expect(title(page)).toHaveText("SABnzbd");
});

test("the button waits for the plan that the person picked", async ({
	page,
}) => {
	const asked = await start(page, {
		picture: [{ body: working }],
		// The second answer is still the first plan.
		plan: [{ body: read("plan-finish") }],
	});
	await page.goto("/#/apps/sabnzbd");
	await button(page, "Remove").click();
	await password(page).fill("a good one");
	await expect(button(page, "Stop new downloads")).toBeEnabled();
	await page.getByText("Remove it now").click();
	await expect(button(page, "Stop new downloads")).toBeDisabled();
	await password(page).press("Enter");
	expect(bodies(asked, "approve")).toEqual([]);
});

test("Croft says why an app has to stay", async ({ page }) => {
	const why = "Radarr and Sonarr can't work without Prowlarr.";
	await start(page, { picture: [{ body: working }], plan: [no(409, why)] });
	await page.goto("/#/apps/prowlarr");
	await button(page, "Remove").click();
	await expect(heading(page)).toHaveText("Croft can't do this");
	await expect(dialog(page)).toContainText(why);
});

test("Croft removes nothing from a stack that it didn't build", async ({
	page,
}) => {
	await start(page, {
		picture: [{ body: working }],
		scope: [{ body: { ...chosen, built: false } }],
	});
	await page.goto("/#/apps/sabnzbd");
	await expect(button(page, "Restart")).toBeVisible();
	await expect(button(page, "Remove")).toHaveCount(0);
});

test("every page leads back to a change that is running", async ({ page }) => {
	const asked = await start(page, {
		job: [
			{ body: read("job-running") },
			{ body: read("job-running") },
			no(500, "the disk is slow"),
			{ body: read("job-worked") },
		],
	});
	await page.goto("/#/storage");
	await expect(page.getByText("Croft is changing something")).toBeVisible();
	await button(page, "See progress").click();
	await expect(heading(page)).toHaveText("Fixed", { timeout: 8000 });
	// The page stops asking once the change is done.
	const count = bodies(asked, "job").length;
	await page.clock.runFor(10_000);
	expect(bodies(asked, "job")).toHaveLength(count);
	await button(page, "Done").click();
	await expect(page.getByText("Croft is changing something")).toHaveCount(0);
});

test("the Croft password is changed in Settings", async ({ page }) => {
	const asked = await start(page, { password: [wrong, { body: null }] });
	await page.goto("/#/settings");
	await button(page, "Change the Croft password").click();
	await page.getByLabel("Current password").fill("a bad one");
	await page.getByLabel("New password").fill("a longer one");
	await button(page, "Save password").click();
	await expect(page.getByRole("alert")).toContainText("Nothing has changed");
	await page.getByLabel("Current password").fill("a good one");
	await button(page, "Save password").click();
	await expect(dialog(page)).toHaveCount(0);
	expect(bodies(asked, "password").at(-1)).toEqual({
		current: "a good one",
		next: "a longer one",
	});
});

const stuck = read<Journey>("request-stuck");
const bunny = "/#/requests?pick=film%2FBig+Buck+Bunny+%282008%29";
const searching = {
	plan: [{ body: read("plan-search") }],
	approve: [{ body: read("job-searched") }],
	job: [{ body: null }, { body: read("job-searched") }],
};

test("a search starts again from a request, and only with the password", async ({
	page,
}) => {
	const asked = await pretend(page, {
		...searching,
		picture: [{ body: working }],
		approve: [wrong, ...searching.approve],
	});
	await page.goto(bunny);
	await expect(page.getByRole("link", { name: "Open Radarr" })).toBeVisible();
	await button(page, "Search again").click();
	await expect(heading(page)).toHaveText(
		"Search again for Big Buck Bunny (2008)",
	);
	expect(bodies(asked, "plan")).toEqual([
		{ kind: "search", of: stuck.search, reads: false },
	]);
	await expect(dialog(page)).toContainText("daily limit at your search sites");
	await expect(dialog(page)).toContainText("can start a download");
	await expect(dialog(page)).toContainText("Can't be undone");
	await button(page, "Show commands").click();
	await expect(dialog(page)).toContainText("MoviesSearch");

	const search = dialog(page).getByRole("button", { name: "Search" });
	await expect(search).toBeDisabled();
	await password(page).fill("a bad one");
	await search.click();
	await expect(page.getByRole("alert")).toContainText("Nothing has changed");
	await password(page).fill("a good one");
	await search.click();

	// The app took the search, which isn't the same as finding something.
	await expect(dialog(page)).toContainText("Radarr took the search");
	await expect(dialog(page)).toContainText("doesn't know yet");
	await expect(dialog(page).locator(".lucide-circle-check")).toHaveCount(0);
	await expect(button(page, "Undo")).toHaveCount(0);
	expect(bodies(asked, "approve")).toHaveLength(2);
	await button(page, "Done").click();
	await expect(button(page, "Search again")).toBeVisible();
});

test("the page looks once more, half a minute after a search", async ({
	page,
}) => {
	const { search: _, ...found } = read<Journey>("request-ready");
	let done = false;
	const asked = await pretend(page, {
		...searching,
		picture: [{ body: working }],
	});
	await page.route("/api/request", (route) =>
		route.fulfill({ json: done ? { ...found, search: "" } : stuck }),
	);
	await page.goto(bunny);
	await button(page, "Search again").click();
	await password(page).fill("a good one");
	await page.keyboard.press("Enter");
	await button(page, "Done").click();
	await expect(button(page, "Search again")).toBeVisible();
	done = true;
	await page.clock.runFor(31_000);
	await expect(button(page, "Search again")).toHaveCount(0);
	// Croft looks again, and searches only once.
	expect(bodies(asked, "approve")).toHaveLength(1);
});

test("a failed download gets a button only if a new search helps", async ({
	page,
}) => {
	const failed = read<Journey>("request-failed");
	const asked = await pretend(page, {
		...searching,
		picture: [{ body: working }],
		request: [{ body: { ...failed, search: "radarr/3" } }, { body: failed }],
	});
	await page.goto("/#/requests?pick=film%2FCosmos+Laundromat+%282015%29");
	await button(page, "Try again").click();
	await expect(password(page)).toBeVisible();
	expect(bodies(asked, "plan")).toEqual([
		{ kind: "search", of: "radarr/3", reads: false },
	]);
	await page.keyboard.press("Escape");
	await expect(dialog(page)).toHaveCount(0);
	await page.goto("/#/requests?pick=film%2FSintel+%282010%29");
	await expect(page.getByRole("link", { name: "Open Radarr" })).toBeVisible();
	await expect(button(page, "Try again")).toHaveCount(0);
	await expect(button(page, "Search again")).toHaveCount(0);
});

test("a search that Croft can't plan says why", async ({ page }) => {
	const why = "Radarr doesn't have this film any more.";
	await pretend(page, {
		picture: [{ body: working }],
		plan: [no(409, why)],
	});
	await page.goto(bunny);
	await button(page, "Search again").click();
	await expect(dialog(page)).toContainText(why);
	await expect(password(page)).toHaveCount(0);
});
