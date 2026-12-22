import { sentence } from "@/words";

// What Croft's API answers. The Go side is internal/overview, and web_test.go
// checks that the two agree.

export type Status = "ok" | "broken" | "blocked" | "unknown";

export type Detail = {
	title: string;
	stopped?: string;
	text: string;
	evidence?: string[];
	fix?: { say: string; command?: string };
	problem?: string;
	notes?: string[];
	test?: boolean;
};

export type Step = {
	name: string;
	apps: string[];
	status: Status;
	word: string;
	details: Detail[];
};

export type Source = {
	name: string;
	status: Status;
	summary: string;
	steps: Step[];
};

export type Overview = {
	status: Status;
	headline: string[];
	note: string;
	checked_at: string;
	sources: Source[];
	not_checked: string[];
};

/** Problem is a failed check, in words for the person. */
export class Problem extends Error {
	constructor(
		readonly headline: string,
		note: string,
	) {
		super(note);
	}
}

/** check asks Croft to look at the stack. It reads from a mount only if readMedia is true. */
export async function check(readMedia: boolean): Promise<Overview> {
	let answer: Response;
	try {
		answer = await fetch("/api/check", {
			method: "POST",
			headers: { "Content-Type": "application/json" },
			body: JSON.stringify({ read_media: readMedia }),
		});
	} catch {
		throw new Problem(
			"Croft isn't running.",
			"Start it with croft serve, then check again.",
		);
	}
	const body = await answer.json().catch(() => null);
	if (!answer.ok || !body) {
		throw new Problem(
			"Croft couldn't check your stack.",
			sentence(body?.error ?? "Croft gave no reason"),
		);
	}
	return body;
}
