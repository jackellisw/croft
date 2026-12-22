import { expect, type Page, test } from "@playwright/test";
import type { Warm } from "@/model";
import { no, pretend, read, strict } from "./pretend";

test.beforeEach(strict);

const at = "/#/performance";
const off = () => read<Warm>("warm-off");
const on = () => read<Warm>("warm");
const flip = (page: Page) => page.getByRole("switch");
const row = (page: Page, title: string) =>
	page.getByText(title, { exact: true }).locator("xpath=../..");

test("nothing is read before somebody switches it on", async ({ page }) => {
	const asked = await pretend(page, {
		warm: [{ body: off() }, { body: on() }],
	});
	await page.goto(at);
	const wishes = () =>
		asked.filter((a) => a.path === "warm" && a.body).map((a) => a.body);
	await expect(flip(page)).not.toBeChecked();
	await expect(
		page.getByText("Loads the start early, so it plays at once"),
	).toBeVisible();
	await expect(page.getByText("Data limit per day")).toHaveCount(0);
	expect(wishes()).toEqual([]);

	await flip(page).click();
	await expect(flip(page)).toBeChecked();
	await expect(page.getByText("Warm up is on")).toBeVisible();
	await expect(page.getByText("Waits while something plays")).toBeVisible();
	expect(wishes()).toEqual([{ on: true, limit: 0 }]);
});

test("each title says why it is there, and whether it is ready", async ({
	page,
}) => {
	const body = on();
	const odd = "<img src=x onerror=alert(1)>";
	body.films.push({
		title: odd,
		why: "You stopped near 1:02:03",
		ready: false,
	});
	await pretend(page, { warm: [{ body }] });
	await page.goto(at);
	await expect(page.getByText("0.2 GB used today")).toBeVisible();
	await expect(row(page, "Pioneer One S1 E4")).toContainText("Next episode");
	await expect(row(page, "Pioneer One S1 E4")).toContainText("Ready");
	await expect(row(page, "Sintel (2010)").last()).toContainText(
		"You stopped at 6:12",
	);
	await expect(row(page, "Spring (2019)").last()).toContainText("Waiting");
	await expect(row(page, odd)).toContainText("Waiting");
	await expect(page.getByText("Ready", { exact: true })).toHaveCount(2);
});

test("a limit", async ({ page }) => {
	const asked = await pretend(page, {
		warm: [{ body: on() }, { body: read("warm-limit") }],
	});
	await page.goto(at);
	await expect(page.getByRole("radio", { name: "None" })).toBeChecked();
	await page.getByRole("radio", { name: "1 GB" }).click();
	await expect(
		page.getByText("1.1 GB used today, goes on tomorrow"),
	).toBeVisible();
	await expect(page.getByRole("radio", { name: "1 GB" })).toBeChecked();
	expect(asked.filter((a) => a.body && a.path === "warm")).toEqual([
		{ path: "warm", body: { on: true, limit: 1 } },
	]);
});

test("switching it off", async ({ page }) => {
	const asked = await pretend(page, {
		warm: [{ body: on() }, { body: off() }],
	});
	await page.goto(at);
	await flip(page).click();
	await expect(flip(page)).not.toBeChecked();
	await expect(page.getByText("Warm up is off")).toBeVisible();
	await expect(page.getByText("Ready", { exact: true })).toHaveCount(0);
	expect(asked.filter((a) => a.body && a.path === "warm")).toEqual([
		{ path: "warm", body: { on: false, limit: 0 } },
	]);
});

test("a mount that keeps nothing says so", async ({ page }) => {
	await pretend(page, { warm: [{ body: read("warm-cant") }] });
	await page.goto(at);
	await expect(page.getByText(/keep nothing of what was read/)).toBeVisible();
	await expect(flip(page)).toBeDisabled();
});

test("without streamed films there is nothing to switch on", async ({
	page,
}) => {
	await pretend(page, { warm: [{ body: read("warm-nobody") }] });
	await page.goto(at);
	await expect(page.getByText("This server").last()).toBeVisible();
	await expect(flip(page)).toHaveCount(0);
});

test("Croft that can't tell doesn't call it off", async ({ page }) => {
	await pretend(page, { warm: [no(500, "docker didn't answer")] });
	await page.goto(at);
	await expect(page.getByText("Croft can't tell how this goes")).toBeVisible();
	await expect(page.getByText("Docker didn't answer")).toBeVisible();
	await expect(flip(page)).toHaveCount(0);
});

test("a switch that Croft refuses stays off, and says why", async ({
	page,
}) => {
	await pretend(page, {
		warm: [{ body: off() }, no(409, "Rclone keeps nothing."), { body: off() }],
	});
	await page.goto(at);
	await flip(page).click();
	await expect(page.getByText("Rclone keeps nothing.")).toBeVisible();
	await expect(flip(page)).not.toBeChecked();
});
