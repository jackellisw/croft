import { expect, test } from "@playwright/test";
import {
	asked,
	askFor,
	type Choices,
	type Draft,
	empty,
	type From,
	type Kind,
	options,
	pickedSites,
	scraperSites,
} from "@/setup";
import { read } from "./pretend";

type Combination = {
	from: From;
	kinds: Kind[];
	torrents?: string;
	/** Every scraper that the page offers, as apps and as services. */
	scrapers?: string[];
	sites?: string[];
	apps: string[];
};

// The Go side has a plan for each of these. So the page may offer no others.
test("the page asks for the stacks that Croft has a plan for", () => {
	const found = read<Choices>("choices");
	const list = read<Combination[]>("combinations");
	for (const { from, kinds, torrents, scrapers, sites, apps } of list) {
		const draft: Draft = {
			...empty,
			from,
			kinds,
			picks: torrents ? { torrents } : {},
			several: scrapers ? { scraper: scrapers } : {},
			sites: sites ? { scraper: sites } : {},
		};
		const name = `${from}, ${kinds}, ${torrents}, ${scrapers}`;
		const wanted = askFor(found, draft).setup?.apps ?? [];
		expect([...wanted].sort(), name).toEqual(apps);
		if (scrapers) {
			const ids = (all: { id: string }[]) => all.map((a) => a.id).sort();
			const offered = options(found.apps, draft, "scraper");
			expect(ids(offered), name).toEqual([...scrapers].sort());
			expect(ids(scraperSites(found, draft)), name).toEqual(sites ?? []);
			// Each key is a question, and none is there twice.
			const names = asked(found, draft).map((e) => e.name);
			expect(names, name).toEqual([...new Set(names)]);
			expect(pickedSites(found, draft).length, name).toBe(sites?.length ?? 0);
		}
		if (!torrents || scrapers) continue;
		const offered = list
			.filter(
				(c) => c.from === from && `${c.kinds}` === `${kinds}` && !c.scrapers,
			)
			.map((c) => c.torrents);
		expect(
			options(found.apps, draft, "torrents")
				.map((a) => a.id)
				.sort(),
			name,
		).toEqual(offered.sort());
	}
});
