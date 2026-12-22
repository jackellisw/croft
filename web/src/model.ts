// What Croft answers to the pages. See docs/decisions/0023-a-new-interface.md.
// The Go side makes these, and web_test.go checks that the two agree. Plans,
// jobs and the setup wizard are in work.ts and setup.ts.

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
	/** The port of its page on this machine. 0 means that it has none. */
	port: number;
	version: string;
	checks: Check[];
	/** Containers that it uses, and whether it reaches them. */
	links: { to: string; health: Health }[];
	folders: { path: string; what: string }[];
	/** False if a restart would do harm, or if Croft can't do it. */
	can_restart: boolean;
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
	result: "worked" | "failed" | "undone" | "running" | "not fixed";
	say: string;
	/** Croft can take back only the newest change that has a way back. */
	can_undo: boolean;
	steps: { say: string; command: string; done: boolean }[];
};

// GET /api/films, from what the film manager already knows

export type Films = {
	/** Why there is no list. It is empty if there is one. */
	why: string;
	films: Film[];
};

export type Film = {
	/** What to ask /api/film for. */
	title: string;
	year: number;
	/** ok means that the file is there, and unknown that it isn't yet. */
	health: Health;
	line: string;
	added: string;
};

// POST /api/film {title: string}

export type Journey = {
	film: string;
	health: Health;
	say: string;
	/** The ID of the problem that explains it. It can be empty. */
	problem: string;
	/** The films that the title could mean, if there are several. */
	choices: string[];
	stops: {
		name: string;
		app: string;
		pack: string;
		health: Health;
		say: string;
	}[];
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
