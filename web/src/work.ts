import type { Review } from "@/setup";
import { sentence } from "@/words";

// What Croft says about plans and changes. The Go side is internal/api/work.go.

export type Kind = "fix" | "update" | "undo" | "setup" | "restart";
export type State = "todo" | "now" | "done" | "failed" | "put back";

export type Ask = {
	kind: Kind;
	of: string;
	reads: boolean;
	setup?: { folder: string; apps: string[]; typed: Record<string, string> };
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

export type Update = {
	container: string;
	app: string;
	newer: boolean;
	why: string;
};

/** No is an answer that isn't what the person asked for. wrong is true for a wrong password. */
export class No extends Error {
	constructor(
		message: string,
		readonly wrong = false,
	) {
		super(message);
	}
}

export async function call<T>(path: string, body?: unknown): Promise<T> {
	let answer: Response;
	try {
		answer = await fetch(`/api/${path}`, {
			method: body === undefined ? "GET" : "POST",
			headers: { "Content-Type": "application/json" },
			body: body === undefined ? undefined : JSON.stringify(body),
		});
	} catch {
		throw new No("Croft isn't running. Start it with croft serve.");
	}
	const said = await answer.json().catch(() => undefined);
	if (!answer.ok || said === undefined)
		throw new No(
			sentence(said?.error ?? "Croft gave no reason"),
			answer.status === 403,
		);
	return said;
}

export const plan = (ask: Ask) => call<Plan>("plan", ask);
export const updates = () => call<Update[]>("updates", {});
export const job = () => call<Job | null>("job");
export const approve = (id: string, password: string) =>
	call<Job>("approve", { plan: id, password });
