import { expect, type Page, test } from "@playwright/test";
import type { Event, Journey, Picture, Requests, Settings } from "@/model";
import {
	button,
	byHand,
	chosen,
	no,
	pretend,
	read,
	strict,
	title,
	unchosen,
} from "./pretend";

test.beforeEach(strict);

const working = read<Picture>("picture-working");
const stopped = byHand();
const untested = read<Picture>("picture-untested");
const keyless = read<Picture>("picture-keyless");
const many = read<Picture>("picture-many");

const first = <T>(list: T[]): T => {
	const [one] = list;
	if (one === undefined) throw new Error("This answer needs at least one.");
	return one;
};
const dialog = (page: Page) => page.getByRole("dialog");
const toast = (page: Page) => page.getByRole("status").last();
/** how often the page has asked for one thing */
const times = (asked: { path: string }[], path: string) =>
	asked.filter((a) => a.path === path).length;

test("a problem says what stopped, what to do, and what Croft saw", async ({
	page,
}) => {
	await pretend(page, { picture: [{ body: stopped }] });
	await page.goto("/");
	await expect(title(page)).toHaveText(stopped.headline);
	const problem = first(stopped.problems);
	await expect(page.getByText(problem.why)).toBeVisible();
	await expect(page.getByText(problem.command)).toHaveCount(0);
	await button(page, "What to do").click();
	await expect(dialog(page).getByText(problem.command)).toBeVisible();
	await expect(
		dialog(page).getByText("Stream from usenet", { exact: true }),
	).toBeVisible();
	const saw = dialog(page).getByText(first(problem.saw));
	await expect(saw).toBeHidden();
	await button(page, "What Croft saw").click();
	await expect(saw).toBeVisible();
	await page.keyboard.press("Escape");
	await expect(dialog(page)).toHaveCount(0);
	await expect(button(page, "What to do")).toBeFocused();
});

test("what Croft didn't check never looks like it works", async ({ page }) => {
	await pretend(page, { picture: [{ body: untested }] });
	await page.goto("/");
	const banner = page.getByRole("banner");
	await expect(banner.getByRole("img", { name: "Not checked" })).toBeVisible();
	await expect(banner.getByRole("img", { name: "Working" })).toHaveCount(0);
	const film = page.getByRole("list").filter({ hasText: "Watch" }).first();
	await expect(film).toContainText(/Not (checked|tested)/);
});

test("a film is read only after a yes", async ({ page }) => {
	const asked = await pretend(page, {
		picture: [{ body: untested }, { body: untested }, { body: working }],
	});
	await page.goto("/");
	await button(page, "Check now").click();
	await expect(toast(page)).toContainText("Nothing changed");
	await button(page, "Test playback").first().click();
	await expect(dialog(page)).toContainText("about 1 MB");
	expect(times(asked, "picture")).toBe(2);
	await button(page, "Test playback").last().click();
	await expect(
		dialog(page).getByRole("heading", { name: "The film plays" }),
	).toBeVisible();
	expect(asked.filter((a) => a.path === "picture").map((a) => a.body)).toEqual([
		{ read_media: false },
		{ read_media: false },
		{ read_media: true },
	]);
	await button(page, "Done").click();
	await expect(title(page)).toHaveText(working.headline);
});

test("a problem that appears later is there after a check", async ({
	page,
}) => {
	await pretend(page, { picture: [{ body: working }, { body: stopped }] });
	await page.goto("/");
	await expect(title(page)).toHaveText(working.headline);
	await button(page, "Check now").click();
	await expect(title(page)).toHaveText(stopped.headline);
	await expect(button(page, first(stopped.problems).title)).toBeVisible();
	await expect(toast(page)).toContainText(stopped.headline);
	// The button keeps the keyboard's place.
	await expect(button(page, "Check now")).toBeFocused();
});

test("a key that Croft needs is asked for once, and tried", async ({
	page,
}) => {
	const asked = await pretend(page, {
		picture: [{ body: keyless }, { body: working }],
		key: [no(409, "Jellyfin refuses this key"), { body: null }],
	});
	await page.goto("/");
	const problem = first(keyless.problems);
	await expect(button(page, problem.title)).toHaveCount(1);
	await button(page, "Add key").click();
	const field = page.getByLabel("API key", { exact: true });
	await expect(field).toHaveAttribute("type", "password");
	await field.fill("a wrong key");
	await page.keyboard.press("Enter");
	await expect(page.getByRole("alert")).toHaveText(
		"Jellyfin refuses this key.",
	);
	await field.fill("the right key");
	await page.keyboard.press("Enter");
	await expect(dialog(page)).toHaveCount(0);
	await expect(button(page, problem.title)).toHaveCount(0);
	expect(asked.filter((a) => a.path === "key").at(-1)?.body).toEqual({
		app: first(problem.apps),
		key: "the right key",
	});
	expect(page.url()).not.toContain("key");
});

test("a failed check doesn't leave the last answer on the page", async ({
	page,
}) => {
	await pretend(page, {});
	await page.goto("/");
	await expect(title(page)).toHaveText(working.headline);
	await pretend(page, {
		picture: [no(500, "Docker didn't answer. Is Docker running?")],
	});
	await button(page, "Check now").click();
	await expect(
		page.getByRole("heading", { name: "Croft couldn't check your apps" }),
	).toBeVisible();
	await expect(page.getByText("Is Docker running?")).toBeVisible();
	await expect(page.getByText("Working")).toHaveCount(0);

	page.removeAllListeners("console");
	await page.route("/api/*", (route) => route.abort());
	await button(page, "Try again").click();
	await expect(
		page.getByRole("heading", { name: "Croft isn't running" }),
	).toBeVisible();
	await expect(page.getByText("croft serve")).toBeVisible();
});

test("two clicks don't start two checks", async ({ page }) => {
	const asked = await pretend(page, {});
	await page.goto("/");
	await expect(title(page)).toHaveText(working.headline);
	let finish = () => {};
	const wait = new Promise<void>((done) => {
		finish = done;
	});
	let slow = 0;
	await page.route("/api/picture", async (route) => {
		slow++;
		await wait;
		await route.fulfill({ json: working });
	});
	await button(page, "Check now").click();
	const checking = page.getByRole("banner").getByRole("button");
	await expect(checking).toHaveText("Checking");
	await checking.click({ force: true });
	await expect(checking).toBeFocused();
	finish();
	await expect(button(page, "Check now")).toBeVisible();
	expect(slow).toBe(1);
	expect(times(asked, "picture")).toBe(1);
});

test("Croft is asked when a page needs it, and never on a timer", async ({
	page,
}) => {
	const asked = await pretend(page, {});
	await page.goto("/");
	await expect(page.getByText("Update Sonarr")).toBeVisible();
	const before = asked.length;
	expect(new Set(asked.map((a) => a.path)).size).toBe(before);
	expect(times(asked, "requests")).toBe(0);
	await page.clock.runFor("01:00:00");
	expect(asked).toHaveLength(before);
	await page.getByRole("link", { name: "Requests" }).first().click();
	await expect(title(page)).toHaveText("Requests");
	await page.getByRole("link", { name: "Home" }).first().click();
	await expect(title(page)).toHaveText(working.headline);
	expect(times(asked, "requests")).toBe(1);
	expect(times(asked, "picture")).toBe(1);
});

test("the back button goes to the page before", async ({ page }) => {
	await pretend(page, {});
	await page.goto("/");
	await page.getByRole("link", { name: "Apps", exact: true }).first().click();
	await page.getByRole("link", { name: "Radarr", exact: true }).last().click();
	await expect(title(page)).toHaveText("Radarr");
	await page.goBack();
	await expect(title(page)).toHaveText("Apps");
	await page.goBack();
	await expect(title(page)).toHaveText(working.headline);
	await page.goForward();
	await expect(title(page)).toHaveText("Apps");
});

test("Home works by keyboard", async ({ page }) => {
	await pretend(page, { picture: [{ body: stopped }] });
	await page.goto("/");
	const press = (key: string) => page.keyboard.press(key);
	const focused = page.locator(":focus");
	await button(page, "Check now").focus();
	await press("Tab");
	await expect(focused).toHaveText(first(stopped.problems).title);
	await press("Enter");
	await expect(dialog(page)).toBeVisible();
	// The keyboard stays in the panel until it closes.
	for (let i = 0; i < 12; i++) {
		await press("Tab");
		await expect(dialog(page).locator(":focus")).toHaveCount(1);
	}
	await press("Escape");
	await expect(focused).toHaveText(first(stopped.problems).title);
	await press("Tab");
	await expect(focused).toHaveText("What to do");
});

test("a list with details works on a phone, and Back closes the details", async ({
	page,
}) => {
	await page.setViewportSize({ width: 390, height: 844 });
	await pretend(page, {});
	await page.goto("/#/storage");
	await expect(dialog(page)).toHaveCount(0);
	await page.getByRole("link", { name: /^Library/ }).click();
	await expect(dialog(page)).toContainText("/srv/media/data/library");
	await page.goBack();
	await expect(dialog(page)).toHaveCount(0);
	await expect(title(page)).toHaveText("Storage");
});

test("containers that Croft doesn't know are named, and not judged", async ({
	page,
}) => {
	await pretend(page, { picture: [{ body: many }] });
	await page.goto("/#/apps");
	for (const name of many.others)
		await expect(page.getByText(name, { exact: true })).toBeVisible();
	await expect(page.getByText("Never touched by Croft")).toBeVisible();
});

test("two containers of one app have names that differ", async ({ page }) => {
	const radarr = first(working.apps.filter((a) => a.id === "radarr"));
	const apps = [...working.apps, { ...radarr, id: "radarr-4k" }];
	await pretend(page, { picture: [{ body: { ...working, apps } }] });
	await page.goto("/#/apps");
	for (const id of ["radarr", "radarr-4k"])
		await expect(
			page.getByRole("link", { name: `Open Radarr (${id})` }),
		).toBeVisible();
});

test("Open goes to the app on the server that shows this page", async ({
	page,
}) => {
	await pretend(page, {});
	await page.goto("/");
	const radarr = working.apps.find((a) => a.id === "radarr");
	await expect(
		page.getByRole("link", { name: "Open Radarr" }).first(),
	).toHaveAttribute("href", `http://localhost:${radarr?.port}`);
	// No port, no button.
	await expect(page.getByRole("link", { name: "Open rclone" })).toHaveCount(0);
});

/** follows lists what the page asked Croft to follow. */
const follows = (asked: { path: string; body: unknown }[]) =>
	asked.filter((a) => a.path === "request").map((a) => a.body);
const row = (page: Page, name: RegExp) => page.getByRole("link", { name });

test("a request is followed when it is picked, also one that isn't listed", async ({
	page,
}) => {
	const asked = await pretend(page, {});
	await page.goto("/#/requests?pick=film%2FTears+of+Steel+%282012%29");
	await expect(page.getByText('Stuck at "Found"')).toBeVisible();
	expect(follows(asked)).toEqual([
		{ kind: "film", title: "Tears of Steel (2012)" },
	]);
	await page.getByLabel("Search everything").fill("The Daily Dweebs");
	await button(page, "Look for it").click();
	await expect
		.poll(() => follows(asked).at(-1))
		.toEqual({ kind: "", title: "The Daily Dweebs" });
});

test("requests show what is still to come, and a search finds the rest", async ({
	page,
}) => {
	await pretend(page, {});
	await page.goto("/#/requests");
	await expect(
		row(page, /^Pioneer One 2010.*2 episodes missing/),
	).toBeVisible();
	await expect(row(page, /^Caminandes 2013.*Downloading, 40%/)).toBeVisible();
	// Croft can't name this one, so it leads to the app that can.
	await expect(
		row(page, /^1 film.*Waits for your yes.*Open Seerr/),
	).toHaveAttribute("href", /:5055$/);
	await expect(row(page, /^Sintel/)).toHaveCount(0);
	await expect(page.getByRole("radio")).toHaveText([
		"All 8",
		"TV 2",
		"Films 4",
		"Music 1",
		"Books 1",
	]);
	await page.getByRole("radio", { name: /^Music/ }).click();
	await expect(row(page, /^Ghosts I-IV 2008.*Nothing found yet/)).toBeVisible();
	await expect(row(page, /^Frankenstein/)).toHaveCount(0);
	await page.getByRole("radio", { name: /^Books/ }).click();
	await expect(row(page, /^Frankenstein 1818.*Download failed/)).toBeVisible();
	await page.getByRole("radio", { name: /^TV/ }).click();
	await expect(row(page, /^Big Buck Bunny/)).toHaveCount(0);
	await page.getByRole("radio", { name: /^All/ }).click();
	await page.getByLabel("Search everything").fill("sint");
	await expect(row(page, /^Sintel 2010.*In Jellyfin/)).toBeVisible();
	await expect(row(page, /^Pioneer One/)).toHaveCount(0);
});

test("a series says which episodes are missing", async ({ page }) => {
	const series = read<Journey>("request-series");
	await pretend(page, {
		request: [{ body: { ...series, missing_total: 9 } }],
	});
	await page.goto("/#/requests?pick=tv%2FPioneer+One+%282010%29");
	await expect(page.getByText('Stuck at "Found"')).toBeVisible();
	const missing = page.getByRole("listitem");
	await expect(missing.filter({ hasText: "S1 E5 Sea Change" })).toContainText(
		"Nothing found yet",
	);
	await expect(
		missing.filter({ hasText: "S1 E6 War of the World" }),
	).toContainText("Downloading, 62%");
	await expect(page.getByText("And 7 more")).toBeVisible();
	await expect(row(page, /^Open Sonarr/)).toHaveAttribute("href", /:8989$/);
});

test("an album in the library isn't on its way, and isn't seen in an app", async ({
	page,
}) => {
	await pretend(page, {});
	await page.goto("/#/requests");
	await expect(row(page, /^Ghosts/)).toBeVisible();
	await expect(row(page, /^The Slip/)).toHaveCount(0);
	await page.getByLabel("Search everything").fill("slip");
	await expect(row(page, /^The Slip 2008.*In the library/)).toBeVisible();
});

test("a title that is a film and a show asks which one", async ({ page }) => {
	const none = read<Journey>("request-ready");
	const choices = [
		{ kind: "tv", title: "Sintel (2010)" },
		{ kind: "film", title: "Sintel (2010)" },
	];
	const asked = await pretend(page, {
		request: [
			{ body: { ...none, kind: "", title: "", stops: [], choices } },
			{ body: none },
		],
	});
	await page.goto("/#/requests?pick=Sintel");
	await row(page, /^show Sintel/).click();
	await expect
		.poll(() => follows(asked).at(-1))
		.toEqual({ kind: "tv", title: "Sintel (2010)" });
});

test("nothing is waiting only if Croft could see it", async ({ page }) => {
	const listed = read<Requests>("requests");
	const here = listed.items.filter((i) => i.health === "ok");
	const why = "Radarr didn't answer, so its films are missing.";
	const calm = { ...listed, items: here, unnamed: [] };
	const unsure = here.map((i) => ({ ...i, health: "unknown" }));
	await pretend(page, {
		requests: [
			{ body: calm },
			{ body: { ...calm, items: unsure } },
			{ body: { ...calm, why } },
		],
	});
	await page.goto("/#/requests");
	await expect(
		page.getByText("Everything you asked for is here."),
	).toBeVisible();
	await button(page, "Check now").click();
	await expect(
		page.getByText("Everything you asked for is in the library."),
	).toBeVisible();
	await button(page, "Check now").click();
	await expect(page.getByText(why)).toBeVisible();
	await expect(page.getByText("Nothing is waiting")).toHaveCount(0);
});

test("Croft looks into nothing until the person chooses", async ({ page }) => {
	const asked = await pretend(page, {
		scope: [
			{ body: unchosen },
			{ body: null },
			{ body: { ...unchosen, chosen: "media" } },
		],
	});
	await page.goto("/");
	await expect(title(page)).toHaveText("Your own film library, on your TV");
	await expect(
		page.getByRole("link", { name: "Set up a new server" }),
	).toBeVisible();
	await expect(page.getByText("leaves everything else")).toBeVisible();
	await expect(page.getByText("media", { exact: true })).toHaveCount(0);
	for (const name of ["Apps", "Requests", "Storage", "Activity"])
		await page.getByRole("link", { name, exact: true }).first().click();
	await page.getByRole("link", { name: "Home" }).first().click();
	expect(new Set(asked.map((a) => a.path))).toEqual(new Set(["scope", "job"]));

	await button(page, "Look after one I already have").click();
	await expect(page.getByText("12 apps in /home/sam/media")).toBeVisible();
	await expect(page.getByText("Everything on this machine")).toBeVisible();
	await expect(page.getByText("all containers")).toHaveCount(0);
	await button(page, "Choose media").click();
	await expect(title(page)).toHaveText(working.headline);
	expect(asked.filter((a) => a.path === "scope")[1]?.body).toEqual({
		name: "media",
	});
});

test("with no stack here, there is nothing to look after", async ({ page }) => {
	await pretend(page, {
		scope: [{ body: { chosen: "", built: false, stacks: [] } }],
	});
	await page.goto("/");
	await expect(title(page)).toBeVisible();
	await expect(button(page, "Look after one I already have")).toHaveCount(0);
});

test("the apps of Croft's own stack go by their names", async ({ page }) => {
	const own = <T>(value: T): T =>
		JSON.parse(
			JSON.stringify(value).replace(
				/(?<!"(?:pack|name)":)"(container |)(jellyfin|rclone|sonarr|bazarr)"/g,
				'"$1croft-$2"',
			),
		);
	const activity = read<Event[]>("activity").map((e) => ({
		...e,
		title: e.title.replace("jellyfin", "croft-jellyfin"),
	}));
	await pretend(page, {
		picture: [{ body: own(working) }],
		activity: [{ body: own(activity) }],
	});
	await page.goto("/");
	await expect(page.getByText("Restart Jellyfin")).toBeVisible();
	await expect(page.getByText(/croft-/)).toHaveCount(0);
});

test("what the person chose can be changed in Settings, unless Croft built it", async ({
	page,
}) => {
	const everything = { ...unchosen, chosen: "all containers" };
	await pretend(page, { scope: [{ body: everything }] });
	await page.goto("/#/settings");
	await expect(page.getByText("Everything on this machine")).toBeVisible();
	await page.getByRole("link", { name: /What Croft looks after$/i }).click();
	await expect(button(page, "Look after one I already have")).toBeVisible();

	await pretend(page, {
		scope: [{ body: { ...everything, chosen: "croft", built: true } }],
	});
	await page.goto("/#/settings");
	await page.reload();
	await expect(title(page)).toHaveText("Settings");
	await expect(page.getByText("What Croft looks after")).toHaveCount(0);
});

test("a key that an app keeps itself can't be replaced", async ({ page }) => {
	await pretend(page, {});
	await page.goto("/#/settings");
	for (const { name, state } of read<Settings>("settings").keys)
		await expect(
			page.getByRole("button", { name: `key for ${name}` }),
		).toHaveCount(state === "found" ? 0 : 1);
});

test("requests are listed also when Croft can't see all of them", async ({
	page,
}) => {
	const why = "Radarr didn't answer, so its films are missing.";
	await pretend(page, {
		requests: [{ body: { ...read<Requests>("requests"), why } }],
	});
	await page.goto("/#/requests");
	await expect(page.getByText(why)).toBeVisible();
	await expect(page.getByRole("link", { name: /^Big Buck/ })).toBeVisible();
});

test("an app is added to a stack that Croft built, and only there", async ({
	page,
}) => {
	const answers = { plan: [no(409, "there is no room")] };
	const asked = await pretend(page, answers);
	await page.goto("/#/apps/add");
	await button(page, "Set up Plex").click();
	await expect(dialog(page)).toContainText("There is no room.");
	const ask = asked.find((a) => a.path === "plan")?.body as {
		setup: { folder: string; apps: string[] };
	};
	expect(ask.setup.folder).toBe("/srv/media");
	expect(ask.setup.apps).toEqual([...working.apps.map((a) => a.pack), "plex"]);

	await pretend(page, {
		...answers,
		scope: [{ body: { ...chosen, built: false } }],
	});
	await page.reload();
	await expect(button(page, "Set up Plex")).toHaveCount(0);
	await button(page, "Plex: add it yourself").click();
	await expect(dialog(page)).toContainText("Install it yourself");
	await expect(dialog(page).getByLabel("Croft password")).toHaveCount(0);
});
