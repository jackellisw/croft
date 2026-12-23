import { expect, type Page, test } from "@playwright/test";
import type { Handoff, Picture } from "@/model";
import type { Job, Plan } from "@/work";
import {
	building,
	button,
	byHand,
	fits,
	no,
	onTo,
	pretend,
	type Reply,
	read,
	strict,
	title,
} from "./pretend";

// The text about a problem or a job, for the person's own AI agent.

test.beforeEach(strict);

const name = "Hand issue to agent";
const broken = read<Picture>("picture-broken");
const problem = broken.problems[0];
const text = read<Handoff>("handoff-problem");
const aboutJob = read<Handoff>("handoff-job");
const back = read<Job>("job-back");
const note =
	"Croft couldn't ask your apps which providers and indexers you use. Their names can still be in this text, so read it before you share it.";

const dialog = (page: Page) => page.getByRole("dialog");
const heading = (page: Page) => dialog(page).getByRole("heading").first();
const box = (page: Page) =>
	page.getByRole("region", { name: "Text for your agent" });
const close = (page: Page) => button(page, "Close").last();
type Asked = Awaited<ReturnType<typeof pretend>>;
const handed = (asked: Asked) =>
	asked.filter((a) => a.path === "handoff").map((a) => a.body);

type Answers = Parameters<typeof pretend>[1];

/** opened shows the worst problem, with the button that this is about. */
async function opened(page: Page, answers: Answers = {}, found = broken) {
	const asked = await pretend(page, { picture: [{ body: found }], ...answers });
	await page.goto("/");
	await button(page, problem?.title ?? "").click();
	await expect(button(page, name)).toBeVisible();
	return asked;
}

/** waiting holds back the answer about the text until the test lets it go. */
async function waiting(page: Page, reply: Reply = { body: text }) {
	let answer = () => {};
	const held = new Promise<void>((done) => {
		answer = done;
	});
	await page.route("/api/handoff", async (route) => {
		await held;
		// The page may have stopped waiting.
		await route
			.fulfill({ status: reply.status ?? 200, json: reply.body })
			.catch(() => {});
	});
	return answer;
}

/** pastes checks what the person gets when they paste. */
async function pastes(page: Page, wanted: string) {
	await page.evaluate(() => {
		const field = document.createElement("textarea");
		field.id = "paste";
		document.querySelector("[role=dialog]")?.append(field);
		field.focus();
	});
	await page.keyboard.press("ControlOrMeta+V");
	await expect(page.locator("#paste")).toHaveValue(wanted);
}

/** On http://192.168.1.x the browser has no navigator.clipboard. */
const insecure = (page: Page) =>
	page.addInitScript(() =>
		Object.defineProperty(navigator, "clipboard", { value: undefined }),
	);
const refuses = (page: Page) =>
	page.addInitScript(() => {
		document.execCommand = () => false;
	});
const selected = (page: Page) =>
	page.evaluate(() => getSelection()?.toString() ?? "");

test("a person copies a problem for their agent", async ({ page, context }) => {
	await context.grantPermissions(["clipboard-read", "clipboard-write"]);
	const asked = await opened(page);
	await expect(button(page, "Fix it").last()).toBeVisible();
	expect(handed(asked)).toEqual([]);
	await button(page, name).click();
	await expect(heading(page)).toHaveText(name);
	await expect(dialog(page)).toContainText(
		"Copy this, then paste it into your AI agent.",
	);
	await expect(dialog(page)).toContainText(
		"Croft hides keys and passwords. Read it before you paste it.",
	);
	expect(await box(page).textContent()).toBe(text.text);
	await button(page, "Copy").click();
	await expect(button(page, "Copied")).toBeFocused();
	await expect(page.getByRole("status").getByText("Copied")).toHaveCount(1);
	await pastes(page, text.text);
	expect(handed(asked)).toEqual([{ problem: problem?.id }]);
});

test("the row in the list keeps its one button", async ({ page }) => {
	const asked = await pretend(page, { picture: [{ body: byHand() }] });
	await page.goto("/");
	await expect(button(page, "What to do").first()).toBeVisible();
	await expect(button(page, name)).toHaveCount(0);
	await button(page, "What to do").first().click();
	// Croft has no action for this one, so the button is alone.
	const foot = dialog(page).getByRole("button", { name }).locator("..");
	await expect(foot.getByRole("button")).toHaveText([name]);
	await button(page, name).click();
	await expect(box(page)).toBeVisible();
	expect(handed(asked)).toEqual([{ problem: problem?.id }]);
});

test("it copies on a page without https", async ({ page }) => {
	await insecure(page);
	await opened(page);
	await button(page, name).click();
	await button(page, "Copy").click();
	await expect(button(page, "Copied")).toBeFocused();
	expect(await selected(page)).toBe("");
	await pastes(page, text.text);
});

test("if the browser copies nothing, the text is selected", async ({
	page,
}) => {
	await insecure(page);
	await refuses(page);
	await opened(page);
	await button(page, name).click();
	await button(page, "Copy").click();
	await expect(
		dialog(page).getByText("Press Ctrl+C or Cmd+C to copy it."),
	).toBeVisible();
	await expect(button(page, "Copied")).toHaveCount(0);
	expect((await selected(page)).trim()).toBe(text.text.trim());
});

test("a command is copied the same way", async ({ page }) => {
	await insecure(page);
	const found = byHand();
	await opened(page, {}, found);
	await button(page, "Copy command").click();
	await expect(button(page, "Copied")).toBeVisible();
	await pastes(page, found.problems[0]?.command ?? "");
});

test("a command that can't be copied is selected", async ({ page }) => {
	await insecure(page);
	await refuses(page);
	const found = byHand();
	await opened(page, {}, found);
	await button(page, "Copy command").click();
	await expect(dialog(page)).toContainText("Press Ctrl+C or Cmd+C to copy it.");
	expect(await selected(page)).toBe(found.problems[0]?.command ?? "");
});

test("what comes from the logs stays plain text", async ({ page }) => {
	const bad =
		"# Not a title\n<img src=x onerror=alert(1)> [a](https://example.com)";
	await opened(page, { handoff: [{ body: { text: bad, note: "" } }] });
	await button(page, name).click();
	expect(await box(page).textContent()).toBe(bad);
	await expect(box(page).locator("img, a, h1")).toHaveCount(0);
});

test("the note is there before anybody copies", async ({ page }) => {
	await opened(page, { handoff: [{ body: { ...text, note } }] });
	await button(page, name).click();
	await expect(page.getByRole("alert")).toHaveText(note);
	await expect(page.getByRole("alert")).toBeInViewport();
	await expect(button(page, "Copy")).toBeVisible();
});

test("a refusal says why, and the person can try again", async ({ page }) => {
	const why = "This problem is gone, or it is another one now. Check again.";
	const asked = await opened(page, {
		handoff: [no(409, why), no(500, "docker didn't answer"), { body: text }],
	});
	await button(page, name).click();
	await expect(page.getByRole("alert")).toHaveText(why);
	await expect(button(page, "Copy")).toHaveCount(0);
	await button(page, "Try again").click();
	await expect(page.getByRole("alert")).toHaveText("Docker didn't answer.");
	await button(page, "Try again").click();
	await expect(box(page)).toBeVisible();
	await expect(button(page, "Copy")).toBeFocused();
	expect(handed(asked)).toHaveLength(3);
});

test("closing stops the call, and opening asks again", async ({ page }) => {
	await opened(page);
	const answer = await waiting(page);
	const stopped = page.waitForEvent("requestfailed", (r) =>
		r.url().endsWith("/api/handoff"),
	);
	await button(page, name).click();
	await expect(dialog(page)).toContainText("Croft checks everything again");
	await expect(button(page, "Copy")).toBeDisabled();
	await button(page, "Copy").press("Enter");
	await expect(button(page, "Copied")).toHaveCount(0);
	await close(page).click();
	await stopped;
	await expect(heading(page)).toHaveText(problem?.title ?? "");
	answer();
	await button(page, name).click();
	await expect(box(page)).toBeVisible();
});

for (const reducedMotion of ["reduce", "no-preference"] as const)
	test(`the keyboard comes back to the button, motion ${reducedMotion}`, async ({
		page,
	}) => {
		await page.emulateMedia({ reducedMotion });
		await opened(page);
		await button(page, name).press("Enter");
		await expect(heading(page)).toHaveText(name);
		await expect(box(page)).toBeVisible();
		await expect(dialog(page).locator(":focus")).toHaveCount(1);
		await page.keyboard.press("Escape");
		await expect(button(page, name)).toBeFocused();
		await expect(heading(page)).toHaveText(problem?.title ?? "");
		await page.keyboard.press("Escape");
		await expect(dialog(page)).toHaveCount(0);
		await expect(button(page, problem?.title ?? "")).toBeFocused();
	});

/** failed starts a change from the plan dialog, and it goes wrong. */
async function failed(page: Page, job: Partial<Job> = {}) {
	const asked = await opened(page, {
		approve: [{ body: { ...back, ...job } }],
		handoff: [{ body: aboutJob }],
	});
	await button(page, "Fix it").last().click();
	await page.getByLabel("Croft password").fill("a good one");
	await page.keyboard.press("Enter");
	return asked;
}

const kinds: Plan["kind"][] = ["fix", "update", "move", "try", "undo"];
for (const kind of kinds)
	test(`a job that failed has it too: ${kind}`, async ({ page }) => {
		const asked = await failed(page, { kind });
		await expect(heading(page)).toContainText("didn't work");
		await button(page, name).click();
		expect(await box(page).textContent()).toBe(aboutJob.text);
		expect(handed(asked)).toEqual([{ job: back.plan }]);
		await close(page).click();
		// How it went is still there.
		await expect(heading(page)).toContainText("didn't work");
		await expect(button(page, name)).toBeFocused();
		expect(asked.filter((a) => a.path === "plan")).toHaveLength(1);
	});

test("a job that worked or still runs has nothing to hand over", async ({
	page,
}) => {
	await failed(page, { worked: true, say: "Fixed." });
	await expect(button(page, "Done")).toBeVisible();
	await expect(button(page, name)).toHaveCount(0);
	await pretend(page, { job: [{ body: building() }] });
	await page.goto("/#/setup");
	await page.reload();
	await expect(title(page)).toHaveText("Setting up your server");
	await expect(button(page, name)).toHaveCount(0);
});

const setupFailed: Job = {
	...building(),
	steps: building().steps.map((s) =>
		s.state === "now" ? { ...s, state: "failed" } : s,
	),
	running: false,
	say: "Step 3 of 9 didn't work. Port 8096 is taken. Croft put back how it was.",
};

/** builds sets up a server, which goes wrong. */
async function builds(page: Page, answers: Answers = {}) {
	const asked = await pretend(page, {
		plan: [{ body: read("setup-plan") }],
		approve: [{ body: setupFailed }],
		handoff: [{ body: aboutJob }],
		...answers,
	});
	await page.goto("/#/setup");
	await onTo(page, "Source");
	await page.getByText("Usenet", { exact: true }).click();
	await onTo(page, "Review");
	await page.getByLabel("Croft password").fill("a good one");
	await button(page, "Set up my server").click();
	await expect(title(page)).toContainText("didn't work");
	return asked;
}

test("a setup that failed has it on its page", async ({ page }) => {
	const asked = await builds(page);
	await button(page, name).click();
	await expect(box(page)).toBeVisible();
	expect(handed(asked)).toEqual([{ job: setupFailed.plan }]);
	await close(page).click();
	await expect(dialog(page)).toHaveCount(0);
	await expect(button(page, name)).toBeFocused();
});

test("a setup that isn't finished has it too", async ({ page }) => {
	const job = read<Job>("setup-unfinished");
	const asked = await pretend(page, { job: [{ body: job }] });
	await page.goto("/#/setup");
	await button(page, name).click();
	await expect(box(page)).toBeVisible();
	expect(handed(asked)).toEqual([{ job: job.plan }]);
});

// Every state, as people see it.
const sizes = {
	phone: { width: 390, height: 844, colorScheme: "dark" },
	small: { width: 320, height: 640, colorScheme: "light" },
	dark: { width: 1440, height: 900, colorScheme: "dark" },
	light: { width: 1440, height: 900, colorScheme: "light" },
} as const;

const hand = (page: Page) => button(page, name).click();
const states: Record<string, (page: Page) => Promise<unknown>> = {
	problem: (page) => opened(page),
	"problem-alone": (page) => opened(page, {}, byHand()),
	text: async (page) => {
		await opened(page);
		await hand(page);
		await expect(box(page)).toBeVisible();
	},
	note: async (page) => {
		await opened(page, { handoff: [{ body: { ...text, note } }] });
		await hand(page);
		await expect(page.getByRole("alert")).toBeVisible();
	},
	waiting: async (page) => {
		await opened(page);
		await waiting(page);
		await hand(page);
		await expect(dialog(page)).toContainText("Croft checks everything again");
	},
	refused: async (page) => {
		await opened(page, { handoff: [no(409, "this problem is gone")] });
		await hand(page);
		await expect(button(page, "Try again")).toBeVisible();
	},
	selected: async (page) => {
		await insecure(page);
		await refuses(page);
		await opened(page);
		await hand(page);
		await button(page, "Copy").click();
		await expect(dialog(page)).toContainText("Press Ctrl+C");
	},
	job: async (page) => {
		await failed(page, { can_undo: true });
		await expect(button(page, name)).toBeVisible();
	},
	setup: (page) => builds(page),
};

for (const [state, show] of Object.entries(states))
	for (const [size, { colorScheme, ...viewport }] of Object.entries(sizes))
		test(`${state} ${size}`, async ({ page }, info) => {
			await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
			await page.setViewportSize(viewport);
			await show(page);
			const left = button(page, name).first();
			if (await left.count()) {
				await left.scrollIntoViewIfNeeded();
				await expect(left).toBeInViewport({ ratio: 1 });
			}
			await fits(page, info);
		});
