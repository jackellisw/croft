import { readFileSync } from "node:fs";
import AxeBuilder from "@axe-core/playwright";
import { expect, type Page, type Route, type TestInfo } from "@playwright/test";
import type { Picture } from "@/model";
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
	settings: () => read("settings"),
	setup: () => read("choices"),
	plan: () => read("plan"),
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
	await page.route("/api/*", (route) => {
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
		if (m.type() === "error" && !/status of (403|409|500)/.test(m.text()))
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
