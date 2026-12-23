import { expect, type Page, test } from "@playwright/test";
import type { Event } from "@/model";
import type { Job, Plan } from "@/work";
import {
	button,
	chosen,
	fits,
	next,
	onTo,
	pretend,
	read,
	strict,
	title,
	unchosen,
} from "./pretend";

test.beforeEach(strict);

const waiting = read<Job>("setup-waiting");
const unfinished = read<Job>("setup-unfinished");
const wait = "Waiting for Zurg to load its library";
const long = "This can take over an hour. New films can't come in before that";

/** done is the same job at the end, once Croft has done the last steps too. */
const done: Job = {
	...waiting,
	running: false,
	waiting: false,
	worked: true,
	can_undo: true,
	say: "Your apps are running.",
	steps: waiting.steps.map((s) => ({ ...s, state: "done" })),
};

const line = (page: Page, text: string) =>
	page.locator("main li").filter({ hasText: text });

for (const [name, size] of Object.entries({
	wide: { width: 1280, height: 900 },
	phone: { width: 390, height: 844 },
}))
	test(`a stack that waits says for what, on a ${name} screen`, async ({
		page,
	}, info) => {
		await page.setViewportSize(size);
		await pretend(page, { job: [{ body: waiting }] });
		await page.goto("/#/setup");
		await expect(title(page)).toHaveText("Your apps are running");
		await expect(line(page, wait)).toContainText(long);
		await expect(line(page, wait)).not.toContainText("Done");
		await expect(line(page, "Link it to the others").first()).toContainText(
			"Waiting",
		);
		await expect(page.getByText("Your server is set up")).toHaveCount(0);
		// What a person has to do can start already, and has none of Croft's own work.
		await expect(
			page.getByRole("link", { name: "Open Jellyfin" }),
		).toBeVisible();
		await expect(page.getByText("as its library folder")).toHaveCount(0);
		await fits(page, info);
	});

test("the wait ends by itself, and then the server is set up", async ({
	page,
}) => {
	const asked = await pretend(page, {
		job: [{ body: waiting }, { body: done }],
	});
	await page.goto("/#/setup");
	await expect(title(page)).toHaveText("Your apps are running");
	// The apps run now, so the page looks at them without being asked.
	const looks = () => asked.filter((a) => a.path === "picture").length;
	await expect.poll(looks).toBe(2);
	await expect(title(page)).toHaveText("Your server is set up", {
		timeout: 15_000,
	});
	await expect(page.getByText(wait)).toHaveCount(0);
});

test("Croft can be used while it waits", async ({ page }) => {
	const events = read<Event[]>("activity");
	const first = events[0] as Event;
	await pretend(page, {
		job: [{ body: waiting }],
		activity: [
			{
				body: [
					{
						...first,
						result: "unfinished",
						say: "Your apps are running. The last steps wait for Zurg.",
						can_undo: true,
					},
					...events.slice(1),
				],
			},
		],
	});
	await page.goto("/");
	await expect(page.getByText(wait)).toBeVisible();
	await expect(page.getByText("Croft is changing something")).toHaveCount(0);
	await button(page, "See progress").click();
	await expect(page.getByRole("dialog")).toContainText(long);
	await page.keyboard.press("Escape");
	await page.goto(`/#/activity?pick=${first.id}`);
	await expect(page.getByText("The last steps wait for Zurg.")).toBeVisible();
	await expect(button(page, "Undo")).toBeVisible();
});

test("a setup that isn't finished doesn't look finished", async ({
	page,
}, info) => {
	await pretend(page, { job: [{ body: unfinished }] });
	await page.goto("/#/setup");
	await expect(title(page)).toHaveText("Your apps are running");
	await expect(
		page.getByText("Zurg wasn't ready after 6 hours."),
	).toBeVisible();
	await expect(page.getByText("Your server is set up")).toHaveCount(0);
	await expect(line(page, "Wait for Zurg").first()).toContainText("Waiting");
	await expect(
		page.getByText("croft setup /srv/media/croft.yaml"),
	).toBeVisible();
	await expect(
		page.getByText("Then in Prowlarr, switch StremThru on."),
	).toBeVisible();
	await fits(page, info);
});

test("the plan shows the wait before the person approves it", async ({
	page,
}) => {
	await pretend(page, {
		scope: [{ body: unchosen }, { body: null }, { body: chosen }],
		plan: [{ body: read<Plan>("setup-slow-plan") }],
		approve: [{ body: waiting }],
		job: [{ body: null }, { body: waiting }],
	});
	await page.goto("/#/setup");
	await onTo(page, "Source");
	await page.locator("label").filter({ hasText: "Usenet" }).first().click();
	await next(page);
	await onTo(page, "Review");
	const card = page.locator("main");
	await expect(card).toContainText("Wait for Zurg to load its library");
	await expect(card).toContainText("This can take over an hour");
	await expect(card).toContainText("Wait for StremThru to fill its own list");
	await page.getByLabel("Croft password").fill("a good one");
	await page.keyboard.press("Enter");
	await expect(page.getByText(wait)).toBeVisible();
	await expect(title(page)).toHaveText("Your apps are running");
});
