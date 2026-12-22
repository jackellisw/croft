import { expect, type Page, test } from "@playwright/test";
import type { Performance } from "@/model";
import type { Job, Plan } from "@/work";
import { button, no, pretend, read, strict } from "./pretend";

test.beforeEach(strict);

const at = "/#/performance";
const untested = () => read<Performance>("performance-untested");
const tested = () => read<Performance>("performance");
const judgement = /\bFast\b|Could be faster|mini PC|This server\s+\S+ \d/;

test("nothing is measured before somebody says yes", async ({ page }) => {
	const asked = await pretend(page, { performance: [{ body: untested() }] });
	await page.goto(at);
	const tests = () => asked.filter((a) => a.path === "speed");
	await expect(page.getByText("Not tested", { exact: true })).toHaveCount(3);
	await expect(page.getByText("Not tested yet")).toBeVisible();
	await expect(page.locator("main")).not.toContainText(judgement);

	await button(page, "Test speed").click();
	const dialog = page.getByRole("dialog");
	await expect(dialog).toContainText("About 600 MB from your provider");
	await expect(dialog).toContainText("A test changes nothing");
	expect(tests()).toEqual([]);

	await dialog.getByRole("button", { name: "Test speed" }).click();
	await expect(dialog).toContainText("Speed measured");
	expect(tests()).toEqual([{ path: "speed", body: { read_media: true } }]);
	await button(page, "Done").click();
	await expect(page.locator("main")).toContainText(
		"Tested yesterday, 20:05 with Sintel (2010)",
	);
});

test("numbers without a comparison are only numbers", async ({ page }) => {
	await pretend(page, {});
	await page.goto(at);
	const main = page.locator("main");
	await expect(main).toContainText("1.1 s");
	await expect(main).toContainText("A later read took 0.8 s.");
	await expect(main).toContainText("870 Mbit/s");
	await expect(main).not.toContainText(judgement);
});

test("a measured machine makes a comparison", async ({ page }) => {
	await pretend(page, {
		performance: [{ body: read("performance-compared") }],
	});
	await page.goto(at);
	const main = page.locator("main");
	await expect(main.getByText("Fast", { exact: true })).toHaveCount(2);
	await expect(main.getByText("Could be faster")).toHaveCount(1);
	await expect(main).toContainText("Test machine 900 ms");
});

test("each device says how it plays, and why", async ({ page }) => {
	const odd = "Reason: <img src=x onerror=alert(1)>";
	const body = tested();
	body.plays = body.plays.map((p) =>
		p.device === "Phone" ? { ...p, way: "converted", why: odd } : p,
	);
	await pretend(page, { performance: [{ body }] });
	await page.goto(at);
	await expect(page.getByText("1 of the last 4")).toBeVisible();
	await expect(page.getByText("It can't show these subtitles")).toBeVisible();
	await expect(page.getByText("Can't tell")).toBeVisible();
	await expect(page.getByText(odd)).toBeVisible();
});

test("nothing seen isn't direct play", async ({ page }) => {
	await pretend(page, { performance: [{ body: untested() }] });
	await page.goto(at);
	await expect(page.getByText("Nothing seen playing yet")).toBeVisible();
	await expect(page.getByText("Direct", { exact: true })).toHaveCount(0);
});

test("a check shows what plays now", async ({ page }) => {
	await pretend(page, {
		performance: [{ body: untested() }, { body: tested() }],
	});
	await page.goto(at);
	await expect(page.getByText("Nothing seen playing yet")).toBeVisible();
	await button(page, "Check now").click();
	await expect(page.getByText("Living room TV")).toBeVisible();
});

test("a test that fails says why and keeps no old success", async ({
	page,
}) => {
	await pretend(page, {
		performance: [{ body: untested() }],
		speed: [{ body: read("performance-failed") }],
	});
	await page.goto(at);
	await button(page, "Test speed").click();
	const dialog = page.getByRole("dialog");
	await dialog.getByRole("button", { name: "Test speed" }).click();
	await expect(dialog).toContainText("The test gave no numbers");
	await expect(dialog).toContainText("It took too long to answer.");
	await button(page, "Done").click();
	await expect(page.getByText("The last test gave no numbers")).toBeVisible();
	await expect(page.getByText("Not tested", { exact: true })).toHaveCount(3);
});

test("a refused test says why", async ({ page }) => {
	await pretend(page, {
		speed: [no(409, "Croft is reading a film already. Wait until it's done.")],
	});
	await page.goto(at);
	await button(page, "Test again").click();
	const dialog = page.getByRole("dialog");
	await dialog.getByRole("button", { name: "Test speed" }).click();
	await expect(dialog).toContainText("Croft is reading a film already.");
	await button(page, "Done").click();
	await expect(page.locator("main")).toContainText("1.1 s");
});

test("one test at a time, also from another page", async ({ page }) => {
	await pretend(page, {
		performance: [{ body: { ...untested(), running: true } }],
	});
	await page.goto(at);
	await expect(page.getByText("Testing now")).toBeVisible();
	await button(page, "Testing").click({ force: true });
	await expect(page.getByRole("dialog")).toHaveCount(0);
});

test("without a media server there is nothing to press", async ({ page }) => {
	const cant_test = "Croft found no media server to test with.";
	await pretend(page, {
		performance: [{ body: { ...untested(), cant_test } }],
	});
	await page.goto(at);
	await expect(page.getByText(cant_test)).toBeVisible();
	await expect(button(page, "Test speed")).toHaveCount(0);
});

test("a phone gets here from Settings", async ({ page }) => {
	await page.setViewportSize({ width: 390, height: 844 });
	await pretend(page, {});
	await page.goto("/#/settings");
	await expect(
		page.getByRole("navigation").getByRole("link", { name: "Performance" }),
	).toHaveCount(0);
	await page.getByRole("link", { name: "Performance" }).click();
	await expect(page.getByRole("heading", { level: 1 })).toHaveText(
		"Performance",
	);
});

const pace = (page: Page, name: string) =>
	page.getByRole("button", { name: new RegExp(`^${name}`) });
const row = (page: Page, text: string) =>
	page
		.locator("main div.flex")
		.filter({ hasText: text })
		.filter({ has: page.locator("p") })
		.first();
const approve = async (page: Page) => {
	await page.getByLabel("Croft password").fill("a good one");
	await page.keyboard.press("Enter");
};

test("a speed is chosen from a full plan, with a password", async ({
	page,
}) => {
	const plan = read<Plan>("plan-speed");
	const worked = {
		...read<Job>("job-worked"),
		kind: "pace",
		title: plan.title,
		steps: plan.steps.map((s) => ({ ...s, state: "done" })),
		say: "What Croft can change is on Fastest.",
		can_undo: true,
	};
	const faster = tested();
	if (faster.speed) faster.speed.now = "fastest";
	const asked = await pretend(page, {
		performance: [{ body: tested() }, { body: faster }],
		plan: [{ body: plan }],
		approve: [{ body: { ...worked, running: true, worked: false } }],
		job: [{ body: null }, { body: worked }],
	});
	await page.goto(at);
	await expect(pace(page, "Balanced")).toHaveAttribute("aria-pressed", "true");
	await expect(pace(page, "Fastest")).toContainText("Fits this server");
	await expect(page.getByText("Fits this server")).toHaveCount(1);

	// The one that it is on already has nothing to plan.
	await pace(page, "Balanced").click();
	await expect(page.getByRole("dialog")).toHaveCount(0);

	await pace(page, "Fastest").click();
	const dialog = page.getByRole("dialog");
	await expect(dialog).toContainText(
		"change the preset from Balanced to Max playback",
	);
	await expect(dialog).toContainText("Stops brieflyInfiniDysk");
	await expect(dialog.getByRole("button", { name: "Switch" })).toBeDisabled();
	expect(asked.filter((a) => a.path === "plan").map((a) => a.body)).toEqual([
		{ kind: "pace", of: "fastest", reads: false },
	]);
	expect(asked.some((a) => a.path === "approve")).toBe(false);

	await approve(page);
	await expect(dialog).toContainText("What Croft can change is on Fastest");
	await expect(dialog.getByRole("button", { name: "Undo" })).toBeVisible();
	await button(page, "Done").click();
	await expect(pace(page, "Fastest")).toHaveAttribute("aria-pressed", "true");
});

test("each setting shows what it is and what it would be", async ({ page }) => {
	await pretend(page, {});
	await page.goto(at);
	await expect(page.getByText("kept on disk")).toHaveCount(0);
	await button(page, "See what it sets").click();
	await expect(row(page, "InfiniDysk 2.x preset")).toContainText("Balanced");
	const ahead = row(page, "rclone read ahead");
	await expect(ahead).toContainText("128 MB");
	await expect(ahead).toContainText("Balanced: 64 MB");
	await expect(ahead).toContainText("Set it in your Compose file");
	await button(page, "Hide what it sets").click();
	await expect(page.getByText("kept on disk")).toHaveCount(0);
});

test("a person's own values are called Custom", async ({ page }) => {
	await pretend(page, {
		performance: [{ body: read("performance-custom") }],
	});
	await page.goto(at);
	await expect(page.getByText("Custom", { exact: true })).toBeVisible();
	await expect(page.locator("main [aria-pressed=true]")).toHaveCount(0);
	await button(page, "See what it sets").click();
	await expect(row(page, "read ahead in MB")).toContainText("256");
});

test("a setting that Croft can't see has no speed", async ({ page }) => {
	await pretend(page, {
		performance: [{ body: read("performance-unseen") }],
	});
	await page.goto(at);
	await expect(page.getByText("Can't tell").first()).toBeVisible();
	await expect(page.locator("main [aria-pressed=true]")).toHaveCount(0);
	await button(page, "See what it sets").click();
	const jobs = row(page, "jobs that read whole films");
	await expect(jobs).toContainText("Not seen");
	await expect(jobs).toContainText("Croft can't see this now");
});

test("what Croft can't change has no button", async ({ page }) => {
	await pretend(page, {
		performance: [{ body: read("performance-locked") }],
	});
	await page.goto(at);
	await expect(page.getByText("The container sets this itself")).toBeVisible();
	await expect(pace(page, "Fastest")).toHaveCount(0);
	await expect(button(page, "Use more")).toHaveCount(0);
	await expect(page.getByText("Fits this server")).toHaveCount(0);
});

test("an app without speed settings leaves the section out", async ({
	page,
}) => {
	await pretend(page, { performance: [{ body: untested() }] });
	await page.goto(at);
	await expect(page.getByText("This server")).toBeVisible();
	await expect(page.getByText("Speed setting")).toHaveCount(0);
});

test("only the person knows how many connections a plan allows", async ({
	page,
}) => {
	const asked = await pretend(page, {
		plan: [{ body: read("plan-connections") }],
	});
	await page.goto(at);
	const main = page.locator("main");
	await expect(main).toContainText("InfiniDysk 2.x uses 10 connections");
	await expect(main).toContainText("Your plan may allow more");
	await button(page, "Use more").click();
	const dialog = page.getByRole("dialog");
	const number = page.getByLabel("Connections");
	const go = button(page, "See the plan");
	for (const wrong of ["", "0", "501", "ten", "1.5", "-3"]) {
		await number.fill(wrong);
		await expect(go).toBeDisabled();
	}
	expect(asked.some((a) => a.path === "plan")).toBe(false);
	await number.fill("50");
	await go.click();
	await expect(dialog).toContainText(
		"change the connections for Main from 10 to 50",
	);
	expect(asked.filter((a) => a.path === "plan").map((a) => a.body)).toEqual([
		{
			kind: "connections",
			of: "news.example.com",
			connections: 50,
			reads: false,
		},
	]);
	await expect(button(page, "Use them")).toBeDisabled();
});
