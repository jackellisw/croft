import { expect, test } from "@playwright/test";
import type { Performance } from "@/model";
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
