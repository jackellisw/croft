import { readFileSync } from "node:fs";
import AxeBuilder from "@axe-core/playwright";
import { expect, type Page, type Route, type TestInfo } from "@playwright/test";

// The answers come from the Go code, through "go test ./web -update".
export const read = (name: string) =>
	JSON.parse(
		readFileSync(new URL(`${name}.json`, import.meta.url), "utf8"),
	) as Record<string, unknown>;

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
		const list = answers[path] ?? [
			path === "check" ? { body: read("fixable") } : { body: null },
		];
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
	await page.screenshot({
		path: info.outputPath("page.png"),
		fullPage: true,
	});
}
