// What Croft answers to the pages. See docs/decisions/0023-a-new-interface.md.
// The Go side makes these, and web_test.go checks that the two agree. Plans,
// jobs and the setup wizard are in work.ts and setup.ts.

import type { Pace } from "@/lib/pace";

/** unknown means that Croft didn't check. It must never look like ok. */
export type Health = "ok" | "warning" | "broken" | "unknown";

export type Group =
	| "Watch"
	| "Request"
	| "Find"
	| "Download"
	| "Stream"
	| "Music"
	| "Books"
	| "Network"
	| "Extras";

/** What a check is about. */
export type Topic =
	"Running" | "Connections" | "Storage" | "Accounts" | "Playback" | "Reports";

// POST /api/picture {read_media: boolean}

export type Picture = {
	/** The name of this machine. */
	server: string;
	checked_at: string;
	health: Health;
	/** One short line for the whole stack. */
	headline: string;
	/** The worst first. One cause is one problem, however many apps feel it. */
	problems: Problem[];
	apps: App[];
	/** Containers that Croft doesn't know. */
	others: string[];
	routes: Route[];
};

export type App = {
	/** The container. */
	id: string;
	/** The pack, which also names the logo. */
	pack: string;
	name: string;
	what: string;
	group: Group;
	health: Health;
	/** A few words, such as "Working" or "Needs an API key". */
	line: string;
	/** The port of its page on this machine. 0 means that it has none, or that it is stopped. */
	port: number;
	/** Whether other devices at home can open that page. If not, "at" is the one address where
	    it answers. */
	everywhere: boolean;
	at: string;
	version: string;
	checks: Check[];
	/** Containers that it uses, and whether it reaches them. */
	links: { to: string; health: Health }[];
	folders: { path: string; what: string }[];
	/** False if a restart would do harm, or if Croft can't do it. */
	can_restart: boolean;
};

/** What Croft can do about the apps that open only on the server. */
export type Opening = {
	/** Why Croft can't open any. It is empty if it can. */
	why: string;
	/** These open together, once they have a login. */
	apps: OpenApp[];
	/** These stay on the server, each with its reason. */
	stay: OpenApp[];
};

export type OpenApp = {
	container: string;
	pack: string;
	name: string;
	why?: string;
};

export type Check = {
	id: string;
	topic: Topic;
	/** Without the app's name and the full stop. */
	say: string;
	health: Health;
	saw: string[];
};

export type Problem = {
	/** The ID to ask a plan for. */
	id: string;
	health: "broken" | "warning" | "unknown";
	title: string;
	/** One sentence. It can be empty. */
	why: string;
	/** Containers. The first one is the cause. */
	apps: string[];
	/** The IDs of the routes that stop because of it. */
	routes: string[];
	/** The one thing to do. null means that Croft only tells. */
	action: Action | null;
	/** What the person can do, for a problem that Croft can't fix. */
	advice: string;
	command: string;
	saw: string[];
};

export type Action =
	| { kind: "fix"; say: string }
	| { kind: "key"; say: string; app: string }
	| { kind: "open"; say: string; app: string }
	/** It reads part of a film, which can cost money. */
	| { kind: "test"; say: string; costs: string };

/** A Route is one way that a film gets to the TV. */
export type Route = {
	id: string;
	name: string;
	health: Health;
	line: string;
	stops: { name: string; apps: string[]; health: Health; word: string }[];
	/** True if the person can ask Croft to test playback here. */
	test: boolean;
};

// POST /api/updates {}

export type Update = {
	container: string;
	app: string;
	newer: boolean;
	/** Versions, if Croft knows them. */
	from: string;
	to: string;
	/** Why Croft can't update it. */
	why: string;
};

// GET /api/catalog

export type CatalogApp = {
	pack: string;
	name: string;
	what: string;
	group: Group;
	installed: boolean;
	support: "sets up" | "checks only";
	usual: boolean;
};

// GET /api/activity, the newest first

export type Event = {
	id: number;
	title: string;
	/** The container that it is about. It can be empty. */
	app: string;
	pack: string;
	started: string;
	result:
		| "worked"
		| "failed"
		| "undone"
		| "running"
		| "not fixed"
		| "unfinished";
	say: string;
	/** Croft can take back only the newest change that has a way back. */
	can_undo: boolean;
	steps: { say: string; command: string; done: boolean }[];
};

// GET /api/requests, from what the apps already know

export type Kind = "tv" | "film" | "music" | "book";

export type Requests = {
	/** Which apps couldn't tell, and why. It is empty if they all could. */
	why: string;
	/** The kinds that an app here finds. The others don't show. */
	kinds: Kind[];
	/** What is still to come first. */
	items: Request[];
	/** Requests that Croft can only count. Their names would take a call for each to the internet. */
	unnamed: {
		kind: Kind;
		count: number;
		health: Health;
		line: string;
		app: string;
	}[];
};

export type Request = {
	kind: Kind;
	title: string;
	year: number;
	/** ok means that Croft saw it in an app that shows it. */
	health: Health;
	line: string;
	/** Some of it is still to come. What isn't ok can be here all the same, if Croft couldn't check. */
	waiting: boolean;
	added: string;
	stops: { name: string; health: Health }[];
};

// POST /api/request {kind: Kind | "", title: string}

export type Journey = {
	kind: Kind | "";
	title: string;
	health: Health;
	say: string;
	/** The container that says why it got no further, or that shows it. It can be empty. */
	app: string;
	/** The ID of the problem that explains it. It can be empty. */
	problem: string;
	/** What to search for again, for a plan. It is empty if a new search can't help. */
	search: string;
	/** What the title could mean, if there are several. */
	choices: { kind: Kind; title: string }[];
	stops: {
		name: string;
		app: string;
		pack: string;
		health: Health;
		say: string;
	}[];
	/** The newest missing parts, such as episodes. missing_total counts all of them. */
	missing: { name: string; health: Health; line: string }[];
	missing_total: number;
};

// GET /api/storage

export type Storage = {
	disks: { path: string; used: number; free: number }[];
	folders: {
		path: string;
		name: string;
		/** The disk that it is on, or "" for streamed films. */
		disk: string;
		health: Health;
		line: string;
		apps: string[];
	}[];
};

// GET /api/performance
// POST /api/speed {read_media: true}, answers the same once the test is done

export type Measure = {
	id: "start" | "skip" | "fetch";
	name: string;
	line: string;
	/** It is empty if there is no number. */
	value: string;
	/** null until somebody has measured the machine to compare with. */
	compare: {
		machine: string;
		value: string;
		/** From 0 to 1, where 1 is at least as fast as that machine. */
		score: number;
		fast: boolean;
	} | null;
	/** The parts add up to the value. */
	parts: { name: string; share: number; value: string }[];
	so: string;
};

export type Performance = {
	tested_at: string | null;
	film: string;
	running: boolean;
	/** Why the last test gave no numbers, or "". */
	problem: string;
	/** Why there is nothing to test with, or "". */
	cant_test: string;
	costs: string;
	measures: Measure[];
	/** How Croft got the numbers. */
	saw: string[];
	/** What each device played last, as far as Croft saw it. */
	plays: {
		device: string;
		app: string;
		title: string;
		way: "direct" | "converted" | "unknown";
		why: string;
		at: string;
	}[];
	tips: {
		id: string;
		title: string;
		line: string;
		helps: string;
		/** The usenet provider that the tip asks about, what the person calls it, and an app that uses it. */
		provider?: string;
		name?: string;
		pack?: string;
	}[];
	machine: { name: string; value: string }[];
	/** Null if no app has a setting for it. */
	speed: {
		/** Empty if Croft can't tell. Custom means that somebody chose values of their own. */
		now: Pace | "custom" | "";
		/** The one that suits this server, or "". */
		fits: Pace | "";
		/** Whether Croft can change anything. */
		changes: boolean;
		rows: {
			pack: string;
			app: string;
			container: string;
			name: string;
			/** Empty if Croft can't see it. */
			now: string;
			wants: Record<Pace, string>;
			fits: Pace[];
			/** Why Croft can't change it, or "". */
			why: string;
		}[];
	} | null;
};

// GET /api/warm, and POST /api/warm {on, limit} answers the same

export type Warm = {
	/** False if no films stream here. */
	shown: boolean;
	/** False if it can't help. The line then says why. */
	can: boolean;
	line: string;
	on: boolean;
	/** In GB a day, and 0 is no limit. */
	limit: number;
	/** How much Croft read today. */
	used: string;
	/** ready is true only if Croft read it, and it can still be at hand. */
	films: { title: string; why: string; ready: boolean }[];
};

// GET /api/several looks for a container that holds several apps. It calls no app.

export type Several = {
	/** Empty if Croft found none. */
	container: string;
	apps: number;
	/** True if they have moved, and the old container is still there. */
	moved: boolean;
	/** True if Croft couldn't look into some folders, so there can still be one. */
	unsure: boolean;
};

// GET /api/move says what can move out of it, or what did

export type Move = {
	/** Empty if Croft found none. */
	container: string;
	moved: boolean;
	/** True if the old container isn't there any more. */
	gone: boolean;
	apps: { pack: string; name: string; what: string; container?: string }[];
	/** Apps that stay behind. */
	stay: { pack: string; name: string; what: string; why?: string }[];
	/** Folders that Croft couldn't look into. */
	unseen: string[];
	folder: string;
	room: string;
	/** Why nothing can move, or "". The command helps, if there is one. */
	why: string;
	command: string;
};

// GET /api/try, and POST /api/try/film {read_media: true} for the same answer after a test

export type Try = {
	/** The media server that is there. null means that there is none. */
	of: TryServer | null;
	/** Why nobody can try another one here. */
	why?: string;
	/** True if a key for the one that is there would help. */
	needs_key: boolean;
	/** What somebody can try. There is nothing during a trial. */
	choices: {
		pack: string;
		name: string;
		line: string;
		/** How people get in. */
		logins: string;
		/** What costs extra. */
		paid?: string;
	}[];
	/** The one that somebody tries. */
	with: TryServer | null;
	/** True if that is the main one now. */
	main: boolean;
	/** The app that copies watch history. */
	helper: string;
	/** The apps that tell a media server about new films. */
	managers: string[];
	/** The app for requests, or "". */
	requests: string;
	people: { name: string; owner: boolean; joined: Health }[];
	people_unknown: boolean;
	/** True while the last steps of the trial aren't done. */
	unfinished: boolean;
	/** Whether the new one has the watch history of the main person. */
	copied: Health;
};

export type TryServer = {
	pack: string;
	name: string;
	container: string;
	port: number;
	/** null means that Croft couldn't ask. */
	titles: number | null;
	/** Whether it hears about new films. */
	told: Health;
	/** When a person last tested it, or null. */
	tested: string | null;
	/** What went wrong then. */
	problem?: string;
};

// GET /api/settings

export type Settings = {
	password: boolean;
	keys: {
		app: string;
		pack: string;
		name: string;
		/** found means that Croft reads it from the app's own settings. */
		state: "found" | "saved" | "missing" | "refused";
		/** Where to get one. */
		where: string;
	}[];
};

// POST /api/password {current: string, next: string}, answers null
// POST /api/key {app: string, key: string}, answers null once the app takes the key

// POST /api/handoff {problem: string} or {job: string}, which is a problem's ID or the last job's plan

export type Handoff = {
	/** Markdown, without secrets. It has lines from logs in it, so show it only as plain text. */
	text: string;
	/** What to read before sharing the text. It can be empty. */
	note: string;
};

/** An app that belongs to the person's account at its maker, and waits for them to sign in. */
export type Owner = {
	container: string;
	pack: string;
	name: string;
	button: string;
	say: string;
	/** What Croft does after that. */
	parts: string[];
	/** The app is theirs already, and only the rest is left. */
	signed: boolean;
	/** The other way: a code that the person copies at the maker. */
	code: {
		id: string;
		name: string;
		note: string;
		link: string;
		/** What a code looks like, and what to say about anything else. */
		pattern: string;
		wrong: string;
		/** What a job says if the app didn't take the code. */
		late: string;
	};
};

/** How a sign-in goes. In "paste", the maker gave no code. In "other", the app belongs to another account. */
export type OwnerVisit = {
	visit: string;
	page?: string;
	state:
		| "waiting"
		| "done"
		| "late"
		| "refused"
		| "offline"
		| "paste"
		| "other";
};

/** What an app is connected to. Croft has just asked the app. */
export type Connected = {
	app: string;
	to: string[];
	missing: string[];
	added: string[];
	/** A page of the app with something that Croft chose. */
	shortcut: { say: string; path: string } | null;
};
