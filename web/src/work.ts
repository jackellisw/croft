import type {
	CatalogApp,
	Event,
	Journey,
	Kind as MediaKind,
	Performance,
	Picture,
	Requests,
	Settings,
	Storage,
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

/** What Croft calls the stack that it builds. Choosing it means a new one, if it isn't there yet. */
export const ours = "croft";

/** stackTitle names a stack for a person. */
export const stackTitle = (name: string) =>
	({
		"all containers": "Everything on this machine",
		[ours]: "Your new server",
	})[name] ?? name;

export type Kind =
	"fix" | "update" | "undo" | "setup" | "restart" | "pace" | "connections";
export type State = "todo" | "now" | "done" | "failed" | "put back";

export type Ask = {
	kind: Kind;
	/** The problem to fix, the container to update or restart, the pace, or the address of the provider. */
	of: string;
	/** How many connections the person's plan with that provider allows. */
	connections?: number;
	/** Whether Croft may read part of a film to test playback. */
	reads: boolean;
	setup?: {
		folder: string;
		apps: string[];
		/** Without one, the stack keeps its speed. */
		speed?: string;
		typed: Record<string, string>;
	};
};

export type Step = {
	say: string;
	command: string;
	effect: string;
	state: State;
};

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
	expires: string;
	review?: Review;
};

export type Job = {
	plan: string;
	kind: Kind;
	of: string;
	title: string;
	started: string;
	running: boolean;
	worked: boolean;
	can_undo: boolean;
	steps: Step[];
	say: string;
	more: string[];
	finish: string[];
};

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

async function call<T>(path: string, body?: unknown): Promise<T> {
	let answer: Response;
	try {
		answer = await fetch(`/api/${path}`, {
			method: body === undefined ? "GET" : "POST",
			headers: { "Content-Type": "application/json" },
			body: body === undefined ? undefined : JSON.stringify(body),
		});
	} catch {
		throw new No("Croft isn't running. Start it with croft serve.", "gone");
	}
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

export const croft = {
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
	settings: () => call<Settings>("settings"),
	password: (current: string, next: string) =>
		call<null>("password", { current, next }),
	key: (app: string, key: string) => call<null>("key", { app, key }),
	plan: (ask: Ask) => call<Plan>("plan", ask),
	approve: (plan: string, password: string) =>
		call<Job>("approve", { plan, password }),
	job: () => call<Job | null>("job"),
	setup: () => call<import("@/setup").Choices>("setup"),
};
