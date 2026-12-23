import { expect, type Page, test } from "@playwright/test";
import type { Try } from "@/model";
import type { Plan } from "@/work";
import {
	building,
	button,
	byHand,
	chosen,
	fits,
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

// Every page and dialog, at the sizes and in the colours that people use. Each
// one must fit its screen and pass the accessibility check.

test.beforeEach(strict);

type View = {
	at: string;
	answers?: Parameters<typeof pretend>[1];
	before?: (page: Page) => Promise<void>;
};

const picture = (name: string) => ({ picture: [{ body: read(name) }] });
const speed = (name: string) => ({
	performance: [{ body: read(`performance-${name}`) }],
});
/** the page with its speed settings, in another state than the usual one */
const setting = (name: string): View => ({
	at: "/#/performance",
	answers: { performance: [{ body: read(name) }] },
	before: async (page) => {
		const more = button(page, "See what it sets");
		if (await more.count()) await more.click();
		await expect(page.getByText("room left on disk")).toBeVisible();
	},
});
/** a speed plan, which starts with something on the page */
const planned = (name: string, start: View["before"]): View => ({
	at: "/#/performance",
	answers: { plan: [{ body: read(name) }] },
	before: async (page) => {
		await start?.(page);
		await expect(page.getByLabel("Croft password")).toBeVisible();
	},
});
const askConnections = (page: Page) => button(page, "Use more").click();
const busy = picture("picture-warning");
const none = {
	scope: [{ body: unchosen }, { body: null }, { body: chosen }],
};
const planOf = (kind: Plan["kind"], title: string) => ({
	plan: [{ body: { ...read<Plan>("plan"), kind, title } }],
});
const dialog = (page: Page) => page.getByRole("dialog");

/** fix opens the plan for the worst problem, and approves it. */
async function fix(page: Page, approve = true) {
	await button(page, "Fix it").click();
	const password = page.getByLabel("Croft password");
	if (!approve) return expect(password).toBeVisible();
	await password.fill("a good one");
	await page.keyboard.press("Enter");
}

/** handOver gives Croft the VPN file, which can't wait. */
async function handOver(page: Page) {
	await button(page, "Add your VPN").click();
	await page.getByLabel("WireGuard file").setInputFiles(wireGuard);
}

const pick = async (page: Page, ...names: string[]) => {
	for (const name of names)
		await page
			.locator("label")
			.filter({ has: page.getByText(name, { exact: true }) })
			.click();
};

const addProvider = async (page: Page, address: string) => {
	await button(page, "Add another provider").click();
	await page.getByLabel("Server address").fill(address);
	await page.getByLabel("Username").fill("sam");
	await page.getByLabel("Password", { exact: true }).fill("not for you");
	await button(page, "Add provider").click();
};

/** What a person does on each step of the wizard who wants everything. */
const wizard: [step: string, does?: (page: Page) => Promise<void>][] = [
	["Library", (page) => pick(page, "Music", "Books")],
	["Watch"],
	["Music"],
	["Books"],
	["Source", (page) => pick(page, "Both")],
	["Torrents"],
	["Usenet", (page) => pick(page, "Alpha", "Bravo", "Foxtrot")],
	["Extras"],
	["Quality"],
	["Accounts", handOver],
	["Server"],
	["Review"],
];

/**
 * setup goes through the wizard as far as one of its steps. The usual app for
 * torrents takes usenet too, so another one leaves more to ask for.
 */
const setup = (
	step: string,
	before?: View["before"],
	found = knowing(),
	torrents = "qBittorrent",
): View => ({
	at: "/#/setup",
	answers: {
		...none,
		setup: [{ body: found }],
		plan: [{ body: read("setup-plan") }],
		approve: [{ body: building() }],
		job: [{ body: null }, { body: building() }],
	},
	before: async (page) => {
		for (const [name, does] of wizard) {
			await onTo(page, name);
			if (name === step) break;
			if (name === "Torrents") await pick(page, torrents);
			await does?.(page);
		}
		await before?.(page);
	},
});

const trial = (name: string) => ({ try: [{ body: read(name) }] });
/** a trial's page with one of its plans open */
const trialPlan = (state: string, plan: string, press: string): View => ({
	at: "/#/try/plex/on",
	answers: { ...trial(state), plan: [{ body: read(plan) }] },
	before: async (page) => {
		await button(page, press).click();
		await expect(page.getByLabel("Croft password")).toBeVisible();
	},
});
/** the trial's own job, once a person said yes */
const trialJob = (name: string, says: string): View => ({
	at: "/#/try/plex",
	answers: {
		...trial("try"),
		plan: [{ body: read("plan-try") }],
		approve: [{ body: read(name) }],
		job: [{ body: null }, { body: read(name) }],
	},
	before: async (page) => {
		await button(page, "Try Plex").click();
		await page.getByLabel("Name for the new login").fill("sam");
		await page
			.getByLabel("Password for the new login")
			.fill("made-up-password");
		await page.getByLabel("Code from Plex").fill("claim-made-up");
		await page.getByLabel("Croft password").fill("a good one");
		await dialog(page).getByRole("button", { name: "Try Plex" }).click();
		await expect(dialog(page)).toContainText(says);
	},
});

/** Another media server next to the first, in every state. */
const trials: Record<string, View> = {
	try: { at: "/#/try/plex", answers: trial("try") },
	"try-on": { at: "/#/try/plex/on", answers: trial("try-on") },
	"try-looking": {
		at: "/#/try/plex/on",
		answers: { ...trial("try-on"), job: [{ body: read("job-try-waiting") }] },
	},
	"try-ready": { at: "/#/try/plex/on", answers: trial("try-ready") },
	"try-broken": {
		at: "/#/try/plex/on",
		answers: {
			try: [
				{
					body: {
						...read<Try>("try-ready"),
						copied: "warning",
						with: {
							...read<Try>("try-ready").with,
							titles: 212,
							told: "warning",
							tested: "2026-12-21T21:32:00Z",
							problem: "Plex can't read Sintel.",
						},
					},
				},
			],
		},
	},
	"try-main": { at: "/#/try/plex/main", answers: trial("try-main") },
	"try-refused": { at: "/#/try/plex", answers: trial("try-refused") },
	"try-row-looking": {
		at: "/",
		answers: { ...trial("try-on"), job: [{ body: read("job-try-waiting") }] },
	},
	"try-row": { at: "/", answers: trial("try-on") },
	"try-row-ready": { at: "/", answers: trial("try-ready") },
	"try-app": { at: "/#/apps/jellyfin", answers: trial("try") },
	"try-app-on": { at: "/#/apps/jellyfin", answers: trial("try-on") },
	"try-app-keyless": { at: "/#/apps/jellyfin", answers: trial("try-keyless") },
	"try-plan": {
		at: "/#/try/plex",
		answers: { ...trial("try"), plan: [{ body: read("plan-try") }] },
		before: async (page) => {
			await button(page, "Try Plex").click();
			await expect(page.getByLabel("Code from Plex")).toBeVisible();
		},
	},
	"try-plan-main": trialPlan(
		"try-ready",
		"plan-try-main",
		"Make it my main one",
	),
	"try-plan-back": trialPlan("try-main", "plan-try-back", "Switch back"),
	"try-plan-stop": trialPlan("try-ready", "plan-try-stop", "Stop trying"),
	"try-plan-wipe": {
		...trialPlan("try-ready", "plan-try-stop", "Stop trying"),
		answers: {
			...trial("try-ready"),
			plan: [{ body: read("plan-try-stop") }, { body: read("plan-try-wipe") }],
		},
		before: async (page) => {
			await button(page, "Stop trying").click();
			await page.getByText("Delete Plex's settings too").click();
			await expect(
				page.getByText("Set up Plex again from the start"),
			).toBeVisible();
		},
	},
	"try-job": trialJob("job-try", "Plex runs next to Jellyfin"),
	"try-job-waiting": trialJob("job-try-waiting", "Waiting for Plex"),
};

const views: Record<string, View> = {
	move: { at: "/#/move" },
	"move-stay": {
		at: "/#/move",
		before: (page) => button(page, "See them").click(),
	},
	"move-refused": {
		at: "/#/move",
		answers: { move: [{ body: read("move-refused") }] },
	},
	"move-plan": {
		at: "/#/move",
		answers: { plan: [{ body: read("plan-move") }] },
		before: async (page) => {
			await button(page, "See the steps").click();
			await expect(page.getByLabel("Croft password")).toBeVisible();
		},
	},
	"move-done": {
		at: "/#/move/done",
		answers: { move: [{ body: read("move-done") }] },
	},
	"move-back": {
		at: "/#/move/done",
		answers: {
			move: [{ body: read("move-done") }],
			plan: [{ body: read("plan-move-back") }],
		},
		before: async (page) => {
			await button(page, "Go back").click();
			await expect(page.getByLabel("Croft password")).toBeVisible();
		},
	},
	"move-row": {
		at: "/",
		answers: {
			several: [
				{ body: { container: "media", apps: 6, moved: false, unsure: false } },
			],
		},
	},
	"move-row-alone": {
		at: "/",
		answers: {
			scope: [{ body: { ...chosen, chosen: "media", built: false } }],
			picture: [{ body: { ...read<object>("picture-working"), apps: [] } }],
			several: [
				{ body: { container: "media", apps: 6, moved: false, unsure: false } },
			],
		},
	},
	...trials,
	home: { at: "/", answers: busy },
	broken: { at: "/", answers: picture("picture-broken") },
	calm: { at: "/", answers: { updates: [{ body: [] }] } },
	stopped: { at: "/", answers: picture("picture-stopped") },
	keyless: { at: "/", answers: picture("picture-keyless") },
	untested: { at: "/", answers: picture("picture-untested") },
	many: { at: "/", answers: picture("picture-many") },
	welcome: { at: "/", answers: none },
	"welcome-stacks": {
		at: "/",
		answers: none,
		before: (page) => button(page, "Look after one I already have").click(),
	},
	"no-croft": {
		at: "/",
		answers: { picture: [no(500, "Docker didn't answer. Is it running?")] },
	},
	apps: { at: "/#/apps", answers: busy },
	"apps-look": {
		at: "/#/apps",
		answers: busy,
		before: (page) =>
			page.getByRole("radio", { name: /^Needs a look/ }).click(),
	},
	app: { at: "/#/apps/radarr", answers: busy },
	add: { at: "/#/apps/add", answers: busy },
	"add-plan": {
		at: "/#/apps/add",
		answers: { ...busy, plan: [{ body: read("setup-plan") }] },
		before: (page) => button(page, "Set up Plex").click(),
	},
	"checks-only": {
		at: "/#/apps/add",
		answers: busy,
		before: (page) => button(page, "Tautulli: checks only").click(),
	},
	requests: {
		at: "/#/requests",
		answers: { ...busy, request: [{ body: read("request-series") }] },
	},
	"request-series": {
		at: "/#/requests?pick=tv%2FPioneer+One+%282010%29",
		answers: { ...busy, request: [{ body: read("request-series") }] },
	},
	"request-stuck": {
		at: "/#/requests?pick=film%2FBig+Buck+Bunny+%282008%29",
		answers: busy,
	},
	"request-failed": {
		at: "/#/requests?pick=film%2FCosmos+Laundromat+%282015%29",
		answers: { ...busy, request: [{ body: read("request-failed") }] },
	},
	"request-ready": {
		at: "/#/requests?pick=film%2FSintel+%282010%29",
		answers: { ...busy, request: [{ body: read("request-ready") }] },
	},
	"request-album": {
		at: "/#/requests?pick=music%2FGhosts+I-IV+%282008%29",
		answers: { ...busy, request: [{ body: read("request-album") }] },
	},
	"request-book": {
		at: "/#/requests?pick=book%2FFrankenstein+%281818%29",
		answers: { ...busy, request: [{ body: read("request-book") }] },
	},
	"requests-nothing": {
		at: "/#/requests",
		answers: {
			requests: [
				{ body: { why: "", kinds: ["film"], items: [], unnamed: [] } },
			],
		},
	},
	storage: { at: "/#/storage" },
	performance: { at: "/#/performance" },
	"performance-untested": { at: "/#/performance", answers: speed("untested") },
	"performance-failed": { at: "/#/performance", answers: speed("failed") },
	"performance-compared": { at: "/#/performance", answers: speed("compared") },
	"performance-running": {
		at: "/#/performance",
		answers: {
			performance: [
				{ body: { ...read<object>("performance-untested"), running: true } },
			],
		},
	},
	...Object.fromEntries(
		["off", "limit", "blind", "cant", "nobody"].map((name) => [
			`performance-warm-${name}`,
			{
				at: "/#/performance",
				answers: { warm: [{ body: read(`warm-${name}`) }] },
			},
		]),
	),
	"performance-warm-lost": {
		at: "/#/performance",
		answers: { warm: [no(500, "docker didn't answer")] },
	},
	"performance-no-apps": {
		at: "/#/performance",
		answers: picture("picture-nothing"),
	},
	"performance-sets": setting("performance"),
	"performance-custom": setting("performance-custom"),
	"performance-unseen": setting("performance-unseen"),
	"performance-locked": setting("performance-locked"),
	"speed-plan": planned("plan-speed", (page) =>
		page.getByRole("button", { name: /^Fastest/ }).click(),
	),
	connections: { at: "/#/performance", before: askConnections },
	"connections-plan": planned("plan-connections", async (page) => {
		await askConnections(page);
		await page.getByLabel("Connections").fill("50");
		await button(page, "See the plan").click();
	}),
	speed: {
		at: "/#/performance",
		answers: speed("untested"),
		before: (page) => button(page, "Test speed").click(),
	},
	"speed-done": {
		at: "/#/performance",
		answers: speed("untested"),
		before: async (page) => {
			await button(page, "Test speed").click();
			await dialog(page).getByRole("button", { name: "Test speed" }).click();
			await expect(dialog(page)).toContainText("Speed measured");
		},
	},
	activity: { at: "/#/activity" },
	settings: { at: "/#/settings", answers: busy },
	password: {
		at: "/#/settings",
		answers: busy,
		before: (page) => button(page, "Change the Croft password").click(),
	},
	access: {
		at: "/#/settings",
		before: (page) => page.getByRole("switch").click(),
	},
	"access-on": {
		at: "/#/settings",
		answers: {
			access: [
				{ body: { on: true, address: "http://192.168.1.5:4747", problem: "" } },
			],
		},
	},
	"sign-in": { at: "/", answers: { scope: [no(401, "Sign in first.")] } },
	"sign-in-wrong": {
		at: "/",
		answers: {
			scope: [no(401, "Sign in first.")],
			signin: [no(403, "That isn't the Croft password.")],
		},
		before: async (page) => {
			await page.getByLabel("Croft password").fill("a bad one");
			await page.getByLabel("Croft password").press("Enter");
			await expect(page.getByRole("alert")).toBeVisible();
		},
	},
	problem: {
		at: "/",
		answers: picture("picture-broken"),
		before: async (page) => {
			await button(page, "rclone stopped").click();
			await button(page, "What Croft saw").click();
		},
	},
	"problem-advice": {
		at: "/",
		answers: { picture: [{ body: byHand() }] },
		before: (page) => button(page, "What to do").click(),
	},
	key: {
		at: "/",
		answers: picture("picture-keyless"),
		before: (page) => button(page, "Add key").click(),
	},
	test: {
		at: "/",
		answers: picture("picture-untested"),
		before: (page) => button(page, "Test playback").first().click(),
	},
	fix: {
		at: "/",
		answers: picture("picture-broken"),
		before: async (page) => {
			await fix(page, false);
			await button(page, "Show commands").click();
		},
	},
	"fix-wrong": {
		at: "/",
		answers: {
			...picture("picture-broken"),
			approve: [no(403, "That isn't the Croft password. Nothing has changed.")],
		},
		before: async (page) => {
			await fix(page);
			await expect(page.getByRole("alert")).toBeVisible();
		},
	},
	...Object.fromEntries(
		["job-running", "job-worked", "job-back"].map((name): [string, View] => [
			name,
			{
				at: "/",
				answers: {
					...picture("picture-broken"),
					approve: [{ body: read(name) }],
					job: [{ body: null }, { body: read(name) }],
				},
				before: async (page) => {
					await fix(page);
					await expect(dialog(page).getByRole("progressbar")).toBeVisible();
				},
			},
		]),
	),
	update: {
		at: "/#/apps/radarr",
		answers: { ...busy, ...planOf("update", "Update Radarr.") },
		before: (page) => button(page, "Update to 7.0.3").click(),
	},
	remove: {
		at: "/#/apps/sabnzbd",
		answers: { ...busy, plan: [{ body: read("plan-finish") }] },
		before: (page) => button(page, "Remove").click(),
	},
	"remove-now": {
		at: "/#/apps/sabnzbd",
		answers: {
			...busy,
			plan: [{ body: read("plan-finish") }, { body: read("plan-remove") }],
		},
		before: async (page) => {
			await button(page, "Remove").click();
			await page.getByText("Remove it now").click();
			await expect(page.getByText("Stop SABnzbd and remove it")).toBeVisible();
		},
	},
	"search-again": {
		at: "/#/requests?pick=film%2FBig+Buck+Bunny+%282008%29",
		answers: { plan: [{ body: read("plan-search") }] },
		before: async (page) => {
			await button(page, "Search again").click();
			await button(page, "Show commands").click();
		},
	},
	searched: {
		at: "/#/requests?pick=film%2FBig+Buck+Bunny+%282008%29",
		answers: {
			plan: [{ body: read("plan-search") }],
			approve: [{ body: read("job-searched") }],
			job: [{ body: null }, { body: read("job-searched") }],
		},
		before: async (page) => {
			await button(page, "Search again").click();
			await page.getByLabel("Croft password").fill("a good one");
			await page.keyboard.press("Enter");
			await expect(page.getByText("Radarr took the search")).toBeVisible();
		},
	},
	undo: {
		at: "/#/activity?pick=5",
		answers: planOf("undo", "Undo the update of Sonarr."),
		before: (page) => button(page, "Undo").click(),
	},
	"setup-library": setup("Library", (page) => pick(page, "Music", "Books")),
	"setup-watch": setup("Watch"),
	"setup-music": setup("Music"),
	"setup-books": setup("Books"),
	"setup-books-all": setup("Books", async (page) => {
		await button(page, "Show 4 more").click();
	}),
	"setup-source": setup("Source", (page) => pick(page, "Both")),
	"setup-torrents": setup("Torrents", undefined, streaming()),
	"setup-usenet": setup("Usenet"),
	"setup-usenet-all": setup("Usenet", async (page) => {
		await pick(page, "Alpha", "Foxtrot");
		await button(page, "Show 2 more").click();
	}),
	"setup-another": setup("Usenet", async (page) => {
		await pick(page, "Alpha");
		await addProvider(page, "news.a-rather-long-name.example.com");
		await button(page, "Add another provider").click();
		await page.getByLabel("Server address").fill("https://news.example.com");
		await page.getByLabel("Port").fill("119");
		await button(page, "Add provider").click();
		await expect(page.getByText("Leave out https://")).toBeVisible();
	}),
	"setup-another-added": setup("Usenet", async (page) => {
		await pick(page, "Alpha");
		await addProvider(page, "news.a-rather-long-name.example.com");
		await addProvider(page, "news.example.com");
		await button(page, "Edit news.example.com").click();
		await button(page, "Add another indexer").click();
	}),
	"setup-extras": setup("Extras"),
	"setup-quality": setup("Quality"),
	"setup-accounts": setup("Accounts", async (page) => {
		await handOver(page);
		await button(page, "Add Bravo").click();
	}),
	"setup-accounts-choose": setup(
		"Accounts",
		(page) => button(page, "Add your debrid service").click(),
		streaming(),
		"Brook",
	),
	"setup-usenet-real": {
		at: "/#/setup",
		answers: { ...none, setup: [{ body: read("choices") }] },
		before: async (page) => {
			await onTo(page, "Source");
			await pick(page, "Usenet");
			await onTo(page, "Usenet");
			await pick(page, "Newshosting", "Eweka", "NZBgeek");
		},
	},
	"setup-torrents-real": setup("Torrents", async (page) => {
		await button(page, "Back").click();
		await pick(page, "Torrents");
		await next(page);
	}),
	"setup-accounts-real": {
		at: "/#/setup",
		answers: { ...none, setup: [{ body: knowing() }] },
		before: async (page) => {
			await onTo(page, "Source");
			await pick(page, "Torrents");
			await onTo(page, "Accounts");
			await button(page, "Add GitHub sign-in for Zurg").click();
		},
	},
	"setup-server": setup("Server"),
	"setup-review": setup("Review", async (page) => {
		await expect(page.getByText("What Croft will do")).toBeVisible();
	}),
	"setup-running": setup("Review", async (page) => {
		await page.getByLabel("Croft password").fill("a good one");
		await button(page, "Set up my server").click();
		await expect(title(page)).toHaveText("Setting up your server");
	}),
	"setup-done": {
		at: "/#/setup",
		answers: { job: [{ body: read("setup-ready") }] },
	},
};

const phone = { width: 390, height: 844, colorScheme: "dark" } as const;
const laptop = { width: 1024, height: 768, colorScheme: "dark" } as const;
const wide = { width: 1440, height: 900, colorScheme: "dark" } as const;
const light = { width: 1440, height: 900, colorScheme: "light" } as const;

// A dialog, or a page in another state, has the same layout as its page. Two views show enough.
const inFull =
	/^(home|move|move-done|try|try-ready|sign-in|welcome|apps|app|add|requests|storage|performance|activity|settings|setup-[a-z]+)$/;
const sizesOf = (name: string) =>
	Object.entries(
		inFull.test(name) ? { phone, laptop, wide, light } : { phone, light },
	);

for (const [name, { at, answers = {}, before }] of Object.entries(views))
	for (const [size, { colorScheme, ...viewport }] of sizesOf(name))
		test(`${name} ${size}`, async ({ page }, info) => {
			await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
			await page.setViewportSize(viewport);
			await pretend(page, answers);
			await page.goto(at);
			await expect(page.getByRole("heading").first()).toBeVisible();
			await page.waitForLoadState("networkidle");
			await before?.(page);
			await fits(page, info);
		});
