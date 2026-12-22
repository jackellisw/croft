import { type Ask, call, type Plan } from "@/work";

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
export type Way =
	| "media-server"
	| "request-manager"
	| "film-manager"
	| "series-manager"
	| "indexer-manager"
	| "usenet"
	| "torrents"
	| "vpn";

export const ways: [Way, string][] = [
	["media-server", "Watch"],
	["request-manager", "Ask for films and TV"],
	["film-manager", "Find films"],
	["series-manager", "Find TV"],
	["indexer-manager", "Search your sites"],
	["usenet", "Get from usenet"],
	["torrents", "Get torrents"],
	["vpn", "Hide your address"],
];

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

export function needed({ from }: Draft): [Way, string][] {
	return ways.filter(([way]) => {
		if (way === "usenet") return from !== "torrents";
		return way !== "torrents" && way !== "vpn" ? true : from !== "usenet";
	});
}

/** options lists the apps for one way. Only those with something to say are a choice. */
export function options(apps: Choice[], way: Way): Choice[] {
	const all = apps.filter((a) =>
		way === "usenet" || way === "torrents"
			? a.source.startsWith(way)
			: a.job === way,
	);
	const told = all.filter((a) => a.say);
	return told.length > 0 ? told : all.slice(0, 1);
}

export function picked(
	apps: Choice[],
	draft: Draft,
	way: Way,
): Choice | undefined {
	const list = options(apps, way);
	const id = draft.picks[way];
	if (id === undefined) return list.find((a) => a.usual) ?? list[0];
	return list.find((a) => a.id === id);
}

export function chosen(apps: Choice[], draft: Draft): Choice[] {
	return needed(draft).flatMap(([way]) => picked(apps, draft, way) ?? []);
}

/** asked lists the accounts that the chosen apps can use. */
export function asked(found: Choices, draft: Draft): Account[] {
	const apps = chosen(found.apps, draft);
	return found.accounts.filter((a) =>
		apps.some((app) => app.accounts.includes(a.id)),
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

export const choices = () => call<Choices>("setup");

export function planSetup(found: Choices, draft: Draft): Promise<Plan> {
	const apps = chosen(found.apps, draft).map((a) => a.id);
	const typed = Object.fromEntries(
		Object.entries(draft.typed)
			.filter(([id]) => apps.includes(id))
			.map(([id, file]) => [id, file.text]),
	);
	for (const a of asked(found, draft))
		if (filled(draft, a) === "all")
			Object.assign(typed, Object.fromEntries(answer(draft, a)));
	const ask: Ask = {
		kind: "setup",
		of: "",
		reads: false,
		setup: { folder: draft.folder ?? found.folder, apps, typed },
	};
	return call<Plan>("plan", ask);
}
