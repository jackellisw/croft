import {
	ArrowLeft,
	ArrowRight,
	Check,
	ChevronRight,
	HardDrive,
	X,
} from "lucide-react";
import {
	type ComponentType,
	type ReactNode,
	useCallback,
	useEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import { forgotten } from "@/another";
import { useApproval } from "@/components/approve";
import { HandOffButton } from "@/components/hand-off";
import { LogoRow } from "@/components/logo";
import { Mark } from "@/components/mark";
import { SignInCard, useOwner } from "@/components/owner";
import { Left, Progress } from "@/components/plan-dialog";
import { headOf, Ready, useReady } from "@/components/ready";
import { Trail } from "@/components/track";
import { Loading, Trouble } from "@/components/trouble";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { usePlan } from "@/lib/plan";
import { go, linkTo } from "@/lib/router";
import { useStore, useWorld } from "@/lib/store";
import { cn } from "@/lib/utils";
import {
	askFor,
	type Choices,
	type Draft,
	empty,
	extras,
	finds,
	has,
	hasPace,
	listed,
	picked,
	pickedAll,
	qualityOf,
	rowOf,
	sourced,
	stackOf,
	wants,
	wayOf,
} from "@/setup";
import { headAndRest } from "@/words";
import { croft, type Job, No, or, ours } from "@/work";
import { Accounts, hasAccounts, missing } from "./accounts";
import { stopAtForm } from "./another";
import { Finish } from "./finish";
import type { StepProps } from "./pick";
import { Review } from "./review";
import {
	Books,
	Extras,
	Library,
	Music,
	Quality,
	Server,
	Source,
	Torrents,
	Usenet,
	Watch,
} from "./steps";

type Step = {
	id: string;
	name: string;
	title: string | ((found: Choices, draft: Draft) => string);
	line: string | ((found: Choices, draft: Draft) => string);
	/** Without it, everybody sees the step. Until Croft has answered, there is nothing found. */
	when?: (draft: Draft, found?: Choices) => boolean;
	/** ready says whether the person can go on. Without it, they always can. */
	ready?: (draft: Draft, found: Choices) => boolean;
	Body?: ComponentType<StepProps>;
};

const all: Step[] = [
	{
		id: "library",
		name: "Library",
		title: "What do you want in it?",
		line: "Pick one or more. You can add the rest later.",
		ready: (draft) => draft.kinds.length > 0,
		Body: Library,
	},
	{
		id: "watch",
		name: "Watch",
		title: "How do you want to watch?",
		line: "This app plays your films on every screen.",
		when: (draft) => wants(draft, "films"),
		Body: Watch,
	},
	{
		id: "music",
		name: "Music",
		title: "How do you want to listen?",
		line: ({ apps }) =>
			`${picked(apps, empty, "music-manager")?.name} finds the music. This app plays it.`,
		when: (draft) => wants(draft, "music"),
		Body: Music,
	},
	{
		id: "books",
		name: "Books",
		title: "How do you want to read or listen?",
		line: "Pick one or more.",
		when: (draft) => wants(draft, "books"),
		ready: (draft, found) =>
			pickedAll(found.apps, draft, "book-server").length > 0,
		Body: Books,
	},
	{
		id: "source",
		name: "Source",
		title: "Where does it all come from?",
		line: "Pick one now. You can add the other later.",
		when: finds,
		ready: sourced,
		Body: Source,
	},
	{
		id: "torrents",
		name: "Torrents",
		title: "Which app handles torrents?",
		line: "You can change this later.",
		when: (draft) => has(draft, "torrents"),
		Body: Torrents,
	},
	{
		id: "usenet",
		name: "Usenet",
		title: "What do you use for usenet?",
		line: "Croft knows the addresses. You add your logins in a moment.",
		when: (draft, found) => !!found && listed(found, draft).length > 0,
		Body: Usenet,
	},
	{
		id: "extras",
		name: "Extras",
		title: "Anything extra?",
		line: "You can add or remove these later.",
		when: (draft, found) =>
			!found || !sourced(draft) || extras(found.apps, draft).length > 0,
		Body: Extras,
	},
	{
		id: "quality",
		name: "Quality",
		title: "How good should it look?",
		line: "You can still pick another for each film or show.",
		when: (draft, found) => !found || !!qualityOf(found, draft),
		Body: Quality,
	},
	{
		id: "accounts",
		name: "Accounts",
		title: "Add your accounts",
		line: "Skip any of them. You can add them later.",
		when: (draft, found) =>
			!found || !sourced(draft) || hasAccounts(found, draft),
		ready: (draft, found) => !missing(found, draft).blocked,
		Body: Accounts,
	},
	{
		id: "server",
		name: "Server",
		title: (found, draft) =>
			hasPace(found, draft)
				? "How should it use this server?"
				: "Where should it live?",
		line: (found, draft) =>
			hasPace(found, draft) && found.fits
				? "Croft looked at it and picked what fits."
				: "Pick the disk with the most space.",
		ready: (draft, found) => /^\/./.test(draft.folder ?? found.folder),
		Body: Server,
	},
	// Reviewing has the words for this one.
	{ id: "review", name: "Review", title: "", line: "" },
];

/** stepsFor leaves out what these choices don't need. */
const stepsFor = (draft: Draft, found?: Choices) =>
	all.filter((s) => !s.when || s.when(draft, found));

const to = (id = "library") => go(`/setup/${id}`);

/** Setup puts a new stack together, and then follows Croft as it builds it. */
export function Setup({ at }: { at?: string }) {
	const { job, draft, setDraft } = useStore();
	const [found, setFound] = useState<Choices | No>();
	const [following, setFollowing] = useState(false);
	const look = useCallback(async () => {
		setFound(undefined);
		setFound(await or(croft.setup()));
	}, []);
	useEffect(() => {
		look();
	}, [look]);

	// Signing in at the end is still part of the setup.
	const building =
		job?.kind === "setup" || job?.kind === "owner" ? job : undefined;
	// Someone who opens the page again wants to see how it went, not start over.
	const shown =
		building &&
		(building.running ||
			following ||
			((building.worked || building.unfinished) && !sourced(draft)));
	const forgets =
		shown && !!(building.worked || building.waiting || building.unfinished);
	useEffect(() => {
		// The apps have what the person typed now, so the page forgets it.
		if (forgets) setDraft(forgotten);
	}, [forgets, setDraft]);

	const choices = found instanceof No ? undefined : found;
	if (shown)
		return (
			<Building
				job={building}
				found={choices}
				draft={draft}
				onAgain={() => {
					setFollowing(false);
					to("review");
				}}
			/>
		);
	if (!found || !choices || choices.why)
		return (
			<Frame steps={stepsFor(draft)} step={0}>
				<div className="lg:col-span-2">
					{!found ? (
						<Loading>Getting ready</Loading>
					) : (
						<Trouble
							title="Croft can't build a new server here"
							no={found instanceof No ? found : new No(found.why)}
							onAgain={look}
						/>
					)}
				</div>
			</Frame>
		);
	return (
		<Choosing at={at} found={choices} onApproved={() => setFollowing(true)} />
	);
}

function Choosing({
	at,
	found,
	onApproved,
}: {
	at?: string;
	found: Choices;
	onApproved: () => void;
}) {
	const { draft, setDraft } = useStore();
	const steps = stepsFor(draft, found);
	const wanted = Math.max(
		steps.findIndex((s) => s.id === at),
		0,
	);
	// After a reload the choices are gone, and the later steps have nothing to show.
	const lost =
		!sourced(draft) && wanted > steps.findIndex((s) => s.id === "source");
	const step = lost ? 0 : wanted;
	const {
		id,
		title,
		line,
		ready,
		Body: Content,
	} = steps[step] ?? (all[0] as Step);
	const frame = { steps, step, found, draft };
	if (!Content) return <Reviewing {...frame} onApproved={onApproved} />;
	const { skipped, blocked, must } = missing(found, draft);
	const skips = id === "accounts" && skipped > 0 && !blocked;
	const change: StepProps["change"] = (next) =>
		setDraft((old) => ({ ...old, ...next }));
	const goOn = () => {
		if (id === "usenet" && stopAtForm({ found, draft, change })) return;
		to(steps[step + 1]?.id);
	};
	return (
		<Frame
			steps={steps}
			step={step}
			back={(i) => to(steps[i]?.id)}
			foot={
				<Foot {...frame}>
					<Button
						look="primary"
						size="lg"
						className="ml-auto"
						disabled={!!ready && !ready(draft, found)}
						onClick={goOn}
					>
						{skips ? "Skip the rest" : "Continue"}
						<ArrowRight />
					</Button>
				</Foot>
			}
		>
			<Body
				key={id}
				focus={step > 0}
				title={typeof title === "string" ? title : title(found, draft)}
				line={
					(id === "accounts" && must) ||
					(typeof line === "string" ? line : line(found, draft))
				}
			>
				<Content found={found} draft={draft} change={change} />
			</Body>
			<Beside found={found} draft={draft} />
		</Frame>
	);
}

/** useOurs tells Croft that this is about a new stack, if the person hasn't chosen one yet. Without
    a choice, Croft has nothing to look after. It returns true, or why it can't. */
function useOurs(): No | boolean {
	const { scope, choose } = useStore();
	const [no, setNo] = useState<No>();
	const asked = useRef(false);
	const open = !!scope && !(scope instanceof No) && !scope.chosen;
	useEffect(() => {
		if (!open || asked.current) return;
		asked.current = true;
		choose(ours).catch(setNo);
	}, [open, choose]);
	return no ?? (scope !== undefined && !open);
}

type Walk = { steps: Step[]; step: number; found: Choices; draft: Draft };

function Reviewing({ onApproved, ...walk }: Walk & { onApproved: () => void }) {
	const { steps, step, found, draft } = walk;
	const chosen = useOurs();
	const ask = useMemo(
		() => (chosen === true ? askFor(found, draft) : undefined),
		[chosen, found, draft],
	);
	const { plan: made, again } = usePlan(ask);
	const plan = chosen instanceof No ? chosen : made;
	const approval = useApproval(
		plan instanceof No ? undefined : plan,
		onApproved,
	);
	return (
		<Frame
			steps={steps}
			step={step}
			back={(i) => to(steps[i]?.id)}
			foot={
				<Foot {...walk}>
					<Button
						look="primary"
						size="lg"
						type="submit"
						form="approve"
						className="ml-auto"
						disabled={!approval.ready}
					>
						Set up my server
					</Button>
				</Foot>
			}
		>
			<Body
				focus
				title="Ready to set up"
				line="Nothing has changed on your server yet."
			>
				<form
					id="approve"
					className="flex flex-col gap-3"
					onSubmit={approval.submit}
				>
					<Review
						found={found}
						draft={draft}
						edit={to}
						plan={plan}
						again={() => again(false)}
						approval={approval}
					/>
				</form>
			</Body>
			<Beside found={found} draft={draft} />
		</Frame>
	);
}

function Building({
	job,
	found,
	draft,
	onAgain,
}: {
	job: Job;
	found?: Choices;
	draft: Draft;
	onAgain: () => void;
}) {
	const { lost } = useStore();
	const owner = useOwner();
	const rows = useReady(job.finish);
	const [said, rest] = headAndRest(job.say);
	const steps = stepsFor(draft, found);
	const frame = { steps, step: steps.length - 1, done: true };
	const beside = found && sourced(draft) && (
		<Beside found={found} draft={draft} checked={job.worked} />
	);
	const stopped = job.waiting || job.unfinished;
	if (stopped && owner)
		return (
			<Frame {...frame}>
				<Body
					key="sign-in"
					// After a code that was too old, the field for a new one has it.
					focus={!job.more.includes(owner.code.late)}
					title="Your apps are running"
					line={
						owner.signed
							? "A few steps are left."
							: `Sign in to ${owner.name}, and Croft connects the rest.`
					}
				>
					<SignInCard
						owner={owner}
						job={job}
						foot={
							<Button look="ghost" size="lg" onClick={() => go("/")}>
								Do this later
							</Button>
						}
					>
						{job.waiting && (
							<Card className="p-5">
								<Progress job={job} lost={lost} />
							</Card>
						)}
					</SignInCard>
				</Body>
				{beside}
			</Frame>
		);
	if (stopped && owner !== null)
		return (
			<Frame {...frame}>
				<Loading>Looking at your apps</Loading>
			</Frame>
		);
	if (stopped)
		return (
			<Frame {...frame}>
				<Body
					key="later"
					focus
					title={job.waiting ? "Your apps are running" : said}
					line={
						job.waiting
							? "Croft does the rest by itself. You can close this page."
							: rest
					}
				>
					<Card className="p-5">
						<Progress job={job} lost={lost} />
					</Card>
					<Finish job={job} found={found} />
				</Body>
				{beside}
			</Frame>
		);
	if (job.running)
		return (
			<Frame {...frame}>
				<Body
					key="run"
					focus
					title={
						job.kind === "owner"
							? "Connecting your apps"
							: "Setting up your server"
					}
					line="This takes a few minutes. You can close this page."
				>
					<Card className="p-5">
						<Progress job={job} lost={lost} />
					</Card>
				</Body>
				{beside}
			</Frame>
		);
	if (job.worked)
		return (
			<Frame {...frame}>
				<Body key="done" focus {...headOf(rows, job, rest)}>
					<Finish job={job} found={found}>
						<Ready rows={rows} quiet={job.finish.length > 0} />
					</Finish>
				</Body>
				{beside}
			</Frame>
		);
	return (
		<Frame {...frame}>
			<Body key="failed" focus title={said} line={rest}>
				<Card className="p-5">
					<Progress job={job} lost="" />
					<Left lines={job.more} />
				</Card>
				<div className="mt-3 flex flex-wrap gap-2">
					{sourced(draft) && (
						<Button look="primary" size="lg" onClick={onAgain}>
							Try again
						</Button>
					)}
					<HandOffButton size="lg" issue={{ job: job.plan }} />
					<Button size="lg" onClick={() => go("/")}>
						Go to Home
					</Button>
				</div>
			</Body>
			{beside}
		</Frame>
	);
}

function Frame({
	steps,
	step,
	back,
	done,
	foot,
	children,
}: {
	steps: Step[];
	step: number;
	back?: (step: number) => void;
	done?: boolean;
	foot?: ReactNode;
	children: ReactNode;
}) {
	return (
		<div className="flex min-h-dvh flex-col">
			<header className="sticky top-0 z-30 border-line border-b bg-canvas/90 pb-3 backdrop-blur-md max-md:pb-0">
				<div className="flex h-14 items-center gap-2.5 px-4 md:px-6">
					<Mark className="size-6" />
					<span className="font-semibold">Set up a new server</span>
					{!done && (
						<Button look="ghost" size="sm" className="ml-auto" asChild>
							<a href={linkTo("/")}>
								<X />
								Close
							</a>
						</Button>
					)}
				</div>
				<Stages steps={steps} step={step} back={back} done={done} />
			</header>
			<main className="mx-auto grid w-full max-w-5xl flex-1 content-start gap-x-12 gap-y-6 px-4 py-8 md:px-8 md:py-12 lg:grid-cols-[minmax(0,1fr)_21rem]">
				{children}
			</main>
			{foot}
		</div>
	);
}

/** Body is one step. Every new one starts at its heading. */
function Body({
	title,
	line,
	focus,
	children,
}: {
	title?: string;
	line?: string;
	focus?: boolean;
	children: ReactNode;
}) {
	const heading = useRef<HTMLHeadingElement>(null);
	useEffect(() => {
		if (focus) heading.current?.focus({ preventScroll: true });
		scrollTo(0, 0);
	}, [focus]);
	return (
		<div className="flex min-w-0 animate-fade-in flex-col gap-3">
			<div className="mb-4">
				<h1
					ref={heading}
					tabIndex={-1}
					className="break-words font-semibold text-2xl tracking-tight outline-none"
				>
					{title}
				</h1>
				{line && <p className="mt-1 break-words text-lg text-soft">{line}</p>}
			</div>
			{children}
		</div>
	);
}

function Stages({
	steps,
	step,
	back,
	done,
}: {
	steps: Step[];
	step: number;
	back?: (step: number) => void;
	done?: boolean;
}) {
	return (
		<ol className="mx-auto grid w-full max-w-5xl auto-cols-fr grid-flow-col gap-1.5 px-4 md:gap-2 md:px-8">
			{steps.map(({ name }, i) => {
				const isDone = done || i < step;
				return (
					<li
						key={name}
						aria-current={i === step && !done ? "step" : undefined}
					>
						<button
							type="button"
							disabled={!isDone || !back}
							onClick={() => back?.(i)}
							className={cn(
								"group flex w-full flex-col text-left max-md:h-11",
								// On a phone the name is wider than its line, and must not leave the page.
								i > steps.length / 2 && "max-md:items-end",
							)}
						>
							<span
								className={cn(
									"block h-1 w-full rounded-full transition-colors duration-300",
									isDone || i === step ? "bg-accent" : "bg-raised",
								)}
							/>
							<span
								className={cn(
									"mt-2 flex items-center gap-1 font-medium text-xs transition-colors",
									i === step && !done
										? "text-ink"
										: "text-faint group-enabled:hover:text-ink",
									i !== step && "max-md:sr-only",
								)}
							>
								{name}
								{isDone && <Check aria-label="done" className="size-3.5" />}
							</span>
						</button>
					</li>
				);
			})}
		</ol>
	);
}

type SummaryProps = { found: Choices; draft: Draft; checked?: boolean };

/** The chosen apps. Once Croft has checked them, each stop has the status that Home shows. */
function Summary({ found, draft, checked }: SummaryProps) {
	const { apps } = useWorld();
	const count = stackOf(found, draft).length;
	const stops = wayOf(found, draft, (pack) =>
		checked ? apps.find((a) => a.pack === pack)?.health : undefined,
	);
	return (
		<Card className="p-5">
			<div className="mb-5 flex items-baseline justify-between">
				<h2 className="font-semibold">Your setup</h2>
				<span className="text-faint text-sm">{count} apps</span>
			</div>
			<Trail stops={stops} />
			<p className="mt-5 flex items-center gap-2 border-line border-t pt-4 text-soft text-sm">
				<HardDrive aria-hidden className="size-4 shrink-0 text-faint" />
				<span className="min-w-0 break-all">
					{draft.folder ?? found.folder}
				</span>
			</p>
		</Card>
	);
}

const Beside = (props: SummaryProps) => (
	<aside aria-label="Your setup" className="max-lg:hidden">
		<div className="sticky top-32">
			<Summary {...props} />
		</div>
	</aside>
);

function Foot({
	steps,
	step,
	found,
	draft,
	children,
}: Walk & { children: ReactNode }) {
	return (
		<footer className="sticky bottom-0 border-line border-t bg-canvas/95 pb-[env(safe-area-inset-bottom)] backdrop-blur-md">
			<details className="group border-line border-b lg:hidden">
				<summary className="flex h-12 cursor-pointer list-none items-center gap-2 px-4 font-medium text-sm md:px-8 [&::-webkit-details-marker]:hidden">
					Your setup
					<LogoRow apps={rowOf(found, draft).slice(0, 6)} className="ml-auto" />
					<ChevronRight
						aria-hidden
						className="size-4 text-faint transition-transform group-open:rotate-90"
					/>
				</summary>
				<div className="max-h-[50dvh] overflow-y-auto px-4 pb-4 md:px-8">
					<Summary found={found} draft={draft} />
				</div>
			</details>
			<div className="mx-auto flex max-w-5xl items-center gap-2 px-4 py-3 md:px-8">
				{step > 0 && (
					<Button
						look="ghost"
						size="lg"
						className="-ml-3"
						onClick={() => to(steps[step - 1]?.id)}
					>
						<ArrowLeft />
						Back
					</Button>
				)}
				{children}
			</div>
		</footer>
	);
}
