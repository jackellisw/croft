import { readFileSync } from "node:fs";
import AxeBuilder from "@axe-core/playwright";
import { expect, type Page, test } from "@playwright/test";

type Name =
	"working" | "broken" | "fetch" | "keyless" | "untested" | "many" | "nothing";

const answer = (name: Name) =>
	readFileSync(new URL(`${name}.json`, import.meta.url), "utf8");

/** open shows the page with each answer in turn, and returns what it asked for. */
async function open(page: Page, ...names: Name[]) {
	const asked: unknown[] = [];
	await page.clock.setFixedTime("2026-12-21T21:32:30Z");
	await page.route("/api/check", (route) => {
		const name = names[Math.min(asked.length, names.length - 1)] as Name;
		asked.push(route.request().postDataJSON());
		return route.fulfill({
			contentType: "application/json",
			body: answer(name),
		});
	});
	await page.goto("/");
	await expect(page.getByText("Checked 2 minutes ago")).toBeVisible();
	return asked;
}

// A blocked font or style shows up here as well as a crash.
test.beforeEach(({ page }) => {
	page.on("pageerror", (e) => expect.soft(e.message).toBe(""));
	page.on("console", (m) => {
		if (m.type() === "error" && !m.text().includes("500"))
			expect.soft(m.text()).toBe("");
	});
});

const row = (page: Page, name: string) =>
	page.getByRole("button", { name: new RegExp(`^${name}`) });

test("a broken mount says what stopped, when, and what to do", async ({
	page,
}) => {
	await open(page, "broken");
	await expect(page.getByRole("heading", { level: 1 })).toHaveText(
		"Streamed films won’t play. The mount is down.",
	);
	await expect(page.getByText("Downloaded films still play.")).toBeVisible();
	await expect(page.getByRole("tab", { selected: true })).toHaveAccessibleName(
		"Mount rclone Stopped",
	);
	await expect(
		page.getByRole("heading", { name: "rclone stopped at 21:14" }),
	).toBeVisible();

	const command = page.getByText(
		"sudo umount -l /mnt/usenet && docker restart rclone",
	);
	await expect(command).toBeHidden();
	await page.getByRole("button", { name: "How to fix it" }).click();
	await expect(command).toBeVisible();
	await page.getByRole("button", { name: "What Croft saw" }).click();
	await expect(page.getByText("Its last exit code was 137.")).toBeVisible();
});

test("a source that works is one line until it is opened", async ({ page }) => {
	await open(page, "working");
	await expect(page.getByRole("heading", { level: 1 })).toHaveText(
		"Everything Croft checked is working.",
	);
	await expect(page.getByRole("tab")).toHaveCount(0);
	await row(page, "Usenet, streamed Working").click();
	await expect(page.getByRole("tab")).toHaveCount(5);
	await expect(page.getByRole("tabpanel")).toContainText("Jellyfin works");
});

test("a film is read from a mount only after a yes", async ({ page }) => {
	const asked = await open(page, "untested", "untested", "working");
	await page.getByRole("button", { name: "Check again" }).click();
	await expect.poll(() => asked.length).toBe(2);
	expect(asked).toEqual([{ read_media: false }, { read_media: false }]);
	await page.getByRole("button", { name: "Test playback" }).click();
	await expect(page.getByRole("heading", { level: 1 })).toHaveText(
		"Everything Croft checked is working.",
	);
	expect(asked[2]).toEqual({ read_media: true });
	expect(asked).toHaveLength(3);
});

test("a problem that appears later opens by itself", async ({ page }) => {
	await open(page, "working", "broken");
	await page.getByRole("button", { name: "Check again" }).click();
	await expect(
		page.getByRole("heading", { name: "rclone stopped at 21:14" }),
	).toBeVisible();
});

test("the page follows a problem that moves to another step", async ({
	page,
}) => {
	await open(page, "broken", "fetch");
	await page.getByRole("button", { name: "Check again" }).click();
	await expect(page.getByRole("tab", { selected: true })).toHaveAccessibleName(
		"Fetch InfiniDysk Broken",
	);
	await expect(page.getByRole("tabpanel")).toContainText(
		"InfiniDysk isn’t answering",
	);
});

test("a new check keeps the step the user picked, if nothing changed", async ({
	page,
}) => {
	await open(page, "broken", "broken");
	await page.getByRole("tab", { name: "Find" }).click();
	await page.getByRole("button", { name: "Check again" }).click();
	await expect(page.getByRole("status")).toContainText("Checked.");
	await expect(page.getByRole("tab", { selected: true })).toContainText("Find");
});

test("advice shows once, and goes when it is followed", async ({ page }) => {
	await open(page, "keyless", "working");
	const advice = page.getByText("Croft needs a key for Sonarr.");
	await expect(advice).toHaveCount(1);
	await page.getByRole("button", { name: "Check again" }).click();
	await expect(advice).toHaveCount(0);
});

test("a screen reader hears each check, and the keyboard keeps its place", async ({
	page,
}) => {
	await open(page, "untested", "working");
	const status = page.getByRole("status");
	await expect(status).toHaveText(/^Checked\. No problems found/);
	await page.getByRole("button", { name: "Test playback" }).focus();
	await page.keyboard.press("Enter");
	await expect(status).toHaveText(
		"Checked. Everything Croft checked is working.",
	);
	await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
	await expect(page.getByRole("tabpanel")).toContainText("Jellyfin works");
});

test("a warning from an app is quiet, but it is there", async ({ page }) => {
	await open(page, "many");
	await row(page, "Usenet, downloaded Working, with 1 warning").click();
	await page.getByRole("tab", { name: "Find" }).last().click();
	await expect(
		page.getByText("Sonarr says: An update is available"),
	).toBeVisible();
});

test("a failed check doesn't leave the last answer on the page", async ({
	page,
}) => {
	await open(page, "working");
	// This one reaches the real Croft, which has no Docker to ask.
	await page.unroute("/api/check");
	await page.getByRole("button", { name: "Check again" }).click();
	await expect(page.getByRole("heading", { level: 1 })).toHaveText(
		"Croft couldn’t check your stack.",
	);
	await expect(page.getByText("Is Docker running?")).toBeVisible();
	await expect(page.getByText("Working")).toHaveCount(0);

	await page.route("/api/check", (route) => route.abort());
	page.removeAllListeners("console");
	await page.getByRole("button", { name: "Check again" }).click();
	await expect(page.getByRole("heading", { level: 1 })).toHaveText(
		"Croft isn’t running.",
	);
});

test("two clicks don't start two checks", async ({ page }) => {
	const asked = await open(page, "working");
	await page.unroute("/api/check");
	let finish = () => {};
	const wait = new Promise<void>((done) => {
		finish = done;
	});
	await page.route("/api/check", async (route) => {
		asked.push("slow");
		await wait;
		await route.fulfill({
			contentType: "application/json",
			body: answer("working"),
		});
	});
	const again = page.getByRole("button", { name: "Check again" });
	await again.click();
	await expect(page.getByRole("banner")).toContainText("Checking…");
	await again.click({ force: true });
	await expect(again).toBeFocused();
	finish();
	await expect(page.getByText("Checked 2 minutes ago")).toBeVisible();
	expect(asked).toHaveLength(2);
});

test("the whole page works by keyboard", async ({ page }) => {
	await open(page, "broken");
	const press = (key: string) => page.keyboard.press(key);
	const focused = page.locator(":focus");
	await press("Tab");
	await expect(focused).toHaveText("Check again");
	await press("Tab");
	await expect(focused).toContainText("Hide steps");
	await press("Tab");
	await expect(focused).toHaveAccessibleName("Mount rclone Stopped");
	await press("ArrowRight");
	await expect(page.getByRole("tabpanel")).toContainText(
		"Playback wasn’t checked",
	);
	await press("ArrowLeft");
	await expect(focused).toHaveAccessibleName("Mount rclone Stopped");
	await press("Tab");
	// The panel itself takes focus, so its text can be reached.
	await expect(focused).toHaveRole("tabpanel");
	await press("Tab");
	await press("Enter");
	await expect(page.getByText("docker restart rclone")).toBeVisible();

	await page.setViewportSize({ width: 390, height: 860 });
	await expect(page.getByRole("tablist")).toHaveAttribute(
		"aria-orientation",
		"vertical",
	);
	await page.getByRole("tab", { selected: true }).focus();
	await press("ArrowDown");
	await expect(focused).toHaveAccessibleName("Play Jellyfin Waiting");
});

test("a long list of unknown containers is counted, and opens", async ({
	page,
}) => {
	await open(page, "many");
	await expect(page.getByText("Croft doesn’t know 5 containers")).toBeVisible();
	await expect(page.getByText("photos")).toBeHidden();
	await page.getByRole("button", { name: "Which ones" }).click();
	await expect(page.getByText("photos and watchtower")).toBeVisible();
});

for (const width of [320, 390, 744, 1440]) {
	for (const colorScheme of ["light", "dark"] as const) {
		for (const name of ["working", "broken", "untested", "nothing"] as const) {
			test(`${name} at ${width}px in ${colorScheme}`, async ({
				page,
			}, info) => {
				await page.emulateMedia({ colorScheme });
				await page.setViewportSize({ width, height: 860 });
				await open(page, name);
				if (name === "broken")
					await page.getByRole("button", { name: "How to fix it" }).click();
				const wider = await page.evaluate(
					() => document.documentElement.scrollWidth - innerWidth,
				);
				expect(wider, "pixels past the edge of the screen").toBeLessThanOrEqual(
					0,
				);
				const { violations } = await new AxeBuilder({ page }).analyze();
				expect(violations.map((v) => `${v.id}: ${v.nodes[0]?.html}`)).toEqual(
					[],
				);
				await page.screenshot({
					path: info.outputPath("page.png"),
					fullPage: true,
				});
			});
		}
	}
}
