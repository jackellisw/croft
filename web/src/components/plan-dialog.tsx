import {
	CircleCheck,
	CircleX,
	Clapperboard,
	Clock,
	Eye,
	Film,
	FolderOpen,
	Inbox,
	Info,
	LoaderCircle,
	Search,
	Terminal,
	TimerReset,
	Tv,
	Undo2,
} from "lucide-react";
import { type ReactNode, useMemo, useState } from "react";
import { usePlan } from "@/lib/plan";
import { go } from "@/lib/router";
import {
	type AppRef,
	useAnswer,
	useApp,
	useNames,
	usePage,
	useStore,
	useWorld,
} from "@/lib/store";
import { partsOf } from "@/setup";
import { headAndRest, list } from "@/words";
import {
	type Ask,
	gather,
	type Job,
	type Kind,
	No,
	type Plan as Planned,
	type Step,
} from "@/work";
import { ApprovalField, useApproval } from "./approve";
import { PickRow } from "./choice";
import { HandOffButton } from "./hand-off";
import { Logo } from "./logo";
import { Bar, doneOf, Steps } from "./steps";
import { Button } from "./ui/button";
import { PickMark, Switch } from "./ui/controls";
import { Overlay } from "./ui/overlay";

export const undo: Ask = { kind: "undo", of: "", reads: false };

const buttons: Record<Kind, string> = {
	fix: "Fix it",
	update: "Update",
	restart: "Restart",
	remove: "Remove",
	undo: "Undo",
	setup: "Set up",
	pace: "Switch",
	connections: "Use them",
	search: "Search",
	move: "Move",
	"move-back": "Go back",
	try: "Try it",
	"try-main": "Switch",
	"try-back": "Switch back",
	"try-stop": "Stop trying",
	owner: "Go on",
	open: "Open them",
};

const isTrial = (kind: Kind) => kind.startsWith("try");

export const linesFor = (kind: Kind, steps: Step[]) =>
	kind === "setup" ? partsOf(steps) : gather(steps, (step) => step.part);

/** PlanDialog shows everything that Croft would do, then how far it is, then how it went. */
export function PlanDialog() {
	const { open } = useStore();
	const wanted =
		open?.kind === "plan" || open?.kind === "job" ? open : undefined;
	const [last, setLast] = useState<{
		wanted: NonNullable<typeof wanted>;
		turn: number;
	}>();
	if (wanted && wanted !== last?.wanted)
		setLast({ wanted, turn: (last?.turn ?? 0) + 1 });
	// The last plan stays while the dialog fades out. Every plan starts from the beginning.
	return (
		last && (
			<Plan
				key={last.turn}
				ask={last.wanted.kind === "plan" ? last.wanted.ask : undefined}
				app={last.wanted.kind === "plan" ? last.wanted.app : undefined}
				typed={last.wanted.kind === "plan" ? last.wanted.typed : undefined}
				open={!!wanted}
			/>
		)
	);
}

function Plan({
	ask,
	app,
	typed,
	open,
}: {
	ask?: Ask;
	app?: AppRef;
	typed?: Record<string, string>;
	open: boolean;
}) {
	const { show } = useStore();
	const [approved, setApproved] = useState(!ask);
	const onClose = () => show(null);
	return ask && !approved ? (
		<Asking
			ask={ask}
			app={app}
			typed={typed}
			open={open}
			onClose={onClose}
			onApproved={() => {
				setApproved(true);
				if (ask.typed) show({ kind: "job" }); // The page forgets the login with the question.
			}}
		/>
	) : (
		<Running app={app} open={open} onClose={onClose} />
	);
}

function Fact({
	icon,
	title,
	children,
}: {
	icon: ReactNode;
	title: string;
	children: ReactNode;
}) {
	return (
		<div className="flex gap-3 px-3.5 py-3 [&>svg]:mt-0.5 [&>svg]:size-4 [&>svg]:shrink-0 [&>svg]:text-faint">
			{icon}
			<dt className="w-28 shrink-0 text-soft">{title}</dt>
			<dd className="min-w-0 flex-1 break-words">{children}</dd>
		</div>
	);
}

/** Whether an app that downloads finishes first. */
function Leaving({
	now,
	onPick,
}: {
	now: boolean;
	onPick: (now: boolean) => void;
}) {
	return (
		<fieldset className="mb-5">
			<legend className="sr-only">When</legend>
			<div className="overflow-hidden rounded-card border border-line">
				<PickRow
					group="when"
					on={!now}
					onPick={() => onPick(false)}
					title="Let it finish first"
					line="Nothing new goes to it. Remove it later."
				/>
				<PickRow
					group="when"
					on={now}
					onPick={() => onPick(true)}
					title="Remove it now"
					line="What isn't finished won't reach your library"
				/>
			</div>
		</fieldset>
	);
}

/** How a plan can be taken back. For an app that goes, a few words do, and the rest comes with the commands. */
function undoOf(plan: Planned, commands: boolean) {
	if (commands) return plan.undo;
	if (plan.kind === "move") return "Croft starts the old one again";
	if (plan.kind === "move-back") return "You can move again";
	if (plan.kind === "open")
		return "Only the server opens them again. The login stays.";
	if (plan.kind !== "remove") return plan.undo;
	return plan.finishes
		? "Croft sends it new downloads again"
		: "Croft puts it back with the same settings";
}

/** Whether the settings of an app go for good. */
const wipes = (plan: Planned) =>
	plan.steps.some((s) => s.effect === "Can't be undone");

function lineOf(plan: Planned) {
	if (plan.kind === "try") return "Nobody notices until you tell them.";
	if (plan.kind === "open") return "Every one asks for a login first.";
	if (plan.kind === "try-stop")
		return "Your films and your other server stay as they are.";
	return plan.why;
}

/** Both media servers of a trial, or the ones that would be in it. */
function useServers(plan: Planned) {
	const found = useAnswer("try");
	const known = found instanceof No ? undefined : found;
	const to =
		known?.with ?? known?.choices.find((c) => c.pack === plan.of) ?? undefined;
	return {
		of: known?.of?.name ?? "The first one",
		to: to?.name ?? "The new one",
		requests: known?.requests,
	};
}

/** What somebody should know before they start, end or switch a trial. */
function TrialFacts({ plan }: { plan: Planned }) {
	const { of, to, requests } = useServers(plan);
	switch (plan.kind) {
		case "try":
			return (
				<>
					<Fact icon={<Clapperboard />} title="Your provider">
						A little is read from each streamed film
					</Fact>
					{plan.why && (
						<Fact icon={<Info />} title="Good to know">
							{plan.why}
						</Fact>
					)}
				</>
			);
		case "try-main":
			return (
				<>
					{requests && (
						<Fact icon={<Inbox />} title="Requests">
							{`Stay with ${of}, because ${requests} can't move yet`}
						</Fact>
					)}
					<Fact icon={<Tv />} title="Your TVs">
						{`Open ${to} there from now on`}
					</Fact>
					<TestedFilm />
				</>
			);
		case "try-back":
			return (
				<>
					<Fact icon={<Eye />} title="Watch history">
						{`What you watch in ${to} isn't copied back any more`}
					</Fact>
					<TestedFilm />
				</>
			);
		default:
			return (
				<Fact icon={<Eye />} title="Watch history">
					{wipes(plan)
						? `What you saw in ${to} is deleted with it`
						: `What you saw in ${to} stays in its settings`}
				</Fact>
			);
	}
}

const TestedFilm = () => (
	<Fact icon={<Film />} title="Test a film">
		Reads about 1 MB, which a paid provider counts
	</Fact>
);

function TrialUndo({ plan }: { plan: Planned }) {
	const { of, to } = useServers(plan);
	if (plan.kind === "try") return `Stop trying. ${of} stays as it is.`;
	if (plan.kind === "try-main") return "Switch back, any time";
	if (plan.kind === "try-back") return `Make ${to} your main one again`;
	return wipes(plan)
		? `Set up ${to} again from the start`
		: "Try it again later";
}

/** Whether the settings of the app go too. Nothing brings those back. */
function Wipe({
	name,
	on,
	onChange,
}: {
	name: string;
	on: boolean;
	onChange: (on: boolean) => void;
}) {
	return (
		<label className="mb-5 flex cursor-pointer items-center gap-3 rounded-card border border-line px-3.5 py-3 text-sm has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-accent">
			<input
				type="checkbox"
				checked={on}
				onChange={() => onChange(!on)}
				className="sr-only"
			/>
			<span className="min-w-0 flex-1">
				<span className="block font-medium">{`Delete ${name}'s settings too`}</span>
				<span className="text-soft">Can't be undone</span>
			</span>
			<PickMark on={on} square />
		</label>
	);
}

type Props = { app?: AppRef; open: boolean; onClose: () => void };

function Asking({
	ask,
	app,
	typed,
	open,
	onClose,
	onApproved,
}: Props & {
	ask: Ask;
	typed?: Record<string, string>;
	onApproved: () => void;
}) {
	const nameOf = useApp();
	const named = useNames();
	const [now, setNow] = useState(!!ask.now);
	const [wipe, setWipe] = useState(false);
	const wanted = useMemo(() => {
		if (ask.kind === "remove") return { ...ask, now };
		return ask.kind === "try-stop" ? { ...ask, wipe } : ask;
	}, [ask, now, wipe]);
	const { plan: made, look, again } = usePlan(wanted);
	const [commands, setCommands] = useState(false);
	const plan = made instanceof No ? undefined : made;
	const approval = useApproval(plan, onApproved, typed);
	const before = app && <Logo app={app} />;
	if (!made)
		return (
			<Overlay
				place="middle"
				open={open}
				onClose={onClose}
				title="Working out the steps"
				line="Nothing has changed yet."
				before={before}
			>
				<LoaderCircle
					aria-hidden
					className="mx-auto my-6 size-6 animate-spin text-accent"
				/>
			</Overlay>
		);
	if (made instanceof No)
		return (
			<Overlay
				place="middle"
				open={open}
				onClose={onClose}
				title="Croft can't do this"
				line="Nothing has changed."
				before={before}
				footer={
					<Button look="primary" onClick={onClose} className="ml-auto">
						Close
					</Button>
				}
			>
				<p className="break-words">{made.message}</p>
			</Overlay>
		);
	// The person picked the other way, and its plan isn't here yet.
	const changing =
		(made.can_finish && made.finishes === now) ||
		(made.kind === "try-stop" && wipes(made) !== wipe);
	return (
		<Overlay
			place="middle"
			open={open}
			onClose={onClose}
			title={
				made.kind === "remove" && app
					? `Remove ${app.name}`
					: named(made.title.replace(/\.$/, ""))
			}
			line={lineOf(made)}
			before={before}
			footer={
				<>
					<Button
						look="ghost"
						onClick={() => setCommands(!commands)}
						aria-expanded={commands}
					>
						<Terminal />
						{commands ? "Hide commands" : "Show commands"}
					</Button>
					<Button
						look="primary"
						type="submit"
						form="plan"
						disabled={!approval.ready || changing}
						className="ml-auto"
					>
						{made.finishes
							? "Stop new downloads"
							: made.kind === "try" && app
								? `Try ${app.name}`
								: buttons[made.kind]}
					</Button>
				</>
			}
		>
			{made.can_finish && <Leaving now={now} onPick={setNow} />}
			<Steps lines={linesFor(made.kind, made.steps)} commands={commands} />
			<form id="plan" onSubmit={approval.submit}>
				<dl className="my-5 divide-y divide-line rounded-card border border-line text-sm">
					{made.kind === "move" ? (
						<Fact icon={<Clock />} title="Stops">
							Everything, until the new ones run
						</Fact>
					) : made.kind === "move-back" ? (
						<Fact icon={<Clapperboard />} title="Since then">
							New films stay, but the old one has to find them
						</Fact>
					) : (
						<Fact icon={<TimerReset />} title="Stops briefly">
							{made.stops.length
								? list(made.stops.map((s) => nameOf(s).name))
								: "Nothing"}
						</Fact>
					)}
					{made.can_read && (
						<Fact icon={<Film />} title="Test a film">
							<span className="flex items-start justify-between gap-3">
								{made.reads
									? "Reads about 1 MB, which a paid provider counts"
									: "Croft won't know whether films play"}
								<Switch
									label="Test a film at the end"
									checked={made.reads}
									onChange={look}
								/>
							</span>
						</Fact>
					)}
					{made.kind === "remove" && (
						<Fact icon={<FolderOpen />} title="Its settings">
							Stay in your stack's folder
						</Fact>
					)}
					{isTrial(made.kind) && <TrialFacts plan={made} />}
					<Fact icon={<Undo2 />} title="To undo">
						{isTrial(made.kind) ? (
							<TrialUndo plan={made} />
						) : (
							undoOf(made, commands)
						)}
						{commands &&
							made.back.map((command) => (
								<code
									key={command}
									className="mt-1.5 block whitespace-pre-wrap break-all text-soft text-xs"
								>
									{command}
								</code>
							))}
					</Fact>
				</dl>
				{made.kind === "try-stop" && app && (
					<Wipe name={app.name} on={wipe} onChange={setWipe} />
				)}
				<ApprovalField
					plan={made}
					approval={approval}
					onAgain={() => again(made.reads)}
				/>
			</form>
		</Overlay>
	);
}

function Running({ app, open, onClose: close }: Props) {
	const { job, lost, show } = useStore();
	const { apps } = useWorld();
	const nameOf = useApp();
	const named = useNames();
	if (!job) return null;
	const { running, worked, waiting, unfinished } = job;
	const [said, rest] = headAndRest(job.say);
	// A problem's ID starts with its container.
	const [container] = job.of.split("/");
	const about = app ?? (container ? nameOf(container) : undefined);
	const onClose = () => {
		close();
		const gone = (worked || waiting || unfinished) && job.kind === "remove";
		// The page of an app that is gone has nothing to say.
		if (gone && !apps.some((a) => a.id === job.of)) go("/apps");
		if (worked && job.kind === "move") go("/move/done");
		if (worked && job.kind === "move-back") go("/move");
		if (job.kind === "try" && (worked || waiting || unfinished))
			go(`/try/${job.of}/on`);
		if (worked && job.kind === "try-main") go(`/try/${job.of}/main`);
		if (worked && job.kind === "try-back") go(`/try/${job.of}/on`);
		if (worked && job.kind === "try-stop") go("/apps");
	};
	return (
		<Overlay
			place="middle"
			open={open}
			onClose={onClose}
			title={running ? named(job.title.replace(/\.$/, "")) : said}
			line={
				running
					? "You can close this. Croft carries on."
					: rest || (worked ? "Croft checked it just now." : undefined)
			}
			before={
				running ? (
					about && <Logo app={about} />
				) : worked && job.kind === "search" ? (
					// The app only took the search. Nothing is found yet.
					<Search className="mt-1 size-8 shrink-0 text-soft" />
				) : worked ? (
					<CircleCheck className="mt-1 size-8 shrink-0 text-ok" />
				) : unfinished ? (
					<Clock className="mt-1 size-8 shrink-0 text-soft" />
				) : (
					<CircleX className="mt-1 size-8 shrink-0 text-bad" />
				)
			}
			footer={
				running ? undefined : (
					<>
						{job.can_undo && (
							<Button
								look="ghost"
								onClick={() => show({ kind: "plan", ask: undo, app: about })}
							>
								<Undo2 />
								Undo
							</Button>
						)}
						<div className="ml-auto flex gap-2">
							{!worked && <HandOffButton issue={{ job: job.plan }} />}
							<Button look="primary" onClick={onClose}>
								Done
							</Button>
						</div>
					</>
				)
			}
		>
			<Progress job={job} lost={lost} />
			<Left lines={[...job.finish, ...job.more]} />
		</Overlay>
	);
}

/** Progress follows a job. It is a live region, so a screen reader hears each step. */
export function Progress({ job, lost }: { job: Job; lost: string }) {
	const now = job.steps.find((s) => s.state === "now");
	return (
		<>
			<div className="mb-5">
				<Bar value={doneOf(job.steps)} label={job.title} />
				<p role="status" className="sr-only">
					{job.running && now?.say}
				</p>
				{job.running && lost && (
					<p className="mt-3 text-sm text-warn">
						{lost} This page keeps trying.
					</p>
				)}
			</div>
			<Steps lines={linesFor(job.kind, job.steps)} live />
		</>
	);
}

/** What else a person should know, or still has to do. */
export function Left({ lines }: { lines: string[] }) {
	const page = usePage();
	if (!lines.length) return null;
	// Croft writes these for somebody on the server. An address that works from here says more.
	const placed = (line: string) =>
		line.replace(
			/http:\/\/localhost:(\d+)/g,
			(at, port) => page(Number(port)) || at,
		);
	return (
		<ul className="mt-5 divide-y divide-line rounded-card border border-line text-sm">
			{lines.map((line) => (
				<li key={line} className="break-words px-3.5 py-3">
					{placed(line)}
				</li>
			))}
		</ul>
	);
}
