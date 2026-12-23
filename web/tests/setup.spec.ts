import { expect, type Page, test } from "@playwright/test";
import type { Settings } from "@/model";
import type { Choices } from "@/setup";
import type { Job, Plan } from "@/work";
import {
	building,
	button,
	chosen,
	knowing,
	next,
	no,
	onTo,
	pretend,
	read,
	streaming,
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
	page
		.locator("label")
		.filter({ has: page.getByText(name, { exact: true }) })
		.click();
const asks = (asked: { path: string; body: unknown }[]) =>
	asked.filter((a) => a.path === "plan").map((a) => a.body);

/** walk picks where files come from, and then goes on to a step. */
async function walk(page: Page, from: string, step: string) {
	await page.goto("/#/setup");
	await onTo(page, "Source");
	await choice(page, from);
	await onTo(page, step);
}

/** share is a walk with the app that shares files with others, so it needs a VPN. */
async function share(page: Page, step: string) {
	await walk(page, "Torrents", "Torrents");
	await choice(page, "qBittorrent");
	await onTo(page, step);
}

/** backTo goes back to a step. */
async function backTo(page: Page, step: string) {
	const at = page.locator("[aria-current=step]");
	while ((await at.textContent()) !== step) {
		const name = (await at.textContent()) ?? "";
		await button(page, "Back").click();
		await expect(at).not.toHaveText(name);
	}
}

const choiceOf = (page: Page, name: string) =>
	page.getByRole("checkbox", { name: new RegExp(`^${name}`) });
const steps = (page: Page) =>
	page
		.locator("header li")
		.evaluateAll((all) => all.map((li) => li.textContent));
const yours = (page: Page) =>
	page.getByRole("complementary", { name: "Your setup" });

test("a new server goes from Home to running apps", async ({ page }) => {
	const asked = await pretend(page, all);
	await page.goto("/");
	await page.getByRole("link", { name: "Set up a new server" }).click();
	await expect(title(page)).toHaveText("What do you want in it?");
	await expect(page.getByRole("checkbox", { name: /^Films/ })).toBeChecked();
	await next(page);
	await expect(title(page)).toHaveText("How do you want to watch?");
	await choice(page, "Emby");
	await next(page);

	await expect(title(page)).toHaveText("Where does it all come from?");
	await expect(title(page)).toBeFocused();
	// Nothing is chosen for the person.
	await expect(page.getByRole("radio", { checked: true })).toHaveCount(0);
	await expect(button(page, "Continue")).toBeDisabled();
	await choice(page, "Both");
	await next(page);

	await expect(title(page)).toHaveText("Which app handles torrents?");
	await choice(page, "qBittorrent");
	await expect(page.getByRole("radio", { name: /^qBittorrent/ })).toBeChecked();
	await next(page);

	await expect(title(page)).toHaveText("What do you use for usenet?");
	await button(page, "Show 3 more").click();
	await expect(choiceOf(page, "UsenetServer")).toBeFocused();
	await button(page, "Add another provider").click();
	await expect(page.getByLabel("Connections")).toHaveValue("10");
	await page.getByLabel("Server address").fill("news.example.com");
	await page.getByLabel("Username").fill("sam");
	const password = page.getByLabel("Password", { exact: true });
	await expect(password).toHaveAttribute("type", "password");
	await password.fill("not for you");
	await button(page, "Add provider").click();
	await next(page);

	await expect(page.getByRole("checkbox", { name: /^VPN/ })).toBeChecked();
	await next(page);

	await expect(title(page)).toHaveText("How good should it look?");
	await next(page);

	// The VPN can't wait. Everything else can.
	await expect(button(page, "Continue")).toBeDisabled();
	await button(page, "Add your VPN").click();
	await page.getByLabel("WireGuard file").setInputFiles(wireGuard);
	await expect(page.getByText("Croft has home.conf")).toBeVisible();
	await expect(page.getByText("a-secret")).toHaveCount(0);
	// Half an account is no use, and an empty one is fine.
	const name = page.getByLabel("Name", { exact: true });
	await name.fill("sam");
	await expect(
		page.getByText("Fill in both, or leave both empty."),
	).toBeVisible();
	await expect(button(page, "Continue")).toBeDisabled();
	await name.fill("");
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
				speed: "fastest",
				quality: "best",
				language: "en-GB",
				typed: {
					gluetun: wireGuard.buffer.toString(),
					"usenet-provider@other.address": "news.example.com",
					"usenet-provider@other.name": "sam",
					"usenet-provider@other.password": "not for you",
					"usenet-provider@other.connections": "10",
				},
			},
		},
	]);
	await expect(page.getByText("1 skipped, add later")).toBeVisible();
	const compose = page.getByText("name: croft");
	await expect(compose).toHaveCount(0);
	await page.getByRole("button", { name: /^Warm up Starts on/ }).click();
	await expect(
		page.getByText(
			"Croft reads the start of what you are likely to play next.",
		),
	).toBeVisible();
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
	await walk(page, "Usenet", "Review");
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
	await walk(page, "Usenet", "Extras");
	await expect(page.getByText("VPN for torrents")).toHaveCount(0);
	await onTo(page, "Accounts");
	await expect(button(page, "Add your VPN")).toHaveCount(0);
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
	await walk(page, "Usenet", "Extras");
	await choice(page, "Stream from usenet");
	await expect(
		page.getByText("SABnzbd saves films on your disk"),
	).toBeVisible();
	await onTo(page, "Accounts");
	await expect(page.getByText("You add your usenet provider")).toBeVisible();
	await expect(button(page, "Add your usenet provider")).toHaveCount(0);
});

test("a person who drops the VPN hears what that means", async ({ page }) => {
	const asked = await pretend(page, all);
	await share(page, "Extras");
	await choice(page, "VPN for torrents");
	await expect(page.getByText("see your home address")).toBeVisible();
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	expect(JSON.stringify(asks(asked))).not.toContain("gluetun");
});

test("the choices are still there after going back", async ({ page }) => {
	const asked = await pretend(page, {
		...all,
		plan: [no(409, "You can't make /srv/media. Choose another folder.")],
	});
	await walk(page, "Usenet", "Review");
	await expect(page.getByText("Croft can't build this yet")).toBeVisible();
	await expect(page.getByText("Choose another folder.")).toBeVisible();
	await expect(button(page, "Set up my server")).toBeDisabled();
	await button(page, "Change files from").click();
	await expect(page.getByRole("radio", { name: /^Usenet/ })).toBeChecked();
	// The browser's own back button does the same.
	await page.goBack();
	await expect(title(page)).toHaveText("Ready to set up");
	await button(page, "Back").click();
	await expect(title(page)).toHaveText("How should it use this server?");
	await expect(page.getByText("Where should it live?")).toBeVisible();
	expect(asked.some((a) => a.path === "approve")).toBe(false);
});

test("only the steps that apply are there", async ({ page }) => {
	await pretend(page, all);
	await page.goto("/#/setup");
	const last = ["Accounts", "Server", "Review"];
	expect(await steps(page)).toEqual([
		...["Library", "Watch", "Source", "Extras", "Quality"],
		...last,
	]);
	await choice(page, "Films and TV");
	await expect(button(page, "Continue")).toBeDisabled();
	await choice(page, "Music");
	await choice(page, "Books");
	expect(await steps(page)).toEqual([
		...["Library", "Music", "Books", "Source", "Extras"],
		...last,
	]);
	await onTo(page, "Source");
	await choice(page, "Torrents");
	const shares = ["Torrents", "Extras", ...last];
	// The app that streams needs one beside it that shares files, for the books.
	expect((await steps(page)).slice(4)).toEqual(shares);
	await next(page);
	await choice(page, "qBittorrent");
	expect((await steps(page)).slice(4)).toEqual(shares);
	// Only an app that shares files gets a VPN.
	await backTo(page, "Library");
	await choice(page, "Books");
	expect((await steps(page)).slice(3)).toEqual(shares);
	await onTo(page, "Torrents");
	await choice(page, "Zurg");
	expect((await steps(page)).slice(3)).toEqual(["Torrents", ...last]);
	await backTo(page, "Library");
	await choice(page, "Books");
	await onTo(page, "Source");
	await choice(page, "Usenet");
	expect((await steps(page)).slice(4)).toEqual([
		...["Usenet", "Extras"],
		...last,
	]);
});

test("music plays in its own app, or in the one for films", async ({
	page,
}) => {
	const asked = await pretend(page, all);
	await page.goto("/#/setup");
	await choice(page, "Music");
	await onTo(page, "Music");
	await expect(title(page)).toHaveText("How do you want to listen?");
	await expect(
		page.getByText("Lidarr finds the music. This app plays it."),
	).toBeVisible();
	await expect(page.getByRole("radio", { name: /^Navidrome/ })).toBeChecked();
	await expect(yours(page)).toContainText("Navidrome");
	await expect(page.getByRole("radio")).toHaveCount(2);
	await choice(page, "Jellyfin");
	await expect(yours(page)).not.toContainText("Navidrome");
	// Another app for films is also another one for music.
	await button(page, "Back").click();
	await choice(page, "Plex");
	await next(page);
	await expect(page.getByRole("radio", { name: /^Plex/ })).toBeChecked();
	await onTo(page, "Source");
	await choice(page, "Usenet");
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	await expect(button(page, "Change listen with")).toBeVisible();
	expect(asks(asked)[0]).toMatchObject({
		setup: {
			apps: [
				...["plex", "seerr", "radarr", "sonarr", "lidarr", "prowlarr"],
				...["infinidysk-v2", "bazarr"],
			],
		},
	});
});

test("music without films needs no app for films", async ({ page }) => {
	const asked = await pretend(page, all);
	await page.goto("/#/setup");
	await choice(page, "Films and TV");
	await choice(page, "Music");
	await onTo(page, "Music");
	await expect(page.getByRole("radio")).toHaveCount(1);
	await button(page, "Show 3 more").click();
	// The keyboard goes on with the first one that was hidden.
	await expect(page.getByRole("radio", { name: /^Jellyfin/ })).toBeFocused();
	await expect(page.getByRole("radio")).toHaveCount(4);
	await onTo(page, "Source");
	await choice(page, "Usenet");
	await next(page);
	await expect(page.getByRole("checkbox", { name: /^Subtitles/ })).toHaveCount(
		0,
	);
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	expect(asks(asked)[0]).toMatchObject({
		setup: { apps: ["navidrome", "lidarr", "prowlarr", "infinidysk-v2"] },
	});
});

test("a person can read in several apps", async ({ page }) => {
	const asked = await pretend(page, all);
	await page.goto("/#/setup");
	await choice(page, "Films and TV");
	await choice(page, "Books");
	await onTo(page, "Books");
	await expect(page.getByRole("checkbox")).toHaveCount(1);
	await button(page, "Show 4 more").click();
	// Croft can't start these two yet, so it doesn't offer them.
	await expect(page.getByText(/BookOrbit|Grimmory/)).toHaveCount(0);
	await choice(page, "Audiobookshelf");
	await expect(button(page, "Continue")).toBeDisabled();
	await choice(page, "Kavita");
	await choice(page, "Komga");
	await expect(yours(page)).toContainText("Kavita, Komga");
	await expect(page.getByText("Beta, works like Radarr")).toBeVisible();
	await choice(page, "LazyLibrarian");
	await onTo(page, "Source");
	await choice(page, "Usenet");
	// The apps for books can't open what is streamed, so there is nothing to ask.
	expect(await steps(page)).not.toContain("Extras");
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	await expect(page.getByText("Kavita, Komga").first()).toBeVisible();
	expect(asks(asked)[0]).toMatchObject({
		setup: {
			apps: ["kavita", "komga", "lazylibrarian", "prowlarr", "sabnzbd"],
		},
	});
	// What was hidden is there if the person picked it.
	await button(page, "Change read with").click();
	await expect(page.getByRole("checkbox", { name: /^Komga/ })).toBeChecked();
});

test("a person with their own books needs no source", async ({ page }) => {
	const asked = await pretend(page, all);
	await page.goto("/#/setup");
	await choice(page, "Films and TV");
	await choice(page, "Books");
	await onTo(page, "Books");
	await choice(page, "None");
	// There is no service to sign in to, only the login that they make up.
	expect(await steps(page)).toEqual([
		"Library",
		"Books",
		"Accounts",
		"Server",
		"Review",
	]);
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	expect(asks(asked)[0]).toMatchObject({
		setup: { apps: ["audiobookshelf"], typed: {} },
	});
	await expect(button(page, "Change files from")).toHaveCount(0);
});

test("streaming leaves the books to the app that saves", async ({ page }) => {
	const asked = await pretend(page, all);
	await page.goto("/#/setup");
	await choice(page, "Books");
	await onTo(page, "Source");
	await choice(page, "Usenet");
	await onTo(page, "Extras");
	await expect(page.getByText("SABnzbd saves your books")).toBeVisible();
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	expect(JSON.stringify(asks(asked))).toContain('"infinidysk-v2","sabnzbd"');
});

test("a person picks their usenet services by name", async ({ page }) => {
	const asked = await pretend(page, { ...all, setup: [{ body: knowing() }] });
	await walk(page, "Usenet", "Usenet");
	await expect(title(page)).toHaveText("What do you use for usenet?");
	await button(page, "Show 2 more").click();
	await expect(choiceOf(page, "Delta")).toBeFocused();
	await choice(page, "Bravo");
	await choice(page, "Alpha");
	await choice(page, "Charlie");
	await choice(page, "Foxtrot");
	await onTo(page, "Accounts");

	await expect(page.getByRole("heading", { level: 2 })).toHaveText([
		...["One login for your apps", "Bravo", "Alpha", "Charlie", "Foxtrot"],
		"Your setup",
	]);
	// The first one is the main one, and Croft knows its address.
	await button(page, "Add Bravo").click();
	const role = page.getByLabel("Use it as");
	await expect(role).toHaveValue("main");
	await expect(page.getByLabel("Server address")).toHaveCount(0);
	await page.getByLabel("Username").fill("sam");
	await page.getByLabel("Password", { exact: true }).fill("not for you");
	// There is always one main one, so another takes over.
	await role.selectOption("Backup");
	await button(page, "Add account").click();
	await button(page, "Add Charlie").click();
	await button(page, "Cancel").click();
	await button(page, "Add Alpha").click();
	await expect(role).toHaveValue("main");
	await page.getByLabel("Username").fill("sam");
	await page.getByLabel("Password", { exact: true }).fill("not for you");
	await button(page, "Add account").click();
	await button(page, "Add Foxtrot").click();
	await page.getByLabel("API key").fill("a key");
	await button(page, "Add account").click();
	await onTo(page, "Review");
	await expect(
		page.getByText("Bravo, Alpha, Charlie", { exact: true }),
	).toBeVisible();
	await expect(page.getByText("2 skipped, add later")).toBeVisible();
	await expect(page.getByText("What Croft will do")).toBeVisible();
	expect(asks(asked)[0]).toMatchObject({
		setup: {
			typed: {
				"usenet-provider@bravo.name": "sam",
				"usenet-provider@bravo.password": "not for you",
				"usenet-provider@bravo.connections": "10",
				"usenet-provider@bravo.role": "backup",
				"usenet-provider@alpha.name": "sam",
				"usenet-provider@alpha.password": "not for you",
				"usenet-provider@alpha.connections": "10",
				"usenet-provider@alpha.role": "main",
				"usenet-indexer@foxtrot.key": "a key",
			},
		},
	});
	const [{ setup }] = asks(asked) as [{ setup: { typed: object } }];
	expect(Object.keys(setup.typed)).toHaveLength(9);
});

test("the main provider is one that the person filled in", async ({ page }) => {
	const asked = await pretend(page, { ...all, setup: [{ body: knowing() }] });
	await walk(page, "Usenet", "Usenet");
	for (const name of ["Alpha", "Bravo", "Charlie"]) await choice(page, name);
	await onTo(page, "Accounts");
	for (const name of ["Bravo", "Charlie"]) {
		await button(page, `Add ${name}`).click();
		await expect(page.getByLabel("Use it as")).toHaveValue("backup");
		await page.getByLabel("Username").fill("sam");
		await page.getByLabel("Password", { exact: true }).fill("not for you");
		await button(page, "Add account").click();
	}
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	expect(asks(asked)[0]).toMatchObject({
		setup: {
			typed: {
				"usenet-provider@bravo.role": "main",
				"usenet-provider@charlie.role": "backup",
			},
		},
	});
	expect(JSON.stringify(asks(asked))).not.toContain("alpha");
});

test("someone who picks no usenet service adds it later", async ({ page }) => {
	await pretend(page, { ...all, setup: [{ body: knowing() }] });
	await walk(page, "Usenet", "Accounts");
	await expect(
		page.getByText("You add your usenet provider and your indexer in the apps"),
	).toBeVisible();
	await onTo(page, "Review");
	await expect(page.getByText("None yet")).toHaveCount(2);
});

test("Zurg comes first, and can't start without its accounts", async ({
	page,
}) => {
	const asked = await pretend(page, all);
	await walk(page, "Torrents", "Torrents");
	await expect(page.getByRole("radio").first()).toBeChecked();
	await expect(page.getByRole("radio", { name: /^Zurg/ })).toBeChecked();
	await onTo(page, "Accounts");
	await expect(
		page.getByText("Croft needs your debrid service and GitHub sign-in"),
	).toBeVisible();
	await expect(button(page, "Continue")).toBeDisabled();
	await button(page, "Add your debrid service").click();
	await page.getByLabel("Service").selectOption("TorBox");
	await page.getByLabel("API token").fill("debrid-token");
	await button(page, "Add account").click();
	await expect(button(page, "Continue")).toBeDisabled();
	await button(page, "Add GitHub sign-in for Zurg").click();
	// It says what the token can do before anybody types it.
	await expect(page.getByText("change all your private code")).toBeVisible();
	await page.getByLabel("GitHub name").fill("sam");
	await page.getByLabel("GitHub token").fill("github-token");
	await button(page, "Add account").click();
	await expect(page.getByText("github-token")).toHaveCount(0);
	// The other accounts can wait.
	await expect(button(page, "Skip the rest")).toBeEnabled();
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	expect(asks(asked).at(-1)).toMatchObject({
		setup: {
			typed: {
				"debrid.service": "torbox",
				"debrid.token": "debrid-token",
				"sign-in-zurg.name": "sam",
				"sign-in-zurg.token": "github-token",
			},
		},
	});
});

test("an app that must download alone isn't offered beside usenet", async ({
	page,
}) => {
	const choices = read<Choices>("choices");
	for (const app of choices.apps) delete app.also;
	await pretend(page, { ...all, setup: [{ body: choices }] });
	await walk(page, "Both", "Torrents");
	await expect(page.getByRole("radio", { name: /^Decypharr/ })).toBeChecked();
	await expect(page.getByRole("radio", { name: /^qBittorrent/ })).toBeVisible();
	await expect(page.getByRole("radio", { name: /^Zurg/ })).toHaveCount(0);
});

test("Zurg takes usenet too, so nothing else has to", async ({ page }) => {
	const asked = await pretend(page, { ...all, setup: [{ body: knowing() }] });
	await walk(page, "Both", "Torrents");
	await expect(page.getByRole("radio").first()).toBeChecked();
	await expect(page.getByRole("radio", { name: /^Zurg/ })).toBeChecked();
	await expect(yours(page)).not.toContainText("InfiniDysk");
	await onTo(page, "Accounts");
	// Croft writes its settings only once, so the provider can't wait.
	await expect(page.getByText(/^Croft needs .*usenet provider/)).toBeVisible();
	await button(page, "Add your debrid service").click();
	await page.getByLabel("Service").selectOption("Real-Debrid");
	await page.getByLabel("API token").fill("debrid-token");
	await button(page, "Add account").click();
	await button(page, "Add GitHub sign-in for Zurg").click();
	await page.getByLabel("GitHub name").fill("sam");
	await page.getByLabel("GitHub token").fill("github-token");
	await button(page, "Add account").click();
	await expect(button(page, "Continue")).toBeDisabled();
	await button(page, "Add your usenet provider").click();
	await page.getByLabel("Server address").fill("news.example.com");
	await page.getByLabel("Username").fill("sam");
	await page.getByLabel("Password", { exact: true }).fill("a-secret");
	await button(page, "Add account").click();
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	expect(asks(asked).at(-1)).toMatchObject({
		setup: { typed: { "usenet-provider.address": "news.example.com" } },
	});
	const sent = JSON.stringify(asks(asked).at(-1));
	expect(sent).toContain('"zurg"');
	expect(sent).not.toMatch(/"(infinidysk-v2|sabnzbd|qbittorrent)"/);
});

test("books come through an app that saves, beside one that streams", async ({
	page,
}) => {
	await pretend(page, all);
	await page.goto("/#/setup");
	await choice(page, "Books");
	await onTo(page, "Source");
	await choice(page, "Both");
	await next(page);
	await expect(page.getByRole("radio", { name: /^Zurg/ })).toBeChecked();
	await expect(
		page.getByText("Zurg only streams. SABnzbd saves your books."),
	).toBeVisible();
	await button(page, "Back").click();
	await choice(page, "Torrents");
	await next(page);
	await expect(page.getByText("qBittorrent saves your books")).toBeVisible();
	// That one shares files, so other people could see where it is.
	await onTo(page, "Extras");
	await expect(page.getByText("VPN for torrents")).toBeVisible();
});

test("new apps for torrents appear by themselves", async ({ page }) => {
	const asked = await pretend(page, { ...all, setup: [{ body: streaming() }] });
	await page.goto("/#/setup");
	await onTo(page, "Source");
	await expect(page.getByText("Streamed, or saved to your disk")).toBeVisible();
	await choice(page, "Torrents");
	await next(page);
	await expect(page.getByRole("radio", { name: /^Brook/ })).toBeChecked();
	await expect(page.getByRole("checkbox", { name: /^Digger/ })).toBeVisible();
	// What they find is of no use to an app that shares files itself.
	await choice(page, "qBittorrent");
	await expect(page.getByRole("checkbox", { name: /^Digger/ })).toHaveCount(0);
	await choice(page, "Brook");
	await choice(page, "Digger");
	await expect(yours(page)).toContainText("Stream");
	// Nobody else sees who streams, so only an app that shares files gets a VPN.
	await onTo(page, "Extras");
	await expect(page.getByText("VPN for torrents")).toHaveCount(0);
	await onTo(page, "Accounts");
	await button(page, "Add your debrid service").click();
	await page.getByLabel("API token").fill("a token");
	await button(page, "Add account").click();
	// Without a service, the browser says what is missing.
	await expect(button(page, "Add account")).toBeVisible();
	await page.getByLabel("Service").selectOption("Second Debrid");
	await page.getByRole("switch", { name: "Keep it for updates" }).click();
	await button(page, "Add account").click();
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	await expect(button(page, "Change scrapers")).toBeVisible();
	expect(asks(asked)[0]).toMatchObject({
		setup: {
			apps: [
				...["jellyfin", "seerr", "radarr", "sonarr", "prowlarr"],
				...["seeker", "digger", "brook", "bazarr"],
			],
			typed: {
				"debrid.service": "two",
				"debrid.token": "a token",
				"debrid.keep": "yes",
			},
		},
	});
});

test("a person picks their scrapers, and types each key once", async ({
	page,
}) => {
	const asked = await pretend(page, all);
	await walk(page, "Torrents", "Torrents");
	await expect(choiceOf(page, "StremThru")).toBeChecked();
	await expect(yours(page)).toContainText("Find4 apps");
	for (const name of ["Comet", "Debrid Media Manager"]) {
		await expect(choiceOf(page, name)).not.toBeChecked();
		await choice(page, name);
	}
	await expect(choiceOf(page, "Comet")).toHaveAccessibleName(
		/Many scrapers in one, such as Torrentio/,
	);
	// Croft runs Comet, and nobody has to run the other one.
	await expect(yours(page)).toContainText("Find5 apps");
	await onTo(page, "Accounts");
	await expect(page.getByText(/^Croft needs .*your DMM API key/)).toBeVisible();
	// Zurg wants the same key, so there is one question for both.
	await expect(page.getByRole("heading", { name: /DMM/ })).toHaveCount(1);
	await expect(page.getByText("From your DMM sponsorship")).toBeVisible();
	await button(page, "Add your DMM API key").click();
	await expect(
		page.getByText("gatekeeper.debridmediamanager.com"),
	).toBeVisible();
	await page.getByLabel("API key").fill("dmm-secret");
	await button(page, "Add account").click();
	await button(page, "Add your debrid service").click();
	await page.getByLabel("Service").selectOption("Real-Debrid");
	await page.getByLabel("API token").fill("debrid-token");
	await button(page, "Add account").click();
	await button(page, "Add GitHub sign-in for Zurg").click();
	await page.getByLabel("GitHub name").fill("sam");
	await page.getByLabel("GitHub token").fill("github-token");
	await button(page, "Add account").click();
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	await expect(
		page.getByText("StremThru, Comet, Debrid Media Manager"),
	).toBeVisible();
	await expect(page.getByText("dmm-secret")).toHaveCount(0);
	expect(asks(asked).at(-1)).toMatchObject({
		setup: {
			apps: expect.arrayContaining(["stremthru", "comet", "zurg"]),
			typed: { "scraper@dmm.key": "dmm-secret", "dmm.key": "dmm-secret" },
		},
	});
});

test("a scraper's key is for the scraper alone if no app wants it", async ({
	page,
}) => {
	const asked = await pretend(page, all);
	await walk(page, "Torrents", "Torrents");
	await choice(page, "Decypharr");
	await onTo(page, "Accounts");
	await expect(page.getByText(/DMM/)).toHaveCount(0);
	await backTo(page, "Torrents");
	await choice(page, "Debrid Media Manager");
	await onTo(page, "Accounts");
	await button(page, "Add your debrid service").click();
	await page.getByLabel("Service").selectOption("Real-Debrid");
	await page.getByLabel("API token").fill("debrid-token");
	await button(page, "Add account").click();
	// Without its key, the scraper couldn't work.
	await expect(button(page, "Continue")).toBeDisabled();
	await button(page, "Add your DMM API key").click();
	await page.getByLabel("API key").fill("dmm-secret");
	await button(page, "Add account").click();
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	const { setup } = asks(asked).at(-1) as {
		setup: { typed: Record<string, string> };
	};
	expect(setup.typed["scraper@dmm.key"]).toBe("dmm-secret");
	expect(setup.typed).not.toHaveProperty(["dmm.key"]);
});

test("scrapers are there only where they find something", async ({ page }) => {
	await pretend(page, all);
	await walk(page, "Torrents", "Torrents");
	await choice(page, "Debrid Media Manager");
	await choice(page, "qBittorrent");
	await expect(page.getByText("Which scrapers")).toHaveCount(0);
	await onTo(page, "Accounts");
	await expect(page.getByText(/DMM/)).toHaveCount(0);
	// These two find only films and shows.
	await backTo(page, "Library");
	await choice(page, "Music");
	await choice(page, "Films and TV");
	await onTo(page, "Torrents");
	await choice(page, "Zurg");
	await expect(choiceOf(page, "StremThru")).toBeVisible();
	await expect(choiceOf(page, "Comet")).toHaveCount(0);
	await expect(choiceOf(page, "Debrid Media Manager")).toHaveCount(0);
});

test("a reload starts over, because the choices are gone", async ({ page }) => {
	await pretend(page, {});
	await walk(page, "Usenet", "Server");
	await page.reload();
	await expect(title(page)).toHaveText("What do you want in it?");
});

test("a file that is far too big isn't read", async ({ page }) => {
	await pretend(page, all);
	await share(page, "Accounts");
	await button(page, "Add your VPN").click();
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
	await walk(page, "Usenet", "Review");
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

const speedOf = (page: Page, name: string) =>
	page.getByRole("radio", { name: new RegExp(`^${name}`) });

test("a new server starts with the speed that fits it", async ({ page }) => {
	const small: Choices = {
		...read<Choices>("choices"),
		machine: "This server has 4 GB of memory and an SD card.",
		fits: "light",
	};
	const asked = await pretend(page, { ...all, setup: [{ body: small }] });
	await walk(page, "Usenet", "Server");
	await expect(title(page)).toHaveText("How should it use this server?");
	await expect(page.getByText(small.machine)).toBeVisible();
	await expect(speedOf(page, "Light")).toBeChecked();
	await expect(page.getByText("Fits this server")).toHaveCount(1);
	await onTo(page, "Review");
	const speeds = () =>
		(asks(asked) as { setup: { speed?: string } }[]).map((a) => a.setup.speed);
	await expect.poll(speeds).toEqual(["light"]);

	await button(page, "Change speed").click();
	await choice(page, "Balanced");
	await next(page);
	await expect.poll(speeds).toEqual(["light", "balanced"]);
	await expect(page.getByText("Set their speed")).toBeVisible();
});

test("each line of the plan says what it does, and none comes twice", async ({
	page,
}) => {
	const plan = {
		...read<Plan>("setup-plan"),
		steps: read<Job>("setup-owner").steps.map((s) => ({ ...s, state: "todo" })),
	};
	await pretend(page, { ...all, plan: [{ body: plan }] });
	await walk(page, "Usenet", "Review");
	const lines = page
		.locator("main ol")
		.filter({ hasText: "Make the folders" })
		.getByRole("listitem");
	await expect(lines).toContainText([
		"Make the folders",
		"Download 7 apps",
		"Write their first settings",
		"Start them",
		"Link them to each other",
		"Check that the apps run",
		"Make the new Plex yours",
		"Connect Plex",
		"Set your login",
		"Connect Seerr",
		"Open Seerr on your home network",
		"In Plex, change its address at home",
		"Check that everything works",
	]);
	await expect(lines).toHaveCount(13);
	await expect(lines.filter({ hasText: "Can't be undone" })).toHaveText(
		/Make the new Plex yours/,
	);
});

test("the fastest is the usual one if Croft can't tell", async ({ page }) => {
	const unknown: Choices = {
		...read<Choices>("choices"),
		machine: "",
		fits: "",
	};
	await pretend(page, { ...all, setup: [{ body: unknown }] });
	await walk(page, "Usenet", "Server");
	await expect(speedOf(page, "Fastest")).toBeChecked();
	await expect(page.getByText("Fits this server")).toHaveCount(0);
	await expect(page.getByText("Croft looked at it")).toHaveCount(0);
});

test("apps without speed settings get no question about it", async ({
	page,
}) => {
	const asked = await pretend(page, all);
	await page.goto("/#/setup");
	await choice(page, "Films and TV");
	await choice(page, "Books");
	await onTo(page, "Books");
	await choice(page, "None");
	await onTo(page, "Server");
	await expect(title(page)).toHaveText("Where should it live?");
	await expect(speedOf(page, "Fastest")).toHaveCount(0);
	await onTo(page, "Review");
	await expect(page.getByText("What Croft will do")).toBeVisible();
	expect(asks(asked)[0]).not.toHaveProperty("setup.speed");
});
