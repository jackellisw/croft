import {
	ArrowLeft,
	ArrowRight,
	Check,
	ChevronRight,
	HardDrive,
	X,
} from "lucide-react";
import {
	type ReactNode,
	useCallback,
	useEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import { useApproval } from "@/components/approve";
import { LogoRow } from "@/components/logo";
import { Mark } from "@/components/mark";
import { Left, Progress } from "@/components/plan-dialog";
import { Trail } from "@/components/track";
import { Loading, Trouble } from "@/components/trouble";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { usePlan } from "@/lib/plan";
import { go, linkTo } from "@/lib/router";
import { useStore, useWorld } from "@/lib/store";
import { cn } from "@/lib/utils";
import { askFor, type Choices, chosen, type Draft, wayOf } from "@/setup";
import { headAndRest } from "@/words";
import { croft, type Job, No, or, ours } from "@/work";
import { Accounts, missing } from "./accounts";
import { Finish } from "./finish";
import { Review } from "./review";
import { Extras, Place, Player, Sources, type StepProps } from "./steps";

const steps = [
	{
		id: "watch",
		name: "Watch",
		title: "How do you want to watch?",
		line: "This app plays your films on every screen.",
	},
	{
		id: "films",
		name: "Films",
		title: "Where do films come from?",
		line: "Pick one now. You can add the other later.",
	},
	{
		id: "extras",
		name: "Extras",
		title: "Anything extra?",
		line: "You can add or remove these later.",
	},
	{
		id: "accounts",
		name: "Accounts",
		title: "Add your accounts",
		line: "Skip any of them. You can add them later.",
	},
	{
		id: "storage",
		name: "Storage",
		title: "Where should it live?",
		line: "Pick the disk with the most space.",
	},
	{
		id: "review",
		name: "Review",
		title: "Ready to set up",
		line: "Nothing has changed on your server yet.",
	},
];

const last = steps.length - 1;
const to = (id = "watch") => go(`/setup/${id}`);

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

	const building = job?.kind === "setup" ? job : undefined;
	// Someone who opens the page again wants to see how it went, not start over.
	const shown =
		building &&
		(building.running || following || (building.worked && !draft.from));
	useEffect(() => {
		// The apps have what the person typed now, so the page forgets it.
		if (shown && building.worked)
			setDraft((old) => ({ ...old, typed: {}, answers: {} }));
	}, [shown, building, setDraft]);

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
			<Frame step={0}>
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
	const wanted = Math.max(
		steps.findIndex((s) => s.id === at),
		0,
	);
	// Without a source, the later steps have nothing to show. This is so after a reload.
	const step = draft.from ? wanted : Math.min(wanted, 1);
	const props: StepProps = {
		found,
		draft,
		change: (next) => setDraft((old) => ({ ...old, ...next })),
	};
	const { skipped, blocked, must } = missing(found, draft);
	const folder = draft.folder ?? found.folder;
	if (step === last)
		return <Reviewing found={found} draft={draft} onApproved={onApproved} />;
	return (
		<Frame
			step={step}
			back={(i) => to(steps[i]?.id)}
			foot={
				<Foot found={found} draft={draft} step={step}>
					<Button
						look="primary"
						size="lg"
						className="ml-auto"
						disabled={
							(step === 1 && !draft.from) ||
							(step === 3 && blocked) ||
							(step === 4 && !/^\/./.test(folder))
						}
						onClick={() => to(steps[step + 1]?.id)}
					>
						{step === 3 && skipped > 0 && !blocked
							? "Skip the rest"
							: "Continue"}
						<ArrowRight />
					</Button>
				</Foot>
			}
		>
			<Body
				key={step}
				focus={step > 0}
				{...steps[step]}
				{...(step === 3 && must && { line: must })}
			>
				{step === 0 && <Player {...props} />}
				{step === 1 && <Sources {...props} />}
				{step === 2 && <Extras {...props} />}
				{step === 3 && <Accounts {...props} />}
				{step === 4 && <Place {...props} />}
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

function Reviewing({
	found,
	draft,
	onApproved,
}: {
	found: Choices;
	draft: Draft;
	onApproved: () => void;
}) {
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
			step={last}
			back={(i) => to(steps[i]?.id)}
			foot={
				<Foot found={found} draft={draft} step={last}>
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
			<Body focus {...steps[last]}>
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
	const [said, rest] = headAndRest(job.say);
	const beside = found && draft.from && (
		<Beside found={found} draft={draft} checked={job.worked} />
	);
	if (job.running)
		return (
			<Frame step={last} done>
				<Body
					key="run"
					focus
					title="Setting up your server"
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
			<Frame step={last} done>
				<Body
					key="done"
					focus
					title="Your server is set up"
					line={rest || "Open these first, in this order."}
				>
					<Finish job={job} found={found} />
				</Body>
				{beside}
			</Frame>
		);
	return (
		<Frame step={last} done>
			<Body key="failed" focus title={said} line={rest}>
				<Card className="p-5">
					<Progress job={job} lost="" />
					<Left lines={job.more} />
				</Card>
				<div className="mt-3 flex flex-wrap gap-2">
					{draft.from && (
						<Button look="primary" size="lg" onClick={onAgain}>
							Try again
						</Button>
					)}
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
	step,
	back,
	done,
	foot,
	children,
}: {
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
				<Stages step={step} back={back} done={done} />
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
	step,
	back,
	done,
}: {
	step: number;
	back?: (step: number) => void;
	done?: boolean;
}) {
	return (
		<ol className="mx-auto grid w-full max-w-5xl grid-cols-6 gap-1.5 px-4 md:gap-3 md:px-8">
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
							className="group flex w-full flex-col text-left max-md:h-11"
						>
							<span
								className={cn(
									"block h-1 w-full rounded-full transition-colors duration-300",
									isDone || i === step ? "bg-accent" : "bg-raised",
								)}
							/>
							<span
								className={cn(
									"mt-2 flex items-center gap-1 font-medium text-xs transition-colors md:text-sm",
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
	const count = chosen(found.apps, draft).length;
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
	found,
	draft,
	step,
	children,
}: {
	found: Choices;
	draft: Draft;
	step: number;
	children: ReactNode;
}) {
	const apps = chosen(found.apps, draft).map(({ id, name }) => ({
		id,
		pack: id,
		name,
	}));
	return (
		<footer className="sticky bottom-0 border-line border-t bg-canvas/95 pb-[env(safe-area-inset-bottom)] backdrop-blur-md">
			<details className="group border-line border-b lg:hidden">
				<summary className="flex h-12 cursor-pointer list-none items-center gap-2 px-4 font-medium text-sm md:px-8 [&::-webkit-details-marker]:hidden">
					Your setup
					<LogoRow apps={apps.slice(0, 6)} className="ml-auto" />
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
