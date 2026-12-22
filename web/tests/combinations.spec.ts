import { expect, test } from "@playwright/test";
import {
	askFor,
	type Choices,
	type Draft,
	empty,
	type From,
	type Kind,
	options,
} from "@/setup";
import { read } from "./pretend";

type Combination = {
	from: From;
	kinds: Kind[];
	torrents?: string;
	apps: string[];
};

// The Go side has a plan for each of these. So the page may offer no others.
test("the page asks for the stacks that Croft has a plan for", () => {
	const found = read<Choices>("choices");
	const list = read<Combination[]>("combinations");
	for (const { from, kinds, torrents, apps } of list) {
		const draft: Draft = {
			...empty,
			from,
			kinds,
			picks: torrents ? { torrents } : {},
		};
		const name = `${from}, ${kinds}, ${torrents}`;
		const asked = askFor(found, draft).setup?.apps ?? [];
		expect([...asked].sort(), name).toEqual(apps);
		if (!torrents) continue;
		const offered = list
			.filter((c) => c.from === from && `${c.kinds}` === `${kinds}`)
			.map((c) => c.torrents);
		expect(
			options(found.apps, draft, "torrents")
				.map((a) => a.id)
				.sort(),
			name,
		).toEqual(offered.sort());
	}
});
