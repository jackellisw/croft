import { ArrowUpRight, LoaderCircle } from "lucide-react";
import {
	type FormEvent,
	type ReactNode,
	useCallback,
	useEffect,
	useRef,
	useState,
} from "react";
import { linkTo } from "@/lib/router";
import { useAnswer, useStore } from "@/lib/store";
import { cn } from "@/lib/utils";
import type { Owner, OwnerVisit } from "@/model";
import { type Ask, croft, type Job, No, or } from "@/work";
import { HandOffButton } from "./hand-off";
import { Logo } from "./logo";
import { Left } from "./plan-dialog";
import { Button } from "./ui/button";
import { Card } from "./ui/card";
import { Field } from "./ui/field";

/** useOwner is the app that waits for the person to sign in at its maker, if one does. */
export function useOwner(): Owner | null | undefined {
	const found = useAnswer("owner");
	return found instanceof No ? null : found;
}

const ask: Ask = { kind: "owner", of: "", reads: false };

type State = OwnerVisit["state"] | "idle" | "opening" | "going on";

const between = 2000;

/** useSignIn opens the maker's page in a new tab, and follows how the sign-in goes for as long as
    this page is open. Then Croft goes on by itself. */
function useSignIn(owner: Owner) {
	const { follow, show } = useStore();
	const [state, setState] = useState<State>("idle");
	const [no, setNo] = useState<No>();
	/** The maker's page, for a browser that didn't open it. */
	const [page, setPage] = useState("");
	const timer = useRef(0);
	const turn = useRef(0);

	const stop = useCallback(() => {
		turn.current++;
		clearTimeout(timer.current);
	}, []);
	useEffect(() => stop, [stop]);

	const fail = (why: No) => {
		setNo(why);
		setState("idle");
	};

	const goOn = async (typed: Record<string, string>) => {
		stop();
		const mine = turn.current;
		setNo(undefined);
		setState("going on");
		const plan = await or(croft.plan(ask));
		if (mine !== turn.current) return;
		if (plan instanceof No) return fail(plan);
		if (!plan.granted) {
			// Croft was restarted since the setup, so the person reads and approves the rest again.
			setState("idle");
			const { container, pack, name } = owner;
			return show({
				kind: "plan",
				ask,
				app: { id: container, pack, name },
				typed,
			});
		}
		const job = await or(croft.approve(plan.id, "", typed));
		if (job instanceof No) return fail(job);
		follow(job);
	};

	const signIn = async () => {
		stop();
		const mine = turn.current;
		// Only a click may open a tab, so this comes before the first question to Croft.
		const tab = window.open("", "_blank");
		if (tab) tab.opener = null;
		setNo(undefined);
		setPage("");
		setState("opening");
		const visit = await or(croft.openOwner());
		if (mine !== turn.current || visit instanceof No || !visit.page) {
			tab?.close();
			if (mine !== turn.current) return;
			return visit instanceof No ? fail(visit) : setState(visit.state);
		}
		if (tab) tab.location.replace(visit.page);
		else setPage(visit.page);
		setState("waiting");
		const look = async () => {
			const now = await or(croft.askOwner(visit.visit));
			if (mine !== turn.current) return;
			if (now instanceof No && now.why !== "gone") return fail(now);
			const at = now instanceof No ? "waiting" : now.state;
			if (at === "done") return goOn({ visit: visit.visit });
			setState(at);
			if (at === "waiting" || at === "offline")
				timer.current = window.setTimeout(look, between);
		};
		timer.current = window.setTimeout(look, between);
	};
	const cancel = () => {
		stop();
		setPage("");
		setState("idle");
	};
	return { state, no, page, signIn, goOn, cancel };
}

const lines: Partial<Record<State, (name: string) => string>> = {
	waiting: (name) => `Finish signing in to ${name} in the other tab.`,
	"going on": () => "Signed in. Croft goes on now.",
	late: () => "That took too long. Try again, or paste a code.",
	refused: (name) => `${name} said no. Try again, or paste a code.`,
	offline: (name) => `Croft can't reach ${name}. Try again, or paste a code.`,
	paste: (name) => `${name} gave Croft no code. Paste one instead.`,
	other: (name) =>
		`This ${name} belongs to another account, so Croft left it alone.`,
};

const busy: State[] = ["opening", "waiting", "going on"];
/** After these, a code is the way that still works. */
const failed: State[] = ["late", "refused", "offline", "paste"];

/** A code that the person copies at the maker. It does the same as the button. */
function Paste({
	code,
	focus,
	late,
	disabled,
	goOn,
}: {
	code: Owner["code"];
	/** Brings the person here, each time that it turns true. */
	focus: boolean;
	/** The app didn't take the last one. */
	late: boolean;
	disabled: boolean;
	goOn: (typed: Record<string, string>) => void;
}) {
	const [text, setText] = useState("");
	const [error, setError] = useState(late ? code.late : "");
	const field = useRef<HTMLInputElement>(null);
	useEffect(() => {
		if (focus) field.current?.focus();
	}, [focus]);
	const submit = (e: FormEvent) => {
		e.preventDefault();
		const given = text.trim();
		if (new RegExp(code.pattern).test(given)) {
			setError("");
			return goOn({ [code.id]: given });
		}
		setError(code.wrong);
		field.current?.focus();
	};
	return (
		<form
			onSubmit={submit}
			className="flex flex-wrap items-start gap-x-2 gap-y-3 border-line border-t p-4"
		>
			<Field
				ref={field}
				className="min-w-0 flex-1 basis-56"
				label={code.name}
				note={code.note}
				error={error || undefined}
				aria-invalid={error ? true : undefined}
				name={code.id}
				type="password"
				autoComplete="one-time-code"
				value={text}
				onChange={(e) => setText(e.target.value)}
			/>
			<div className="flex gap-2 sm:pt-6">
				<Button type="submit" disabled={disabled || !text.trim()}>
					Connect
				</Button>
				<Button look="ghost" asChild>
					<a href={code.link} target="_blank" rel="noreferrer">
						Get a code
						<ArrowUpRight />
					</a>
				</Button>
			</div>
		</form>
	);
}

/** The one thing that a new app needs from the person, and what Croft does after it. */
export function SignInCard({
	owner,
	job,
	foot,
	children,
}: {
	owner: Owner;
	/** The last try, or the setup that waits for this. */
	job?: Job;
	/** What stands below all of it, such as a way to do this later. */
	foot?: ReactNode;
	children?: ReactNode;
}) {
	const { pack, name, signed, code, parts } = owner;
	const { state, no, page, signIn, goOn, cancel } = useSignIn(owner);
	const blocked = page !== "" && state === "waiting";
	const line =
		no?.message ??
		(blocked
			? "Your browser blocked the tab. Open it here, or paste a code."
			: lines[state]?.(name));
	const said = job?.more ?? [];
	const late = said.includes(code.late);
	const broke = job && wentWrong(job) ? job : undefined;
	return (
		<>
			<Card>
				<div className="flex flex-wrap items-center gap-x-3.5 gap-y-3 p-4">
					<Logo app={{ pack, name }} className="size-10" />
					<div className="min-w-0 flex-1">
						<h2 className="font-medium">{name}</h2>
						<p className="text-soft">
							{signed ? "It's yours already" : owner.say}
						</p>
					</div>
					<div className="max-sm:w-full max-sm:pl-13.5">
						{busy.includes(state) ? (
							<Button onClick={cancel} disabled={state !== "waiting"}>
								{state === "waiting" ? (
									"Cancel"
								) : (
									<>
										<LoaderCircle className="animate-spin" />
										One moment
									</>
								)}
							</Button>
						) : (
							<Button
								look="primary"
								onClick={() => (signed ? goOn({}) : signIn())}
							>
								{signed ? "Go on" : owner.button}
							</Button>
						)}
					</div>
				</div>
				<div role="status">
					{line && (
						<p
							className={cn(
								"flex items-center gap-2 break-words border-line border-t px-4 py-3",
								no || blocked || !busy.includes(state)
									? "text-warn"
									: "text-soft",
							)}
						>
							{state === "waiting" && !blocked && (
								<LoaderCircle
									aria-hidden
									className="size-4 shrink-0 animate-spin text-accent"
								/>
							)}
							{line}
						</p>
					)}
				</div>
				{blocked && (
					<div className="px-4 pb-4">
						<Button look="primary" asChild>
							<a href={page} target="_blank" rel="noreferrer">
								{`Open ${name}'s page`}
								<ArrowUpRight />
							</a>
						</Button>
					</div>
				)}
				{!signed && (
					<Paste
						code={code}
						late={late}
						focus={late || blocked || !!no || failed.includes(state)}
						disabled={state === "opening" || state === "going on"}
						goOn={goOn}
					/>
				)}
				<ol className="flex flex-col gap-2.5 border-line border-t p-4 text-soft">
					{parts.map((part, i) => (
						<li key={part} className="flex items-center gap-3">
							<span className="grid size-6 shrink-0 place-items-center rounded-full bg-raised font-medium text-xs tabular-nums">
								{i + 1}
							</span>
							{part}
						</li>
					))}
				</ol>
			</Card>
			<Left lines={said.filter((text) => text !== code.late)} />
			{children}
			{(broke || foot) && (
				<div className="mt-1 flex flex-wrap items-center justify-end gap-2">
					{broke && (
						<HandOffButton
							size="lg"
							className="mr-auto"
							issue={{ job: broke.plan }}
						/>
					)}
					{foot}
				</div>
			)}
		</>
	);
}

/** A setup that only waits for the sign-in didn't fail. */
const wentWrong = (job: Job) =>
	!job.running &&
	!job.worked &&
	(job.kind === "owner" || job.steps.some((step) => step.state === "failed"));

/** On Home and on the app's own page, until the person has signed in. */
export function OwnerRow({ container }: { container?: string }) {
	const owner = useOwner();
	const { job } = useStore();
	if (!owner || (container && container !== owner.container)) return null;
	if (job?.running && job.kind === "owner") return null;
	const { pack, name } = owner;
	return (
		<Card className="flex flex-wrap items-center gap-x-3.5 gap-y-3 px-4 py-3">
			<Logo app={{ pack, name }} />
			<div className="min-w-0 flex-1">
				<p className="font-medium">{`Finish setting up ${name}`}</p>
				<p className="text-soft text-sm">
					{owner.signed ? "A few steps are left" : "Sign in once"}
				</p>
			</div>
			<Button look="primary" asChild>
				<a href={linkTo("/sign-in")}>{owner.signed ? "Go on" : owner.button}</a>
			</Button>
		</Card>
	);
}
