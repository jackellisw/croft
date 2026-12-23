import type { Form } from "@/another";
import type { Stop } from "@/components/track";
import type { Pace } from "@/lib/pace";
import type { AppRef } from "@/lib/store";
import type { Health } from "@/model";
import { type Ask, gather, type Part, type Step } from "@/work";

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
	/** alone means that films can come from no other app next to it. */
	alone?: boolean;
	/** also is a second source that it takes, with an account for that. */
	also?: string;
	/** speed means that the speed of the stack makes a difference to it. */
	speed?: boolean;
	/** only_films means that it finds no music and no books. */
	only_films?: boolean;
	/** accounts names what Croft can put in the app. */
	accounts: string[];
};

/** A Site is a service whose address Croft knows. */
export type Site = {
	id: string;
	name: string;
	site: string;
	/** values holds the fields that nobody has to type. */
	values: Record<string, string>;
	/** The rest is only there for a scraper. key says how to ask for its key, and same names
	    a question of an app that wants the same one. */
	short?: string;
	only_films?: boolean;
	key?: { name: string; why: string; say: string; same?: string };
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
		/** options are the only answers, if there are any. */
		options?: { id: string; name: string }[];
		optional?: boolean;
	}[];
	/** many is true if a person can have several. */
	many?: boolean;
	known?: Site[];
	/** needed means that an app can't start without it. */
	needed?: boolean;
};

/** A Quality is one answer to how good films and shows should look. */
export type Quality = {
	id: string;
	name: string;
	say: string;
	size: string;
	usual: boolean;
};

export type Choices = {
	why: string;
	folder: string;
	room: string;
	/** What this server has, in a sentence, and the speed that suits it. Both can be empty. */
	machine: string;
	fits: Pace | "";
	apps: Choice[];
	accounts: Account[];
	/** quality is null if no app can bring it about. Croft adds that app by itself, and "for"
	    lists the apps that can use it. */
	quality: {
		app: string;
		name: string;
		choices: Quality[];
		for: string[];
	} | null;
};

export type Review = {
	apps: string[];
	folders: { path: string; say: string }[];
	compose: string;
	links: string[] | null;
	accounts: string[] | null;
	access: string[] | null;
	/** open and shut name the apps that other devices at home can open, and those that stay on
	    the server because Croft can't give them a login. */
	open: string[] | null;
	shut: string[] | null;
	/** ports says where an app answers on this machine. */
	ports: { app: string; port: number }[] | null;
	/** True if warm up starts on in this stack. */
	warm_up: boolean;
};

/** A Kind is one thing that a library can hold. */
export type Kind = "films" | "music" | "books";

/** A Way is one thing that a stack does. */
export type Way =
	| "media-server"
	| "request-manager"
	| "film-manager"
	| "series-manager"
	| "music-server"
	| "music-manager"
	| "book-server"
	| "book-manager"
	| "indexer-manager"
	| "scraper"
	| "usenet"
	| "torrents"
	| "vpn"
	| "subtitles";

/** For a few of them a person can pick several apps. */
export type Several = Extract<Way, "book-server" | "scraper">;

export type From = "usenet" | "torrents" | "both";

/** A Draft is what the person has chosen so far. It is gone when they close the page. */
export type Draft = {
	kinds: Kind[];
	from?: From;
	/** picks holds only what differs from the usual app. Nothing means no app. */
	picks: Partial<Record<Way, string>>;
	/** several holds all the apps for a way, if they aren't just the usual one. */
	several: Partial<Record<Several, string[]>>;
	/** sites holds the services that the person has, by account. */
	sites: Record<string, string[]>;
	/** main is the provider that the apps ask first. */
	main?: string;
	folder?: string;
	/** pace is empty until the person picks another one than Croft suggests. */
	pace?: Pace;
	/** quality is empty until the person picks another one than the usual. */
	quality?: string;
	/** typed holds the files that the person handed over, by app. */
	typed: Record<string, { name: string; text: string }>;
	/** answers holds what they typed for the accounts, by a name such as "login.password". */
	answers: Record<string, string>;
	/** forms are open for a service that Croft doesn't know, by account. */
	forms: Record<string, Form>;
	/** home says whether other devices at home can open the apps that get the login. */
	home: boolean;
};

export const empty: Draft = {
	kinds: ["films"],
	picks: {},
	several: {},
	sites: {},
	typed: {},
	answers: {},
	forms: {},
	home: true,
};

/** wants says whether the library holds one of these. */
export const wants = (draft: Draft, ...kinds: Kind[]) =>
	kinds.some((k) => draft.kinds.includes(k));

/** findsBooks says whether an app looks for new books. Some people only have their own. */
const findsBooks = (draft: Draft) =>
	wants(draft, "books") && draft.picks["book-manager"] !== "";

/** finds says whether anything gets downloaded or streamed at all. */
export const finds = (draft: Draft) =>
	wants(draft, "films", "music") || findsBooks(draft);

/** has says whether files come this way, with these choices. */
export const has = (draft: Draft, way: "usenet" | "torrents") =>
	finds(draft) && (draft.from === way || draft.from === "both");

/** sourced says whether the person has chosen where files come from, if they have to. */
export const sourced = (draft: Draft) => !finds(draft) || !!draft.from;

const streams = (a: Choice) =>
	a.source === "usenet-streamed" || a.source === "debrid";

/** The jobs that a stack needs with these choices, in the order in which a person opens the apps. */
function needed(draft: Draft): Way[] {
	const films = wants(draft, "films");
	const music = wants(draft, "music");
	const needs: Record<Way, boolean> = {
		"media-server": films,
		"request-manager": films,
		"music-server": music,
		"book-server": wants(draft, "books"),
		"film-manager": films,
		"series-manager": films,
		"music-manager": music,
		"book-manager": findsBooks(draft),
		"indexer-manager": finds(draft),
		scraper: has(draft, "torrents"),
		usenet: has(draft, "usenet"),
		torrents: has(draft, "torrents"),
		vpn: has(draft, "torrents"),
		subtitles: films,
	};
	return (Object.keys(needs) as Way[]).filter((way) => needs[way]);
}

/** does says whether an app is one for this way. */
function does(app: Choice, way: Way, draft: Draft): boolean {
	if (way === "usenet")
		// The apps for books can't open what is streamed.
		return (
			app.source === "usenet-downloaded" ||
			(app.source === "usenet-streamed" && wants(draft, "films", "music"))
		);
	if (way === "torrents")
		return (
			app.job === "download-client" &&
			(app.source === "torrents" ||
				(app.source === "debrid" && wants(draft, "films", "music"))) &&
			!(app.alone && !app.also && has(draft, "usenet"))
		);
	return app.job === way;
}

const usualFirst = (a: Choice, b: Choice) => Number(b.usual) - Number(a.usual);

/** options lists the apps for one way, the usual one first. Only those with something to say are a choice. */
export function options(apps: Choice[], draft: Draft, way: Way): Choice[] {
	const both = way === "usenet" && takesBoth(apps, draft);
	if (both) return [both];
	const all = apps.filter((a) => does(a, way, draft)).sort(usualFirst);
	if (way === "scraper")
		return scrapes(apps, draft) ? all.filter((a) => suits(a, draft)) : [];
	const told = all.filter((a) => a.say);
	const list = told.length > 0 ? told : all.slice(0, 1);
	if (way !== "music-server") return list;
	// A media server plays music too. With films there is one already, so another makes no sense.
	const player = picked(apps, draft, "media-server");
	return [
		...list,
		...(wants(draft, "films") && player
			? [player]
			: options(apps, draft, "media-server")),
	];
}

/** scrapes says whether scrapers are any use. What they find is for a debrid service. An app
    that shares files itself can't use it. */
const scrapes = (apps: Choice[], draft: Draft) =>
	has(draft, "torrents") &&
	picked(apps, draft, "torrents")?.source === "debrid";

const suits = (a: { only_films?: boolean }, draft: Draft) =>
	!a.only_films || wants(draft, "films");

const scraper = "scraper";

/** scraperSites are the scrapers that somebody else runs, for a person with a key. */
export function scraperSites(found: Choices, draft: Draft): Site[] {
	const known = found.accounts.find((a) => a.id === scraper)?.known ?? [];
	return scrapes(found.apps, draft) ? known.filter((s) => suits(s, draft)) : [];
}

/** pickedSites are the ones that the person picked. */
export const pickedSites = (found: Choices, draft: Draft): Site[] =>
	scraperSites(found, draft).filter((s) =>
		draft.sites[scraper]?.includes(s.id),
	);

/** takesBoth is the app for torrents if it takes usenet too, so that no other app has to. */
function takesBoth(apps: Choice[], draft: Draft): Choice | undefined {
	if (!has(draft, "usenet") || !has(draft, "torrents")) return undefined;
	const app = picked(apps, draft, "torrents");
	return app?.also ? app : undefined;
}

export function picked(
	apps: Choice[],
	draft: Draft,
	way: Way,
): Choice | undefined {
	const all = options(apps, draft, way);
	const id = draft.picks[way];
	return id === "" ? undefined : (all.find((a) => a.id === id) ?? all[0]);
}

/** pickedAll are the apps for a way that can have several. */
export function pickedAll(
	apps: Choice[],
	draft: Draft,
	way: Several,
): Choice[] {
	const all = options(apps, draft, way);
	const ids = draft.several[way];
	return ids ? all.filter((a) => ids.includes(a.id)) : all.slice(0, 1);
}

/** saver is the app that saves books beside the one that streams, if it takes both. */
export function saver(apps: Choice[], draft: Draft): Choice | undefined {
	const way = has(draft, "usenet") ? "usenet" : "torrents";
	const first = has(draft, way) && picked(apps, draft, way);
	if (!first || !streams(first) || !findsBooks(draft)) return undefined;
	return apps
		.filter((a) => does(a, way, draft) && !streams(a))
		.sort(usualFirst)[0];
}

function appsFor(apps: Choice[], draft: Draft, way: Way): Choice[] {
	if (way === "book-server" || way === "scraper")
		return pickedAll(apps, draft, way);
	const app = picked(apps, draft, way);
	if (way === "usenet" || way === "torrents")
		return [app, saver(apps, draft)].filter((a) => a !== undefined);
	return app && (way !== "vpn" || shares(apps, draft)) ? [app] : [];
}

/** shares says whether an app shares files with others, who can then see where it is. */
const shares = (apps: Choice[], draft: Draft) =>
	has(draft, "torrents") &&
	appsFor(apps, draft, "torrents").some((a) => a.source === "torrents");

export const chosen = (apps: Choice[], draft: Draft): Choice[] => [
	...new Set(needed(draft).flatMap((way) => appsFor(apps, draft, way))),
];

/** qualityOf is how good films and shows will be. It is empty if none of the apps can use that. */
export function qualityOf(found: Choices, draft: Draft): Quality | undefined {
	const { quality } = found;
	if (!chosen(found.apps, draft).some((a) => quality?.for.includes(a.id)))
		return undefined;
	return (
		quality?.choices.find((c) => c.id === draft.quality) ??
		quality?.choices.find((c) => c.usual)
	);
}

/** stackOf is every app of the stack: the chosen ones, and the one that the quality brings. */
export function stackOf(found: Choices, draft: Draft): Choice[] {
	const { quality } = found;
	const brings = qualityOf(found, draft) ? quality?.app : undefined;
	return [
		...chosen(found.apps, draft),
		...found.apps.filter((a) => a.id === brings),
	];
}

/** qualityLacks names the accounts without which Croft can't set up the quality. */
export function qualityLacks(found: Choices, draft: Draft): string[] {
	const app = found.apps.find((a) => a.id === found.quality?.app);
	return entries(found, draft)
		.filter((e) => app?.accounts.includes(e.of) && filled(draft, e) !== "all")
		.map((e) => (e.of === login ? "your login" : e.name));
}

export type Extra = {
	way: Way;
	app: Choice;
	on: boolean;
	/** without is what the way has if the person says no. */
	without: string;
};

/** extras lists what a stack can do without. */
export function extras(apps: Choice[], draft: Draft): Extra[] {
	const extra = (way: Way, app?: Choice, without = ""): Extra[] =>
		app ? [{ way, app, on: picked(apps, draft, way) === app, without }] : [];
	const usenet = has(draft, "usenet") ? options(apps, draft, "usenet") : [];
	const saves = usenet.find((a) => !streams(a));
	return [
		...(wants(draft, "films")
			? extra("subtitles", options(apps, draft, "subtitles")[0])
			: []),
		...(saves ? extra("usenet", usenet.find(streams), saves.id) : []),
		...(shares(apps, draft)
			? extra("vpn", options(apps, draft, "vpn")[0])
			: []),
	];
}

/** taken lists the accounts that the chosen apps can use. */
function taken(found: Choices, draft: Draft): Account[] {
	const apps = stackOf(found, draft);
	return found.accounts
		.filter(
			(a) =>
				a.id !== scraper &&
				apps.some((app) => app.accounts.includes(a.id)) &&
				// The app that searches takes a usenet account, also if files only come as torrents.
				(!a.id.startsWith("usenet-") || has(draft, "usenet")),
		)
		.map((a) =>
			// This app gets its provider with its first settings, and never after that.
			a.id === provider && takesBoth(found.apps, draft)
				? { ...a, needed: true }
				: a,
		);
}

/** listed are the accounts for which Croft knows some services, so the person can pick theirs. */
export const listed = (found: Choices, draft: Draft): Account[] =>
	taken(found, draft).filter((a) => a.known?.length);

/** Croft doesn't know this service. A second one is "other-2". */
export const isOther = (site: string) => /^other(-\d+)?$/.test(site);

/** An Entry is one account to type. Its ID also names the service, as in "usenet-provider@example". */
export type Entry = Account & {
	of: string;
	site?: string;
	/** why says what it is for, if the page has no words of its own. */
	why?: string;
	/** sends names the accounts that get the answers, if that isn't just this one. */
	sends?: string[];
};

/** scraperKeys asks for the key of each scraper that needs one. An app can want the same key,
    and then a person types it once. */
function scraperKeys(found: Choices, draft: Draft): Entry[] {
	const a = found.accounts.find((a) => a.id === scraper);
	const apps = chosen(found.apps, draft);
	return pickedSites(found, draft).flatMap((site): Entry[] => {
		const { key } = site;
		if (!a || !key) return [];
		const own = `${scraper}@${site.id}`;
		const same = apps.some((app) => app.accounts.includes(key.same ?? ""));
		return [
			{
				...a,
				of: scraper,
				site: site.id,
				id: key.same ?? own,
				sends: key.same && same ? [own, key.same] : [own],
				name: key.name,
				say: key.say,
				why: key.why,
				// Without it, the scraper that the person picked wouldn't be there.
				needed: true,
				fields: a.fields.filter((f) => !site.values[f.id]),
			},
		];
	});
}

/** login is the one that a person makes up for all the apps. */
export const login = "login";

/** entries are all the accounts of these choices. */
export function entries(found: Choices, draft: Draft): Entry[] {
	const keys = scraperKeys(found, draft);
	const accounts = taken(found, draft).filter(
		(a) => !keys.some((k) => k.id === a.id),
	);
	const all = accounts.flatMap((a): Entry[] => {
		if (!a.known?.length || (a.needed && !draft.sites[a.id]?.length))
			return [{ ...a, of: a.id }];
		return (draft.sites[a.id] ?? []).map((site) => {
			const known = a.known?.find((k) => k.id === site);
			return {
				...a,
				of: a.id,
				site,
				id: `${a.id}@${site}`,
				name: known?.name ?? a.name,
				say: "",
				fields: a.fields.filter((f) => !known?.values[f.id]),
			};
		});
	});
	// The one login goes first, then what can't wait, and the usenet services last.
	const rank = (e: Entry) =>
		e.of === login ? -1 : e.needed ? 0 : e.of.startsWith("usenet-") ? 2 : 1;
	return [...all, ...keys].sort((a, b) => rank(a) - rank(b));
}

/** asked lists what the person still types in a step of its own. They typed all of a service that
    Croft doesn't know when they added it. */
export const asked = (found: Choices, draft: Draft) =>
	entries(found, draft).filter((e) => !e.site || !isOther(e.site));

export type Role = "main" | "backup";

export const provider = "usenet-provider";

/** roleOf says how the apps use a provider. There is one main one, and it means something only with several. */
export function roleOf(
	draft: Draft,
	e: Pick<Entry, "of" | "site">,
): Role | undefined {
	const sites = draft.sites[provider] ?? [];
	if (e.of !== provider || !e.site || sites.length < 2) return undefined;
	return e.site === mainOf(draft, sites) ? "main" : "backup";
}

const mainOf = (draft: Draft, sites: string[]) =>
	sites.find((s) => s === draft.main) ?? sites[0];

/** withRole gives a provider its role. Another one then changes too, so there is always one main one. */
export const withRole = (draft: Draft, e: Pick<Entry, "site">, role: Role) => ({
	main:
		role === "main"
			? e.site
			: draft.sites[provider]?.find((site) => site !== e.site),
});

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
	return answer(draft, a).every(
		([, value], i) => value || a.fields[i]?.optional,
	)
		? "all"
		: "some";
}

/** paceOf is the speed that the new apps start with. */
export const paceOf = (found: Choices, draft: Draft): Pace =>
	draft.pace ?? (found.fits || "fastest");

/** hasPace says whether the speed makes a difference to these apps. */
export const hasPace = (found: Choices, draft: Draft) =>
	chosen(found.apps, draft).some((a) => a.speed);

/** askFor asks for the plan that builds this stack. */
export function askFor(found: Choices, draft: Draft): Ask {
	const apps = chosen(found.apps, draft).map((a) => a.id);
	const typed = Object.fromEntries(
		Object.entries(draft.typed)
			.filter(([id]) => apps.includes(id))
			.map(([id, file]) => [id, file.text]),
	);
	const full = entries(found, draft).filter((e) => filled(draft, e) === "all");
	// One that the person skipped can't be the main one.
	const sites = full.flatMap((e) => (e.of === provider && e.site) || []);
	for (const e of full) {
		for (const [id, value] of answer(draft, e))
			for (const to of e.sends ?? [e.id])
				if (value) typed[to + id.slice(e.id.length)] = value;
		if (e.of === provider && sites.length > 1)
			typed[`${e.id}.role`] =
				e.site === mainOf(draft, sites) ? "main" : "backup";
	}
	return {
		kind: "setup",
		of: "",
		reads: false,
		setup: {
			folder: draft.folder ?? found.folder,
			apps,
			speed: hasPace(found, draft) ? paceOf(found, draft) : undefined,
			quality: qualityOf(found, draft)?.id,
			language: navigator.language,
			// Without a login there is nothing to open with.
			open: typed["login.password"] ? draft.home : undefined,
			typed,
		},
	};
}

const refOf = ({ id, name }: Choice): AppRef => ({ id, pack: id, name });

/** wayOf is the way that files will take. A stop without apps comes in a later step. */
export function wayOf(
	found: Choices,
	draft: Draft,
	health: (pack: string) => Health | undefined,
): Stop[] {
	const apps = chosen(found.apps, draft);
	const by = (test: (a: Choice) => boolean) => apps.filter(test);
	const one = (way: Way) =>
		needed(draft).includes(way) ? appsFor(found.apps, draft, way) : [];
	const stops: [string, Choice[]][] = [
		["Request", by((a) => a.job === "request-manager")],
		[
			"Find",
			by((a) => /^(film|series|music|book)-manager$/.test(a.job)).concat(
				one("indexer-manager"),
				one("scraper"),
			),
		],
		["Download", by((a) => a.source !== "" && !streams(a))],
		["Stream", by(streams)],
		["Watch", one("media-server")],
		["Listen", one("music-server")],
		["Read", one("book-server")],
	];
	return stops
		.filter(
			([name, own]) =>
				own.length > 0 || (name === "Download" && !sourced(draft)),
		)
		.map(([name, own]) => ({
			name,
			apps: own.map(refOf),
			health:
				own.length > 0 && own.every((a) => health(a.id) === "ok")
					? "ok"
					: "unknown",
			say:
				own.length > 3
					? `${own.length} apps`
					: own.map((a) => a.name).join(", ") || "Not chosen yet",
		}));
}

/** rowOf is every chosen app once, in the order of the way that files take. */
export function rowOf(found: Choices, draft: Draft): AppRef[] {
	const refs = [
		...wayOf(found, draft, () => undefined).flatMap((stop) => stop.apps),
		...stackOf(found, draft).map(refOf),
	];
	return refs.filter((a, i) => refs.findIndex((b) => b.id === a.id) === i);
}

/** opened names what a step opens to the home network. The apps start again right after it. */
const opened = (step?: Step) => {
	const apps = step?.say.match(
		/^Let your other devices at home open (.+)/,
	)?.[1];
	return apps?.includes(", if it ")
		? apps.split(", if it ")[0]
		: apps && "them";
};

const linked = "Link them to each other";

/** joins is the two sides of a step that links, such as what it adds and where to. */
const joins = (say: string) =>
	say.match(/^Add (.+?) to (.+?), once /)?.slice(1) ??
	say.match(/^In (.+?), change /)?.slice(1) ??
	[];

/** linksOf names a part that links by the app that all its steps are about, if there is one. */
function linksOf(steps: Step[]): string {
	const [first = [], ...rest] = steps.map((s) => joins(s.say));
	const about = first.find((name) =>
		rest.every((names) => names.includes(name)),
	);
	if (!about) return linked;
	return rest.length > 0
		? `Connect ${about}`
		: (steps[0]?.say.split(", once ")[0] ?? linked);
}

/** partsOf puts the many steps of a setup into the few that a person follows. The steps
    keep their order, and each one is still there with its command. */
export function partsOf(steps: Step[]): Part[] {
	const isPull = (s: Step) => s.command.startsWith("docker pull ");
	const pulls = steps.filter(isPull).length;
	const starts = steps.findIndex((s) => s.command.startsWith("docker compose"));
	const waits = steps.findIndex((s) => s.waits);
	const nameOf = (step: Step, i: number) => {
		if (!step.command || step.waits) return step.say;
		const open = opened(step) ?? (i > 0 ? opened(steps[i - 1]) : undefined);
		if (open) return `Open ${open} on your home network`;
		if (waits >= 0 && i > waits) return "Link it to the others";
		if (isPull(step)) return `Download ${pulls} ${pulls > 1 ? "apps" : "app"}`;
		if (i === 0) return "Make the folders";
		if (starts < 0 || i < starts) return "Write their first settings";
		if (i === starts) return "Start them";
		if (/^(Make|Set) your login in /.test(step.say)) return "Set your login";
		// This one stands alone, so its warning is about nothing else.
		if (step.effect === "Can't be undone") return step.say.split(", once ")[0];
		return /^docker restart |goes back as it was\.$/.test(step.command)
			? "Set their speed"
			: linked;
	};
	return gather(steps, nameOf).map((part) =>
		part.say === linked ? { ...part, say: linksOf(part.steps) } : part,
	);
}
