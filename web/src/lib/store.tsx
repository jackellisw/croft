import {
	createContext,
	type ReactNode,
	useCallback,
	useContext,
	useEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import { pageOf } from "@/lib/router";
import type {
	App,
	CatalogApp,
	Connected,
	Event,
	Move,
	Opening,
	Owner,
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
import { type Draft, empty } from "@/setup";
import {
	type Access,
	type Ask,
	croft,
	type Issue,
	type Job,
	No,
	or,
	type Scope,
} from "@/work";

/** What is open on top of the page. Only one thing at a time. */
export type Open =
	/** back means that the person was here before, and closed what this led to. */
	| { kind: "problem"; id: string; back?: boolean }
	| {
			kind: "plan";
			ask: Ask;
			app?: AppRef;
			/** What the plan needs, if the page has it already. */
			typed?: Record<string, string>;
	  }
	| { kind: "job"; back?: boolean }
	| { kind: "handoff"; issue: Issue; after: Open }
	| { kind: "test"; route?: string; costs?: string }
	| { kind: "speed"; costs: string }
	| { kind: "connections"; provider: string; name: string }
	| { kind: "key"; app: string }
	| null;

/** Enough of an app to draw it. The pack names its logo. */
export type AppRef = { id: string; pack: string; name: string };

/** What a page asks for when it opens. Croft says it once for each check. */
type Answers = {
	updates: Update[];
	activity: Event[];
	catalog: CatalogApp[];
	requests: Requests;
	storage: Storage;
	performance: Performance;
	warm: Warm;
	several: Several;
	move: Move;
	try: Try;
	owner: Owner | null;
	connected: Connected[];
	open: Opening;
	settings: Settings;
	access: Access;
};
type Name = keyof Answers;
type Answered = { [K in Name]?: Answers[K] | No };

/** Before the person has chosen a stack, there is nothing to look at. So the page doesn't ask. */
const nothing: Partial<Answers> = {
	updates: [],
	activity: [],
	requests: { why: "", kinds: [], items: [], unnamed: [] },
	storage: { disks: [], folders: [] },
	performance: {
		tested_at: null,
		film: "",
		running: false,
		problem: "",
		cant_test: "",
		costs: "",
		measures: [],
		saw: [],
		plays: [],
		tips: [],
		machine: [],
		speed: null,
	},
	warm: {
		shown: false,
		can: false,
		line: "",
		on: false,
		limit: 0,
		used: "",
		films: [],
	},
	several: { container: "", apps: 0, moved: false, unsure: false },
	owner: null,
	connected: [],
	move: {
		container: "",
		moved: false,
		gone: false,
		apps: [],
		stay: [],
		unseen: [],
		folder: "",
		room: "",
		why: "",
		command: "",
	},
	try: {
		of: null,
		needs_key: false,
		choices: [],
		with: null,
		main: false,
		helper: "",
		managers: [],
		requests: "",
		people: [],
		people_unknown: false,
		unfinished: false,
		copied: "unknown",
	},
	open: { why: "", apps: [], stay: [] },
};
const nothingFound: Picture = {
	server: "This server",
	checked_at: "",
	health: "unknown",
	headline: "",
	problems: [],
	apps: [],
	others: [],
	routes: [],
};

type Store = {
	scope: Scope | No | undefined;
	choose: (name: string) => Promise<void>;
	picture: Picture | No | undefined;
	checking: boolean;
	/** Looks at everything again. It reads part of a film only if "reads" is true. */
	check: (reads?: boolean) => Promise<Picture | No | undefined>;
	/** Whether this page runs a speed test. */
	timing: boolean;
	testSpeed: () => Promise<Performance | No>;
	answers: Answered;
	need: (name: Name) => void;
	/** Asks again, because the page itself has changed something. */
	renew: (name: Name) => Promise<void>;
	job: Job | null;
	/** Why the page can't follow the job right now. */
	lost: string;
	/** Follows a plan that has just been approved. */
	follow: (job: Job) => void;
	open: Open;
	show: (open: Open) => void;
	message: string;
	say: (message: string) => void;
	draft: Draft;
	setDraft: (change: (draft: Draft) => Draft) => void;
};

const StoreContext = createContext<Store | null>(null);

/** Two containers of one app need different names. */
function named(found: Picture): Picture {
	const twice = (a: App) =>
		found.apps.some((b) => b.id !== a.id && b.name === a.name);
	return {
		...found,
		apps: found.apps.map((a) =>
			twice(a) ? { ...a, name: `${a.name} (${a.id})` } : a,
		),
	};
}

export function StoreProvider({ children }: { children: ReactNode }) {
	const [scope, setScope] = useState<Scope | No>();
	const [picture, setPicture] = useState<Picture | No>();
	const [checking, setChecking] = useState(false);
	const [timing, setTiming] = useState(false);
	const [answers, setAnswers] = useState<Answered>({});
	const [open, show] = useState<Open>(null);
	const [draft, setDraft] = useState(empty);
	const [message, say] = useMessage();

	const looks = useRef(false);
	const asked = useRef(new Set<Name>());
	const checks = useRef<Promise<Picture | No | undefined>>(null);

	const ask = useCallback(async (name: Name) => {
		asked.current.add(name);
		const found =
			looks.current || !(name in nothing)
				? await or<Answers[Name]>(croft[name]())
				: nothing[name];
		setAnswers((old) => ({ ...old, [name]: found }));
	}, []);

	const look = useCallback(
		async (reads: boolean) => {
			setChecking(true);
			const at = await or(croft.scope());
			setScope(at);
			looks.current = !(at instanceof No) && at.chosen !== "";
			// A page keeps what it shows until the new answer is there.
			const shown = [...asked.current];
			asked.current.clear();
			// A check also finds out what plays, so that answer has to wait for it.
			for (const name of shown) if (name !== "performance") ask(name);
			let found: Picture | No = at instanceof No ? at : nothingFound;
			if (looks.current) found = await or(croft.picture(reads));
			// A failed check replaces the last answer, because that may no longer be true.
			if (!(found instanceof No)) found = named(found);
			setPicture(found);
			setChecking(false);
			if (shown.includes("performance")) ask("performance");
			return found;
		},
		[ask],
	);

	// Two checks at once would only slow each other down.
	const check = useCallback(
		async (reads = false) => {
			// The check that is under way doesn't read a film.
			if (reads) await checks.current;
			checks.current ??= look(reads).finally(() => {
				checks.current = null;
			});
			return checks.current;
		},
		[look],
	);

	const testSpeed = useCallback(async () => {
		setTiming(true);
		const found = await or(croft.speed());
		if (!(found instanceof No))
			setAnswers((old) => ({ ...old, performance: found }));
		setTiming(false);
		return found;
	}, []);

	// A check that is under way began before the change was done.
	const checkAfter = useCallback(async () => {
		await checks.current;
		check();
	}, [check]);
	const { job, lost, follow } = useJob(checkAfter);

	const started = useRef(false);
	useEffect(() => {
		if (started.current) return;
		started.current = true;
		check();
	}, [check]);

	const need = useCallback(
		(name: Name) => {
			if (!asked.current.has(name)) ask(name);
		},
		[ask],
	);
	const choose = useCallback(
		async (name: string) => {
			await croft.choose(name);
			setPicture(undefined);
			setAnswers({});
			await check();
		},
		[check],
	);

	return (
		<StoreContext
			value={{
				scope,
				choose,
				picture,
				checking,
				check,
				timing,
				testSpeed,
				answers,
				need,
				renew: ask,
				job,
				lost,
				follow,
				open,
				show,
				message,
				say,
				draft,
				setDraft,
			}}
		>
			{children}
		</StoreContext>
	);
}

function useMessage() {
	const [message, setMessage] = useState("");
	const timer = useRef(0);
	const say = useCallback((text: string) => {
		clearTimeout(timer.current);
		setMessage(text);
		timer.current = window.setTimeout(() => setMessage(""), 3500);
	}, []);
	return [message, say] as const;
}

const forgot = "Croft was stopped. Activity shows how far it got.";

/** useJob follows the plan that runs, about once a second, and less often while it only waits. It
    stops asking when the plan is done, and "ended" then looks at how things are now. */
function useJob(ended: () => void) {
	const [job, setJob] = useState<Job | null>(null);
	const [lost, setLost] = useState("");
	const timer = useRef(0);
	const gone = useRef(false);
	const turn = useRef(0);

	const follow = useCallback(
		(first: Job) => {
			// A plan that waits can make way for another one, and then nobody follows the old one.
			const mine = ++turn.current;
			let waited = false;
			const next = (now: Job) => {
				setLost("");
				setJob(now);
				// The apps run once Croft waits, so there is something to look at.
				if (!now.running || (now.waiting && !waited)) ended();
				waited = now.waiting;
				if (now.running)
					timer.current = window.setTimeout(ask, waited ? 5000 : 1000);
			};
			const ask = async () => {
				const now = await or(croft.job());
				if (gone.current || mine !== turn.current) return;
				if (now === null)
					return next({
						...first,
						running: false,
						waiting: false,
						say: forgot,
					});
				if (!(now instanceof No)) return next(now);
				// Croft carries on without the page, so a lost answer isn't the end.
				setLost(now.message);
				timer.current = window.setTimeout(ask, 1000);
			};
			clearTimeout(timer.current);
			next(first);
		},
		[ended],
	);

	useEffect(() => {
		gone.current = false;
		return () => {
			gone.current = true;
			clearTimeout(timer.current);
		};
	}, []);

	const started = useRef(false);
	useEffect(() => {
		if (started.current) return;
		started.current = true;
		croft.job().then(
			(now) => (now?.running ? follow(now) : setJob(now)),
			() => {}, // The check says why Croft doesn't answer.
		);
	}, [follow]);
	return { job, lost, follow };
}

export function useStore() {
	const store = useContext(StoreContext);
	if (!store) throw new Error("useStore needs a StoreProvider.");
	return store;
}

/** useAnswer asks Croft for one thing when the page needs it. It is undefined until Croft has answered. */
export function useAnswer<K extends Name>(name: K): Answered[K] {
	const { answers, need, scope } = useStore();
	const known = scope !== undefined;
	useEffect(() => {
		if (known) need(name);
	}, [known, need, name]);
	return answers[name];
}

/** useWorld is what Croft found out about the stack. Before that, it is empty. */
export function useWorld(): Picture {
	const { picture } = useStore();
	return picture instanceof No || !picture ? nothingFound : picture;
}

/** usePage finds the address of an app's page, if that opens from here. No other part of the page
    makes such a link. */
export function usePage() {
	const { apps } = useWorld();
	return useCallback(
		(port = 0, path = "") => {
			const at = pageOf(port, apps);
			return at && at + path;
		},
		[apps],
	);
}

/** In the stack that Croft builds, every container has the name of its app with this in front. */
const unknownApp = (id: string): AppRef => {
	const pack = id.replace(/^croft-/, "");
	return { id, pack, name: pack };
};

/** useApp finds the name and the logo of a container. */
export function useApp() {
	const { apps } = useWorld();
	return useMemo(() => {
		const known = new Map(apps.map((a) => [a.id, a]));
		return (id: string): AppRef => known.get(id) ?? unknownApp(id);
	}, [apps]);
}

const mentions =
	/\b(container |(?:stop|start|restart|for|of) (?:container )?)([\w.-]*\w)(?![\w/])/gi;

/** useNames puts the names of the apps in a line that Croft wrote with the names of their containers. */
export function useNames() {
	const { apps } = useWorld();
	const nameOf = useApp();
	return (line: string) =>
		line.replace(mentions, (all, lead: string, id: string) =>
			id.startsWith("croft-") || apps.some((a) => a.id === id)
				? lead.replace(/container /i, "") + nameOf(id).name
				: all,
		);
}
