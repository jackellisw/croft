import { readFileSync } from "node:fs";
import AxeBuilder from "@axe-core/playwright";
import { expect, type Page, type Route, type TestInfo } from "@playwright/test";
import type { Picture, Try } from "@/model";
import type { Account, Choice, Choices } from "@/setup";
import type { Job, Scope } from "@/work";

// The answers come from the Go code, through "go test ./web -update".
export const read = <T = Record<string, unknown>>(name: string) =>
	JSON.parse(
		readFileSync(new URL(`${name}.json`, import.meta.url), "utf8"),
	) as T;

/** what Croft says about the stacks here, once the person has chosen one that Croft built */
export const chosen: Scope = {
	chosen: "croft",
	built: true,
	stacks: [{ name: "croft", apps: 9, folder: "/srv/media" }],
};

/** what it says about a stack that somebody made by hand, before anyone has chosen */
export const unchosen: Scope = {
	chosen: "",
	built: false,
	stacks: [
		{ name: "media", apps: 12, folder: "/home/sam/media" },
		{ name: "all containers", apps: 14, folder: "" },
	],
};

/** What Croft answers if a test doesn't say otherwise. */
const usual: Record<string, () => unknown> = {
	scope: () => chosen,
	picture: () => read("picture-working"),
	updates: () => read("updates"),
	catalog: () => read("catalog"),
	activity: () => read("activity"),
	requests: () => read("requests"),
	request: () => read("request-stuck"),
	storage: () => read("storage"),
	performance: () => read("performance"),
	speed: () => read("performance"),
	warm: () => read("warm"),
	several: () => ({ container: "", apps: 0, moved: false, unsure: false }),
	move: () => read("move"),
	try: () => ({
		...read<Try>("try"),
		of: null,
		choices: [],
	}),
	owner: () => null,
	connected: () => [],
	settings: () => read("settings"),
	open: () => ({ why: "", apps: [], stay: [] }),
	access: () => ({ on: false, address: "", problem: "" }),
	setup: () => read("choices"),
	plan: () => read("plan"),
	handoff: () => read("handoff-problem"),
};

export type Reply = { status?: number; body: unknown };

const send = (route: Route, { status = 200, body }: Reply) =>
	route.fulfill({
		status,
		contentType: "application/json",
		body: JSON.stringify(body),
	});

export const no = (status: number, error: string) => ({
	status,
	body: { error },
});

/** pretend answers in place of Croft. Each list is used in order, and its last answer stays. */
export async function pretend(
	page: Page,
	answers: { [path: string]: Reply[] | undefined },
) {
	const asked: { path: string; body: unknown }[] = [];
	await page.clock.setFixedTime("2026-12-21T21:32:30Z");
	await page.route("/api/**", (route) => {
		const path = new URL(route.request().url()).pathname.slice(5);
		const list = answers[path] ?? [{ body: usual[path]?.() ?? null }];
		const before = asked.filter((a) => a.path === path).length;
		asked.push({ path, body: route.request().postDataJSON() });
		return send(route, list[Math.min(before, list.length - 1)] as Reply);
	});
	return asked;
}

/** strict fails a test when the page crashes, or when the browser blocks something. */
export const strict = ({ page }: { page: Page }) => {
	page.on("pageerror", (e) => expect.soft(e.message).toBe(""));
	page.on("console", (m) => {
		if (m.type() === "error" && !/status of (401|403|409|500)/.test(m.text()))
			expect.soft(m.text()).toBe("");
	});
};

/** byHand is a stack with a problem that Croft can only give advice about. */
export function byHand(): Picture {
	const found = read<Picture>("picture-broken");
	const advice = "Clear the dead mount, then start rclone again.";
	const command = "sudo umount -l /srv/media/streams && docker restart rclone";
	return {
		...found,
		problems: found.problems.map((p) => ({
			...p,
			action: null,
			advice,
			command,
		})),
	};
}

/** building is a setup that is on its way: some steps are done, one is under way, and the rest wait. */
export function building(): Job {
	const job = read<Job>("setup-ready");
	const at = job.steps.findIndex((s) => s.command.startsWith("docker compose"));
	return {
		...job,
		running: true,
		worked: false,
		can_undo: false,
		say: "",
		finish: [],
		more: [],
		steps: job.steps.map((s, i) => ({
			...s,
			state: i < at ? "done" : i === at ? "now" : "todo",
		})),
	};
}

export const wireGuard = {
	name: "home.conf",
	mimeType: "text/plain",
	buffer: Buffer.from("[Interface]\nPrivateKey = a-secret\n"),
};

export const title = (page: Page) => page.getByRole("heading", { level: 1 });
export const button = (page: Page, name: string) =>
	page.getByRole("button", { name, exact: true });

/** fits checks the page for text past the edge and for accessibility, and takes its picture. */
export async function fits(page: Page, info: TestInfo) {
	const wider = await page.evaluate(
		() => document.documentElement.scrollWidth - innerWidth,
	);
	expect(wider, "pixels past the edge of the screen").toBeLessThanOrEqual(0);
	const { violations } = await new AxeBuilder({ page }).analyze();
	expect(violations.map((v) => `${v.id}: ${v.nodes[0]?.html}`)).toEqual([]);
	// A dialog covers the screen, so there is nothing to see below it.
	const over = await page.getByRole("dialog").count();
	await page.screenshot({
		path: info.outputPath("page.png"),
		fullPage: over === 0,
	});
}

const site = (id: string, name: string, at: string, address: string) => ({
	id,
	name,
	site: at,
	values: { address },
});

/** Services whose address Croft knows, by account. */
const known: Record<string, Account["known"]> = {
	"usenet-provider": ["Alpha", "Bravo", "Charlie", "Delta", "Echo"].map(
		(name) => {
			const id = name.toLowerCase();
			return site(id, name, `${id}.example.com`, `news.${id}.example.com`);
		},
	),
	"usenet-indexer": ["Foxtrot", "Golf"].map((name) => {
		const at = `${name.toLowerCase()}.example.com`;
		return site(name.toLowerCase(), name, at, `https://api.${at}`);
	}),
};

/** knowing is what Croft offers once it knows services by name. */
export function knowing(): Choices {
	const found = read<Choices>("choices");
	return {
		...found,
		accounts: found.accounts.map((a) =>
			known[a.id] ? { ...a, many: true, known: known[a.id] } : a,
		),
	};
}

const app = (more: Partial<Choice> & Pick<Choice, "id" | "name">): Choice => ({
	job: "scraper",
	source: "",
	short: "",
	say: "",
	usual: false,
	takes: null,
	accounts: [],
	...more,
});

/** streaming is what Croft offers once a pack can stream torrents, and others find them. */
export function streaming(): Choices {
	const found = knowing();
	return {
		...found,
		apps: [
			...found.apps
				.filter((a) => a.job !== "scraper" && a.source !== "debrid")
				.map((a) => (a.source === "torrents" ? { ...a, usual: false } : a)),
			app({
				id: "brook",
				name: "Brook",
				job: "download-client",
				source: "debrid",
				short: "Streams from your debrid service",
				say: "It streams.",
				usual: true,
				accounts: ["debrid"],
			}),
			app({ id: "seeker", name: "Seeker", short: "Searches free lists" }),
			app({ id: "digger", name: "Digger", short: "Many scrapers in one" }),
		],
		accounts: [
			...found.accounts.filter((a) => a.id !== "debrid"),
			{
				id: "debrid",
				name: "Your debrid service",
				say: "Your account page on its website shows a token.",
				fields: [
					{
						id: "service",
						name: "Service",
						note: "",
						secret: false,
						usual: "",
						options: [
							{ id: "one", name: "First Debrid" },
							{ id: "two", name: "Second Debrid" },
						],
					},
					{
						id: "token",
						name: "API token",
						note: "",
						secret: true,
						usual: "",
					},
					{
						id: "keep",
						name: "Keep it for updates",
						note: "Otherwise Croft asks again.",
						secret: false,
						usual: "",
						options: [{ id: "yes", name: "Yes" }],
						optional: true,
					},
				],
			},
		],
	};
}

/** next goes on to the next step. */
export async function next(page: Page) {
	const at = page.locator("[aria-current=step]");
	const name = (await at.textContent()) ?? "";
	await page
		.locator("footer")
		.getByRole("button", { name: /^(Continue|Skip the rest)$/ })
		.click();
	// The step changes a moment after the click. Without this, a second click can land on the wrong one.
	await expect(at).not.toHaveText(name);
}

/** onTo goes to a step, and takes everything on the way as it is. */
export async function onTo(page: Page, step: string) {
	const at = page.locator("[aria-current=step]");
	while ((await at.textContent()) !== step) await next(page);
}
