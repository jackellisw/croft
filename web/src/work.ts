import { sessionKey, signedIn, signedOut } from "@/lib/session";
import type {
	CatalogApp,
	Connected,
	Event,
	Handoff,
	Journey,
	Kind as MediaKind,
	Move,
	Opening,
	Owner,
	OwnerVisit,
	Performance,
	Picture,
	Requests,
	Settings,
	Several,
	Storage,
	Try,
	Update,
	Warm,
} from "@/model";
import type { Review } from "@/setup";
import { sentence } from "@/words";

// What the page asks Croft, and what Croft says about plans and changes. The
// Go side is internal/api. The other answers are in model.ts.

/** The stacks on this machine. Croft looks only into the chosen one. */
export type Scope = {
	/** It is empty until the person has chosen. */
	chosen: string;
	/** True if Croft built the chosen stack, so that it can also add apps to it. */
	built: boolean;
	stacks: { name: string; apps: number; folder: string }[];
};

/** Whether other devices at home can open Croft. */
export type Access = {
	on: boolean;
	/** Where they find it. It is empty while they can't. */
	address: string;
	/** Why they can't, although it is on. */
	problem: string;
};

/** What Croft calls the stack that it builds. Choosing it means a new one, if it isn't there yet. */
export const ours = "croft";

/** stackTitle names a stack for a person. */
export const stackTitle = (name: string) =>
	({
		"all containers": "Everything on this machine",
		[ours]: "Your new server",
	})[name] ?? name;

export type Kind =
	| "fix"
	| "update"
	| "undo"
	| "setup"
	| "restart"
	| "remove"
	| "pace"
	| "connections"
	| "search"
	| "move"
	| "move-back"
	| "try"
	| "try-main"
	| "try-back"
	| "try-stop"
	| "owner"
	| "open";
export type State = "todo" | "now" | "done" | "failed" | "put back";

export type Ask = {
	kind: Kind;
	/** The problem to fix, the container to update, restart or remove, the pace, the address of the provider, what to search for again, or the pack of the media server to try. */
	of: string;
	/** How many connections the person's plan with that provider allows. */
	connections?: number;
	/** Whether Croft may read part of a film to test playback. */
	reads: boolean;
	/** Whether an app goes at once, even if it hasn't finished its downloads. */
	now?: boolean;
	/** Whether the settings of an app go too when a person stops trying it. */
	wipe?: boolean;
	/** The login for the apps that open to the home network. */
	typed?: Record<string, string>;
	setup?: {
		folder: string;
		apps: string[];
		/** Without one, the stack keeps its speed. */
		speed?: string;
		/** Without one, the stack keeps its quality. */
		quality?: string;
		/** What the browser calls the person's language, for the subtitles. */
		language?: string;
		/** Whether other devices at home can open the apps that get the login. */
		open?: boolean;
		typed: Record<string, string>;
	};
};

export type Step = {
	say: string;
	command: string;
	effect: string;
	state: State;
	/** The line that a person reads for this step and its neighbours with the same part. */
	part?: string;
	/** It only waits for a new app, which can take hours. */
	waits?: boolean;
};

/** A Part is a few steps that a person reads as one. */
export type Part = { say: string; state: State; steps: Step[] };

/** gather makes one part of the steps in a row that have the same name. A step without
    a name is a part of its own. */
export function gather(
	steps: Step[],
	nameOf: (step: Step, i: number) => string | undefined,
): Part[] {
	const parts: (Part & { name?: string })[] = [];
	steps.forEach((step, i) => {
		const name = nameOf(step, i);
		const last = parts.at(-1);
		if (name && last?.name === name) last.steps.push(step);
		else
			parts.push({ name, say: name ?? step.say, state: "todo", steps: [step] });
	});
	return parts.map(({ say, steps }) => ({ say, state: stateOf(steps), steps }));
}

function stateOf(steps: Step[]): State {
	const states = steps.map((s) => s.state);
	if (states.includes("failed")) return "failed";
	if (states.every((s) => s === states[0])) return states[0] ?? "todo";
	return "now";
}

export type Plan = {
	id: string;
	kind: Kind;
	of: string;
	title: string;
	why: string;
	steps: Step[];
	stops: string[];
	undo: string;
	back: string[];
	can_read: boolean;
	reads: boolean;
	/** Whether an app can finish its downloads before it is removed, and whether this plan lets it. */
	can_finish: boolean;
	finishes: boolean;
	expires: string;
	review?: Review;
	/** What the person types to approve it, next to the password. */
	wants?: Want[];
	/** The person approved all of it before, as part of a setup, so it needs no password. */
	granted?: boolean;
};

export type Want = {
	id: string;
	name: string;
	note?: string;
	secret: boolean;
	/** Where to get it, if it isn't something to make up. */
	link?: string;
};

export type Job = {
	plan: string;
	kind: Kind;
	of: string;
	title: string;
	started: string;
	running: boolean;
	/** The apps of a new stack run, and Croft waits for one of them before it does the rest. Another plan can be approved. */
	waiting: boolean;
	worked: boolean;
	/** The apps run, and finish has steps that Croft didn't get to. */
	unfinished: boolean;
	can_undo: boolean;
	steps: Step[];
	say: string;
	more: string[];
	finish: string[];
};

/** What a person hands to their own AI agent: a problem by its ID, or the last job by its plan. */
export type Issue = { problem: string } | { job: string };

/** No is an answer that isn't what the person asked for. */
export class No extends Error {
	constructor(
		message: string,
		/** wrong is a wrong password, and gone means that Croft doesn't answer. */
		readonly why?: "wrong" | "gone",
	) {
		super(message);
	}
}

async function call<T>(
	path: string,
	body?: unknown,
	signal?: AbortSignal,
): Promise<T> {
	let answer: Response;
	const key = sessionKey();
	try {
		answer = await fetch(`/api/${path}`, {
			method: body === undefined ? "GET" : "POST",
			headers: {
				"Content-Type": "application/json",
				...(key && { "X-Croft-Key": key }),
			},
			body: body === undefined ? undefined : JSON.stringify(body),
			signal,
		});
	} catch {
		throw new No("Croft isn't running. Start it with croft serve.", "gone");
	}
	if (answer.status === 401) signedOut(key);
	const said = await answer.json().catch(() => undefined);
	if (!answer.ok || said === undefined)
		throw new No(
			sentence(said?.error ?? "Croft gave no reason"),
			answer.status === 403 ? "wrong" : undefined,
		);
	return said;
}

/** or turns a refusal into an answer, for a page that shows either. */
export const or = <T>(asked: Promise<T>): Promise<T | No> =>
	asked.catch((no: No) => no);

/** enter keeps the key that Croft gives to a page that has signed in. */
const enter = (path: string, body: unknown) =>
	call<{ key: string }>(path, body).then(({ key }) => signedIn(key));

export const croft = {
	access: () => call<Access>("access"),
	setAccess: (on: boolean, password: string) =>
		enter("access", { on, password }),
	signIn: (password: string) => enter("signin", { password }),
	signOut: async () => {
		await call<unknown>("signout", {});
		signedIn("");
		signedOut("");
	},
	scope: () => call<Scope>("scope"),
	choose: (name: string) => call<unknown>("scope", { name }),
	picture: (reads: boolean) => call<Picture>("picture", { read_media: reads }),
	updates: () => call<Update[]>("updates", {}),
	catalog: () => call<CatalogApp[]>("catalog"),
	activity: () => call<Event[]>("activity"),
	requests: () => call<Requests>("requests"),
	request: (kind: MediaKind | "", title: string) =>
		call<Journey>("request", { kind, title }),
	storage: () => call<Storage>("storage"),
	performance: () => call<Performance>("performance"),
	speed: () => call<Performance>("speed", { read_media: true }),
	warm: () => call<Warm>("warm"),
	setWarm: (on: boolean, limit: number) => call<Warm>("warm", { on, limit }),
	several: () => call<Several>("several"),
	move: () => call<Move>("move"),
	try: () => call<Try>("try"),
	open: () => call<Opening>("open"),
	/** Plays the start of a film with the server that somebody tries. */
	tryFilm: () => call<Try>("try/film", { read_media: true }),
	/** The app that waits for the person to sign in at its maker. */
	owner: () => call<Owner | null>("owner"),
	openOwner: () => call<OwnerVisit>("owner/open", {}),
	askOwner: (visit: string) => call<OwnerVisit>("owner/ask", { visit }),
	connected: () => call<Connected[]>("connected"),
	settings: () => call<Settings>("settings"),
	/** A new password ends every session, so this page signs in again. */
	password: async (current: string, next: string) => {
		await call<null>("password", { current, next });
		if (sessionKey()) await croft.signIn(next);
		return null;
	},
	key: (app: string, key: string) => call<null>("key", { app, key }),
	plan: (ask: Ask) => call<Plan>("plan", ask),
	approve: (plan: string, password: string, typed?: Record<string, string>) =>
		call<Job>("approve", { plan, password, typed }),
	job: () => call<Job | null>("job"),
	/** Croft runs a whole check for this, so ask only when a person wants it. */
	handoff: (issue: Issue, signal: AbortSignal) =>
		call<Handoff>("handoff", issue, signal),
	setup: () => call<import("@/setup").Choices>("setup"),
};
