import { expect, type Page, test } from "@playwright/test";
import type { Picture, Try } from "@/model";
import type { Job, Plan } from "@/work";
import { button, no, pretend, read, strict, title } from "./pretend";

// Another media server next to the one that is there: before, during and after.

test.beforeEach(strict);

const before = () => read<Try>("try");
const on = () => read<Try>("try-on");
const ready = () => read<Try>("try-ready");
const main = () => read<Try>("try-main");

const dialog = (page: Page) => page.getByRole("dialog");
const password = (page: Page) => page.getByLabel("Croft password");
const cell = (page: Page, what: string, at: number) =>
	page
		.getByRole("row")
		.filter({ has: page.getByRole("rowheader", { name: what }) })
		.getByRole("cell")
		.nth(at);
const says = async (page: Page, lines: string[]) => {
	for (const line of lines)
		await expect(dialog(page).getByText(line, { exact: true })).toBeVisible();
};

/** first is a job that is on its first step. */
const first = (name: string): Job => {
	const job = read<Job>(name);
	return {
		...job,
		running: true,
		worked: false,
		say: "",
		finish: [],
		steps: job.steps.map((s, i) => ({ ...s, state: i ? "todo" : "now" })),
	};
};

test("the app page offers the others", async ({ page }) => {
	await pretend(page, { try: [{ body: before() }] });
	await page.goto("/#/apps/jellyfin");
	const section = page.locator("section", { hasText: "Try another one" });
	await expect(section).toContainText("On almost every TV, needs an account");
	await section.getByRole("link", { name: "Try Plex" }).click();
	await expect(title(page)).toHaveText("Try Plex");
	await expect(page.getByText("Jellyfin stays as it is.")).toBeVisible();
	await expect(
		page.getByText("Everyone signs in with a Plex account"),
	).toBeVisible();
	const person = (name: string) =>
		page.getByRole("listitem").filter({ hasText: name });
	await expect(person("Comes along")).toContainText("sam");
	await expect(person("Robin")).toContainText("Croft can't copy this yet");
});

test("only a media server has the others on its page", async ({ page }) => {
	const asked = await pretend(page, { try: [{ body: before() }] });
	await page.goto("/#/apps/radarr");
	await expect(title(page)).toHaveText("Radarr");
	await page.waitForLoadState("networkidle");
	await expect(page.getByText("Try another one")).toHaveCount(0);
	expect(asked.map((a) => a.path)).not.toContain("try");
});

test("a stack that Croft didn't build says why", async ({ page }) => {
	await pretend(page, { try: [{ body: read("try-refused") }] });
	await page.goto("/#/apps/jellyfin");
	const section = page.locator("section", { hasText: "Try another one" });
	await expect(section).toContainText(
		"Croft can do this only in a stack that it built.",
	);
	await expect(section.getByRole("link")).toHaveCount(0);
	await page.goto("/#/try/plex");
	await expect(title(page)).toHaveText("Croft can't do this here");
});

test("a missing key can be added first", async ({ page }) => {
	await pretend(page, {
		try: [{ body: read("try-keyless") }, { body: before() }],
		key: [{ body: null }],
	});
	await page.goto("/#/apps/jellyfin");
	await button(page, "Add key").click();
	await dialog(page).getByLabel("API key").fill("made-up");
	await button(page, "Save key").click();
	await expect(page.getByRole("link", { name: "Try Plex" })).toBeVisible();
});

test("a trial starts with a code, a login and the password", async ({
	page,
}) => {
	const plan = read<Plan>("plan-try");
	const asked = await pretend(page, {
		try: [{ body: before() }, { body: on() }],
		plan: [{ body: plan }],
		approve: [
			no(409, "that isn't a code from Plex"),
			{ body: first("job-try") },
		],
		job: [{ body: null }, { body: read("job-try-waiting") }],
	});
	await page.goto("/#/try/plex");
	await button(page, "Try Plex").click();
	await expect(dialog(page).getByRole("heading")).toHaveText(
		"Try Plex next to Jellyfin",
	);
	await says(page, [
		"Nobody notices until you tell them.",
		"Start Plex with the same library",
		"Tell Radarr and Sonarr about Plex",
		"Read the watch history of Jellyfin with WatchState",
		"Let Plex look through the library",
		"Copy the watch history to Plex",
		"A little is read from each streamed film",
		"Stop trying. Jellyfin stays as it is.",
	]);
	const yes = dialog(page).getByRole("button", { name: "Try Plex" });
	await password(page).fill("a good one");
	await expect(yes).toBeDisabled();
	await page.getByLabel("Name for the new login").fill("sam");
	await page.getByLabel("Password for the new login").fill("made-up-password");
	const code = page.getByLabel("Code from Plex");
	await expect(code).toHaveAttribute("type", "password");
	await expect(
		dialog(page).getByRole("link", { name: "Get a code" }),
	).toHaveAttribute("href", "https://plex.tv/claim");
	await code.fill("wrong");
	await yes.click();
	await expect(dialog(page).getByRole("alert")).toHaveText(
		"That isn't a code from Plex.",
	);
	// What was typed is still there, so only the code changes.
	await code.fill("claim-made-up");
	await yes.click();
	await expect(dialog(page)).toContainText("Croft carries on");
	expect(asked.filter((a) => a.path === "approve").at(-1)?.body).toEqual({
		plan: plan.id,
		password: "a good one",
		typed: {
			"login.name": "sam",
			"login.password": "made-up-password",
			code: "claim-made-up",
		},
	});
	await expect(dialog(page)).toContainText("Waiting for Plex to look through");
	await dialog(page).getByRole("button", { name: "Close" }).click();
	await expect(page).toHaveURL(/#\/try\/plex\/on$/);
	await expect(title(page)).toHaveText("You're trying Plex");
	await expect(page.getByText("Still finding your films")).toBeVisible();
});

test("a code that was too late says so", async ({ page }) => {
	const job = read<Job>("job-try");
	await pretend(page, {
		try: [{ body: before() }],
		plan: [{ body: read("plan-try") }],
		job: [{ body: null }],
		approve: [
			{
				body: {
					...job,
					worked: false,
					say: "Plex didn't take the code. It works for only 4 minutes, so get a new one and try again. Croft put back how it was.",
					finish: [],
				},
			},
		],
	});
	await page.goto("/#/try/plex");
	await button(page, "Try Plex").click();
	await page.getByLabel("Name for the new login").fill("sam");
	await page.getByLabel("Password for the new login").fill("made-up-password");
	await page.getByLabel("Code from Plex").fill("claim-made-up");
	await password(page).fill("a good one");
	await dialog(page).getByRole("button", { name: "Try Plex" }).click();
	await expect(dialog(page).getByRole("heading")).toHaveText(
		"Plex didn't take the code",
	);
	await button(page, "Done").click();
	await expect(page).toHaveURL(/#\/try\/plex$/);
});

test("Home leads to the trial for as long as it runs", async ({ page }) => {
	await pretend(page, { try: [{ body: on() }] });
	await page.goto("/");
	await expect(page.getByText("212 of 340 titles found")).toBeVisible();
	await page.getByRole("link", { name: "You're trying Plex" }).click();
	await expect(title(page)).toHaveText("You're trying Plex");
	for (const body of [before(), main()]) {
		await page.unrouteAll();
		await pretend(page, { try: [{ body }] });
		await page.goto("/");
		await page.reload();
		await expect(page.getByText("How films reach your TV")).toBeVisible();
		await page.waitForLoadState("networkidle");
		await expect(page.getByText("You're trying")).toHaveCount(0);
	}
});

// Nothing is good unless Croft checked it.
test("side by side shows only what Croft checked", async ({ page }) => {
	const { of, with: to, ...rest } = ready();
	const unseen = {
		...rest,
		of: { ...of, titles: null, told: "unknown" },
		with: { ...to, titles: null, told: "warning" },
		copied: "unknown",
	};
	await pretend(page, { try: [{ body: unseen }] });
	await page.goto("/#/try/plex/on");
	await expect(cell(page, "Library", 0)).toHaveText("Not checked");
	await expect(cell(page, "Library", 1)).toHaveText("Not checked");
	await expect(cell(page, "New films", 0)).toHaveText("Not checked");
	await expect(cell(page, "New films", 1)).toHaveText("Don't show up");
	await expect(cell(page, "Plays a film", 1)).toHaveText("Not tested");
	await expect(cell(page, "Requests", 1)).toHaveText("Not possible yet");
	await expect(page.getByText("Croft can't see the history")).toBeVisible();
	await expect(button(page, "Make it my main one")).toBeDisabled();
});

test("one film is tested when a person asks for it", async ({ page }) => {
	const { with: to, ...rest } = ready();
	const at = "2026-12-21T21:32:00Z";
	const broken = {
		...rest,
		with: { ...to, tested: at, problem: "Plex can't read Sintel." },
	};
	const asked = await pretend(page, {
		try: [
			{ body: ready() },
			{ body: broken },
			{ body: { ...rest, with: { ...to, tested: at } } },
		],
		"try/film": [{ body: broken }],
	});
	await page.route("/api/try/film", async (route) => {
		asked.push({ path: "film", body: route.request().postDataJSON() });
		await route.fulfill({ json: broken });
	});
	await page.goto("/#/try/plex/on");
	await expect(page.getByText("Ready to compare")).toBeVisible();
	await expect(cell(page, "Plays a film", 1)).toHaveText("Not tested");
	expect(asked.map((a) => a.path)).not.toContain("film");
	await button(page, "Test a film").click();
	await expect(cell(page, "Plays a film", 1)).toHaveText("Didn't play");
	await expect(page.getByText("Plex can't read Sintel.")).toBeVisible();
	await button(page, "Test a film").click();
	await expect(cell(page, "Plays a film", 1)).toHaveText("Tested 21:32");
	expect(asked.find((a) => a.path === "film")?.body).toEqual({
		read_media: true,
	});
});

test("people who haven't joined are not called copied", async ({ page }) => {
	await pretend(page, { try: [{ body: ready() }] });
	await page.goto("/#/try/plex/on");
	const person = (name: string) =>
		page.getByRole("listitem").filter({ hasText: name });
	await expect(person("sam")).toContainText("History is in Plex");
	await expect(person("Alex")).toContainText("Croft can't copy this history");
	await expect(person("Robin")).toContainText("Hasn't joined Plex yet");
	await expect(page.getByText("Copy invite")).toHaveCount(0);
});

test("what Croft didn't get to can still be done", async ({ page }) => {
	const plan = { ...read<Plan>("plan-try"), wants: undefined };
	const asked = await pretend(page, {
		try: [{ body: on() }],
		plan: [{ body: plan }],
	});
	await page.goto("/#/try/plex/on");
	await expect(page.getByText("The last steps are left")).toBeVisible();
	await button(page, "Carry on").click();
	await expect(password(page)).toBeVisible();
	await expect(dialog(page).getByLabel("Code from Plex")).toHaveCount(0);
	expect(asked.find((a) => a.path === "plan")?.body).toEqual({
		kind: "try",
		of: "plex",
		reads: false,
	});
});

test("the new one becomes the main one, and back", async ({ page }) => {
	const asked = await pretend(page, {
		try: [{ body: ready() }, { body: main() }, { body: ready() }],
		plan: [{ body: read("plan-try-main") }, { body: read("plan-try-back") }],
		approve: [{ body: first("job-try-main") }, { body: first("job-try-back") }],
		job: [
			{ body: null },
			{ body: read("job-try-main") },
			{ body: read("job-try-back") },
		],
	});
	await page.goto("/#/try/plex/on");
	await button(page, "Make it my main one").click();
	await expect(dialog(page).getByRole("heading")).toHaveText(
		"Make Plex your main one",
	);
	await says(page, [
		"Jellyfin keeps running, so you can switch back.",
		"Check that Plex plays a film",
		"Keep watch history the same in both",
		"Stay with Jellyfin, because Seerr can't move yet",
		"Open Plex there from now on",
		"Switch back, any time",
	]);
	await password(page).fill("a good one");
	await dialog(page).getByRole("button", { name: "Switch" }).click();
	await button(page, "Done").click();
	await expect(page).toHaveURL(/#\/try\/plex\/main$/);
	await expect(title(page)).toHaveText("Plex is your main one");
	await expect(
		page.getByText("Jellyfin still runs, because your requests need it."),
	).toBeVisible();
	await expect(page.getByText("Copied both ways")).toBeVisible();

	await button(page, "Switch back").click();
	await expect(dialog(page).getByRole("heading")).toHaveText(
		"Switch back to Jellyfin",
	);
	await says(page, [
		"Check that Jellyfin plays a film",
		"What you watch in Plex isn't copied back any more",
	]);
	await password(page).fill("a good one");
	await dialog(page).getByRole("button", { name: "Switch back" }).click();
	await button(page, "Done").click();
	await expect(title(page)).toHaveText("You're trying Plex");
	expect(asked.filter((a) => a.path === "plan").map((a) => a.body)).toEqual([
		{ kind: "try-main", of: "plex", reads: false },
		{ kind: "try-back", of: "plex", reads: false },
	]);
});

test("the settings go only if the person ticks that", async ({ page }) => {
	const picture = read<Picture>("picture-working");
	const asked = await pretend(page, {
		picture: [{ body: picture }],
		try: [{ body: ready() }, { body: before() }],
		plan: [{ body: read("plan-try-stop") }, { body: read("plan-try-wipe") }],
		approve: [{ body: first("job-try-stop") }],
		job: [{ body: null }, { body: read("job-try-stop") }],
	});
	await page.goto("/#/try/plex/on");
	await button(page, "Stop trying").click();
	await says(page, [
		"Remove Plex from Radarr and Sonarr",
		"Stop Plex and WatchState",
		"What you saw in Plex stays in its settings",
		"Try it again later",
	]);
	const tick = dialog(page).getByLabel("Delete Plex's settings too");
	await expect(tick).not.toBeChecked();
	await dialog(page).getByText("Delete Plex's settings too").click();
	await expect(tick).toBeChecked();
	await says(page, [
		"Delete the settings of Plex and WatchState",
		"What you saw in Plex is deleted with it",
		"Set up Plex again from the start",
	]);
	await password(page).fill("a good one");
	await dialog(page).getByRole("button", { name: "Stop trying" }).click();
	await button(page, "Done").click();
	await expect(page).toHaveURL(/#\/apps$/);
	expect(asked.filter((a) => a.path === "plan").map((a) => a.body)).toEqual([
		{ kind: "try-stop", of: "plex", reads: false, wipe: false },
		{ kind: "try-stop", of: "plex", reads: false, wipe: true },
	]);
});

test("a server that doesn't answer can be asked again", async ({ page }) => {
	await pretend(page, {
		try: [no(500, "Croft can't reach Docker."), { body: before() }],
	});
	await page.goto("/#/try/emby");
	await expect(page.getByText("Croft can't reach Docker.")).toBeVisible();
	await button(page, "Try again").click();
	await expect(title(page)).toHaveText("Try Emby");
});
