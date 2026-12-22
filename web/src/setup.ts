import type { Stop } from "@/components/track";
import type { Health } from "@/model";
import type { Ask, Step } from "@/work";

// What Croft says about a new stack. The Go side is internal/api/setup.go.

export type Choice = {
	id: string;
	name: string;
	job: string;
	source: string;
	short: string;
	say: string;
	usual: boolean;
	takes: { name: string; say: string; file: string } | null;
	/** accounts names what Croft can put in the app. */
	accounts: string[];
};

/** An Account is something to type once, for every app that needs it. */
export type Account = {
	id: string;
	name: string;
	say: string;
	fields: {
		id: string;
		name: string;
		note: string;
		secret: boolean;
		usual: string;
	}[];
};

export type Choices = {
	why: string;
	folder: string;
	room: string;
	apps: Choice[];
	accounts: Account[];
};

export type Review = {
	apps: string[];
	folders: { path: string; say: string }[];
	compose: string;
	links: string[] | null;
	accounts: string[] | null;
	access: string[] | null;
	open: string[] | null;
	/** ports says where an app answers on this machine. */
	ports: { app: string; port: number }[] | null;
};

/** A Way is one thing that a stack does, and the app for it. */
const ways = [
	"media-server",
	"request-manager",
	"film-manager",
	"series-manager",
	"indexer-manager",
	"usenet",
	"torrents",
	"vpn",
	"subtitles",
] as const;
export type Way = (typeof ways)[number];

export type From = "usenet" | "torrents" | "both";

/** A Draft is what the person has chosen so far. It is gone when they close the page. */
export type Draft = {
	from?: From;
	/** picks holds only what differs from the usual app. Nothing means no app. */
	picks: Partial<Record<Way, string>>;
	folder?: string;
	/** typed holds the files that the person handed over, by app. */
	typed: Record<string, { name: string; text: string }>;
	/** answers holds what they typed for the accounts, by a name such as "login.password". */
	answers: Record<string, string>;
};

export const empty: Draft = { picks: {}, typed: {}, answers: {} };

/** has says whether films come this way, with these choices. */
export const has = ({ from }: Draft, way: "usenet" | "torrents") =>
	from === way || from === "both";

function needed(draft: Draft): Way[] {
	return ways.filter((way) => {
		if (way === "usenet" || way === "torrents") return has(draft, way);
		return way !== "vpn" || has(draft, "torrents");
	});
}

/** options lists the apps for one way, the usual one first. Only those with something to say are a choice. */
export function options(apps: Choice[], way: Way): Choice[] {
	const all = apps.filter((a) =>
		way === "usenet" || way === "torrents"
			? a.source.startsWith(way)
			: a.job === way,
	);
	const told = all.filter((a) => a.say);
	return (told.length > 0 ? told : all.slice(0, 1)).sort(
		(a, b) => Number(b.usual) - Number(a.usual),
	);
}

export function picked(
	apps: Choice[],
	draft: Draft,
	way: Way,
): Choice | undefined {
	const all = options(apps, way);
	const id = draft.picks[way];
	return id === undefined ? all[0] : all.find((a) => a.id === id);
}

export const chosen = (apps: Choice[], draft: Draft): Choice[] =>
	needed(draft).flatMap((way) => picked(apps, draft, way) ?? []);

/** asked lists the accounts that the chosen apps can use. */
export function asked(found: Choices, draft: Draft): Account[] {
	const apps = chosen(found.apps, draft);
	return found.accounts.filter(
		(a) =>
			apps.some((app) => app.accounts.includes(a.id)) &&
			// The app that searches takes a usenet account, also if films only come as torrents.
			(!a.id.startsWith("usenet-") || has(draft, "usenet")),
	);
}

/** answer is what stands in each field of an account. */
export const answer = (draft: Draft, a: Account): [string, string][] =>
	a.fields.map((f) => {
		const id = `${a.id}.${f.id}`;
		return [id, draft.answers[id] ?? f.usual];
	});

/** filled says how much of an account the person typed. What was there already doesn't count. */
export function filled(draft: Draft, a: Account): "all" | "some" | "none" {
	const typed = answer(draft, a).filter(
		([, value], i) => value && value !== a.fields[i]?.usual,
	);
	if (typed.length === 0) return "none";
	return answer(draft, a).every(([, value]) => value) ? "all" : "some";
}

/** askFor asks for the plan that builds this stack. */
export function askFor(found: Choices, draft: Draft): Ask {
	const apps = chosen(found.apps, draft).map((a) => a.id);
	const typed = Object.fromEntries(
		Object.entries(draft.typed)
			.filter(([id]) => apps.includes(id))
			.map(([id, file]) => [id, file.text]),
	);
	for (const a of asked(found, draft))
		if (filled(draft, a) === "all")
			Object.assign(typed, Object.fromEntries(answer(draft, a)));
	return {
		kind: "setup",
		of: "",
		reads: false,
		setup: { folder: draft.folder ?? found.folder, apps, typed },
	};
}

/** wayOf is the way that a film will take. A stop without apps comes in a later step. */
export function wayOf(
	found: Choices,
	draft: Draft,
	health: (pack: string) => Health | undefined,
): Stop[] {
	const apps = chosen(found.apps, draft);
	const by = (test: (a: Choice) => boolean) => apps.filter(test);
	const streams = by((a) => a.source === "usenet-streamed");
	const saves = by((a) => a.source !== "" && !streams.includes(a));
	const stops: [string, Choice[]][] = [
		["Request", by((a) => a.job === "request-manager")],
		["Find", by((a) => /^(film|series|indexer)-manager$/.test(a.job))],
		["Download", saves],
		["Stream", streams],
		["Watch", by((a) => a.job === "media-server")],
	];
	return stops
		.filter(
			([name, own]) => own.length > 0 || (name === "Download" && !draft.from),
		)
		.map(([name, own]) => ({
			name,
			apps: own.map((a) => ({ id: a.id, pack: a.id, name: a.name })),
			health:
				own.length > 0 && own.every((a) => health(a.id) === "ok")
					? "ok"
					: "unknown",
			say: own.map((a) => a.name).join(", ") || "Chosen in step 2",
		}));
}

/** A Part is a few steps of a setup that a person reads as one. */
export type Part = { say: string; state: Step["state"]; steps: Step[] };

/** partsOf puts the many steps of a setup into the few that a person follows. The steps
    keep their order, and each one is still there with its command. */
export function partsOf(steps: Step[]): Part[] {
	const isPull = (s: Step) => s.command.startsWith("docker pull ");
	const pulls = steps.filter(isPull).length;
	const starts = steps.findIndex((s) => s.command.startsWith("docker compose"));
	const nameOf = (step: Step, i: number) => {
		if (!step.command) return step.say;
		if (isPull(step)) return `Download ${pulls} ${pulls > 1 ? "apps" : "app"}`;
		if (i === 0) return "Make the folders";
		if (starts < 0 || i < starts) return "Write their first settings";
		return i === starts ? "Start them" : "Link them to each other";
	};
	const parts: Part[] = [];
	steps.forEach((step, i) => {
		const say = nameOf(step, i);
		const last = parts.at(-1);
		if (last?.say === say) last.steps.push(step);
		else parts.push({ say, state: "todo", steps: [step] });
	});
	return parts.map((part) => ({ ...part, state: stateOf(part.steps) }));
}

function stateOf(steps: Step[]): Step["state"] {
	const states = steps.map((s) => s.state);
	if (states.includes("failed")) return "failed";
	if (states.every((s) => s === states[0])) return states[0] ?? "todo";
	return "now";
}
