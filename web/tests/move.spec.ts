import { expect, type Page, test } from "@playwright/test";
import type { Move, Picture, Several } from "@/model";
import type { Job, Plan } from "@/work";
import {
	button,
	chosen,
	no,
	pretend,
	read,
	strict,
	title,
	unchosen,
} from "./pretend";

// From one container that holds several apps to a container for each, and back.

test.beforeEach(strict);

const holds: Several = {
	container: "media",
	apps: 6,
	moved: false,
	unsure: false,
};
const none: Several = { container: "", apps: 0, moved: false, unsure: false };
const dialog = (page: Page) => page.getByRole("dialog");
const password = (page: Page) => page.getByLabel("Croft password");
const move = () => read<Move>("move");
const done = () => read<Move>("move-done");

/** running is a job that is on its first step. */
const running = (name: string): Job => {
	const job = read<Job>(name);
	return {
		...job,
		running: true,
		worked: false,
		say: "",
		steps: job.steps.map((s, i) => ({ ...s, state: i ? "todo" : "now" })),
	};
};

test("Home has a row only if there is such a container", async ({ page }) => {
	await pretend(page, { several: [{ body: holds }] });
	await page.goto("/");
	await page.getByRole("link", { name: "media holds 6 apps" }).click();
	await expect(title(page)).toHaveText("Move to separate apps");

	await page.unrouteAll();
	for (const body of [none, { ...none, unsure: true }]) {
		await pretend(page, { several: [{ body }] });
		await page.goto("/");
		await page.reload();
		await expect(page.getByText("How films reach your TV")).toBeVisible();
		await page.waitForLoadState("networkidle");
		await expect(page.locator("a[href^='#/move']")).toHaveCount(0);
		await page.unrouteAll();
	}
});

test("a server with nothing else on it has the row too", async ({ page }) => {
	const nothing: Picture = { ...read<Picture>("picture-working"), apps: [] };
	const answers = {
		scope: [{ body: { ...chosen, chosen: "media", built: false } }],
		picture: [{ body: nothing }],
	};
	await pretend(page, { ...answers, several: [{ body: holds }] });
	await page.goto("/");
	await expect(page.getByText("Move them to separate apps")).toBeVisible();

	// Croft can't tell, and says so.
	await page.unrouteAll();
	await pretend(page, {
		...answers,
		several: [{ body: { ...none, unsure: true } }],
		move: [{ body: { ...read<Move>("move-none"), unseen: ["/srv/other"] } }],
	});
	await page.reload();
	await page
		.getByRole("link", { name: "Some folders stay closed to Croft" })
		.click();
	await expect(title(page)).toHaveText(
		"Croft can't tell whether something can move",
	);
	await expect(page.getByText("/srv/other")).toBeVisible();
});

test("nobody is asked before a stack is chosen", async ({ page }) => {
	const asked = await pretend(page, { scope: [{ body: unchosen }] });
	await page.goto("/");
	await expect(title(page)).toHaveText("Your own film library, on your TV");
	await page.waitForLoadState("networkidle");
	expect(asked.map((a) => a.path)).not.toContain("several");
});

test("the page says what moves, and why the rest stays", async ({ page }) => {
	await pretend(page, {});
	await page.goto("/#/move");
	const moves = page.locator("section", { hasText: "Moves over" });
	await expect(moves.getByRole("listitem")).toHaveCount(4);
	await expect(page.getByText("/srv/croft, 812 GB free")).toBeVisible();
	await expect(
		page.getByText("1 app stays behind and 1 folder not checked"),
	).toBeVisible();
	await button(page, "See them").click();
	await expect(dialog(page)).toContainText("Croft can't move it yet");
	await expect(dialog(page)).toContainText("/srv/other");
});

test("a container that can't move says why", async ({ page }) => {
	await pretend(page, { move: [{ body: read("move-refused") }] });
	await page.goto("/#/move");
	await expect(
		page.getByText("Docker would start it again by itself."),
	).toBeVisible();
	await expect(page.getByText("docker update --restart")).toBeVisible();
	await expect(page.getByText("Would move over")).toBeVisible();
	await expect(button(page, "See the steps")).toHaveCount(0);
});

test("without one, there is nothing to move", async ({ page }) => {
	await pretend(page, {
		move: [no(500, "Croft can't reach Docker."), { body: read("move-none") }],
	});
	await page.goto("/#/move");
	await expect(page.getByText("Croft can't reach Docker.")).toBeVisible();
	await button(page, "Try again").click();
	await expect(title(page)).toHaveText("Nothing to move here");
});

test("the apps move, and only with the password", async ({ page }) => {
	const plan = read<Plan>("plan-move");
	const asked = await pretend(page, {
		move: [{ body: move() }, { body: done() }],
		plan: [{ body: plan }],
		approve: [{ body: running("job-move") }],
		job: [{ body: null }, { body: read("job-move") }],
	});
	await page.goto("/#/move");
	await button(page, "See the steps").click();
	await expect(dialog(page).getByRole("heading")).toHaveText(
		"Move to separate apps",
	);
	for (const line of [
		"Download the apps",
		"Stop the old one",
		"Copy the settings of 4 apps",
		"Start the apps and connect them again",
		"Check that everything works",
		"Everything, until the new ones run",
		"Croft starts the old one again",
	])
		await expect(dialog(page).getByText(line, { exact: true })).toBeVisible();
	await button(page, "Show commands").click();
	await expect(dialog(page)).toContainText("docker stop --time 120 media");
	const yes = dialog(page).getByRole("button", { name: "Move", exact: true });
	await expect(yes).toBeDisabled();
	await password(page).fill("a good one");
	await yes.click();
	await expect(dialog(page)).toContainText("Croft carries on");
	await button(page, "Done").click();
	await expect(page).toHaveURL(/#\/move\/done$/);
	await expect(title(page)).toHaveText("You've moved");
	expect(asked.filter((a) => a.path === "plan").map((a) => a.body)).toEqual([
		{ kind: "move", of: "", reads: false },
	]);
	expect(asked.find((a) => a.path === "approve")?.body).toEqual({
		plan: plan.id,
		password: "a good one",
	});
});

// The check of each app decides, and the move itself never does.
test("a moved app shows what its own check found", async ({ page }) => {
	const picture = read<Picture>("picture-working");
	const body = {
		...picture,
		apps: picture.apps
			.filter((a) => a.id !== "radarr")
			.map((a) => (a.id === "sonarr" ? { ...a, health: "broken" } : a)),
	};
	await pretend(page, { picture: [{ body }], move: [{ body: done() }] });
	await page.goto("/#/move/done");
	const state = (name: string) =>
		page.getByRole("listitem").filter({ hasText: name }).getByRole("img");
	await expect(state("Prowlarr")).toHaveAccessibleName("Working");
	await expect(state("Sonarr")).toHaveAccessibleName("Broken");
	await expect(state("Radarr")).toHaveAccessibleName("Not checked");
	await expect(page.getByText("Didn't move")).toBeVisible();
});

test("going back starts the old one again", async ({ page }) => {
	const asked = await pretend(page, {
		several: [{ body: { ...holds, moved: true } }],
		move: [{ body: done() }, { body: move() }],
		plan: [{ body: read("plan-move-back") }],
		approve: [{ body: running("job-move-back") }],
		job: [{ body: null }, { body: read("job-move-back") }],
	});
	await page.goto("/");
	await page
		.getByRole("link", { name: "The old container is still there" })
		.click();
	await button(page, "Go back").click();
	for (const line of [
		"Stop the separate apps",
		"Start the old one",
		"Check that the old one runs",
		"New films stay, but the old one has to find them",
	])
		await expect(dialog(page).getByText(line, { exact: true })).toBeVisible();
	await password(page).fill("a good one");
	await dialog(page).getByRole("button", { name: "Go back" }).click();
	await button(page, "Done").click();
	await expect(page).toHaveURL(/#\/move$/);
	await expect(title(page)).toHaveText("Move to separate apps");
	expect(asked.find((a) => a.path === "plan")?.body).toEqual({
		kind: "move-back",
		of: "",
		reads: false,
	});
});

test("nobody goes back to a container that is gone", async ({ page }) => {
	await pretend(page, { move: [{ body: { ...done(), gone: true } }] });
	await page.goto("/#/move/done");
	await expect(title(page)).toHaveText("You've moved");
	await expect(page.getByText("isn't there any more")).toBeVisible();
	await expect(button(page, "Go back")).toHaveCount(0);
});
