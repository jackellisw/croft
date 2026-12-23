import { ArrowUpRight, ChevronRight } from "lucide-react";
import { useLast } from "@/lib/hooks";
import { linkTo } from "@/lib/router";
import { useApp, usePage, useStore, useWorld } from "@/lib/store";
import { cn } from "@/lib/utils";
import type { Problem } from "@/model";
import { CopyLine } from "./copy-line";
import { HandOffButton } from "./hand-off";
import { Logo } from "./logo";
import { Saw } from "./saw";
import { Status, StatusIcon } from "./status";
import { Track } from "./track";
import { Button, type ButtonProps } from "./ui/button";
import { Card } from "./ui/card";
import { Overlay } from "./ui/overlay";

type Props = { problem: Problem } & Pick<
	ButtonProps,
	"look" | "size" | "className"
>;

/** The one thing to do about a problem. It is null if Croft can only tell about it. */
function useAction({ id, apps, action }: Problem) {
	const { show } = useStore();
	const world = useWorld();
	const page = usePage();
	const app = useApp()(apps[0] ?? "");
	if (action?.kind === "open") {
		const href = page(world.apps.find((a) => a.id === action.app)?.port);
		return href ? { href } : null;
	}
	if (!action) return null;
	return {
		act: () => {
			if (action.kind === "key") show({ kind: "key", app: action.app });
			if (action.kind === "test") show({ kind: "test", costs: action.costs });
			if (action.kind === "fix")
				show({ kind: "plan", ask: { kind: "fix", of: id, reads: true }, app });
		},
	};
}

function ProblemButton({ problem, ...props }: Props) {
	const action = useAction(problem);
	if (!action) return null;
	const { href, act } = action;
	if (href)
		return (
			<Button asChild {...props}>
				<a href={href} target="_blank" rel="noreferrer">
					{problem.action?.say}
					<ArrowUpRight />
				</a>
			</Button>
		);
	return (
		<Button {...props} onClick={act}>
			{problem.action?.say}
		</Button>
	);
}

function ProblemRow({ problem, main }: { problem: Problem; main: boolean }) {
	const { show } = useStore();
	const nameOf = useApp();
	const look = main ? "primary" : "secondary";
	const more = () => show({ kind: "problem", id: problem.id });
	return (
		<div
			className={cn(
				"relative flex flex-wrap items-center gap-x-3.5 gap-y-3 px-4 py-3.5 transition-colors",
				problem.health === "broken"
					? "bg-bad/10 hover:bg-bad/14"
					: "hover:bg-raised/40",
			)}
		>
			<span className="relative">
				<Logo app={nameOf(problem.apps[0] ?? "")} />
				<span className="absolute -top-1.5 -right-1.5 rounded-full bg-card p-0.5">
					<StatusIcon health={problem.health} />
				</span>
			</span>
			<div className="min-w-0 flex-1 @max-lg:basis-[70%]">
				<button
					type="button"
					className="covers-row break-words text-left font-medium"
					onClick={more}
				>
					{problem.title}
				</button>
				<p className="break-words text-soft text-sm">{problem.why}</p>
			</div>
			<div className="relative z-1 @max-lg:ml-13.5">
				{useAction(problem) ? (
					<ProblemButton problem={problem} look={look} />
				) : (
					(problem.advice || problem.command) && (
						<Button look={look} onClick={more}>
							What to do
						</Button>
					)
				)}
			</div>
			<ChevronRight aria-hidden className="size-4 text-faint @max-lg:hidden" />
		</div>
	);
}

/** The first problem gets the page's main button, unless the page has another one ("quiet"). */
export function ProblemList({
	problems,
	quiet,
}: {
	problems: Problem[];
	quiet?: boolean;
}) {
	return (
		<Card className="@container divide-y divide-line overflow-hidden">
			{problems.map((p, i) => (
				<ProblemRow key={p.id} problem={p} main={i === 0 && !quiet} />
			))}
		</Card>
	);
}

export function ProblemPanel() {
	const { open, show } = useStore();
	const world = useWorld();
	const picked =
		open?.kind === "problem"
			? world.problems.find((p) => p.id === open.id)
			: undefined;
	const problem = useLast(picked);
	return problem && <Panel problem={problem} open={!!picked} show={show} />;
}

function Panel({
	problem,
	open,
	show,
}: {
	problem: Problem;
	open: boolean;
	show: ReturnType<typeof useStore>["show"];
}) {
	const world = useWorld();
	const nameOf = useApp();
	const hit = world.routes.filter((r) => problem.routes.includes(r.id));
	const involved = world.apps.filter((a) => problem.apps.includes(a.id));
	return (
		<Overlay
			place="side"
			open={open}
			onClose={() => show(null)}
			title={problem.title}
			line={problem.why || undefined}
			before={<StatusIcon health={problem.health} className="mt-0.5 size-5" />}
			footer={
				<>
					<HandOffButton
						issue={{ problem: problem.id }}
						className="h-10 flex-1"
					/>
					<ProblemButton
						problem={problem}
						look="primary"
						className="h-10 flex-1"
					/>
				</>
			}
		>
			<div className="flex flex-col gap-6">
				{(problem.advice || problem.command) && (
					<section>
						<h3 className="mb-2 font-medium text-soft text-sm">What to do</h3>
						{problem.advice && (
							<p className="mb-3 break-words">{problem.advice}</p>
						)}
						{problem.command && (
							<CopyLine text={problem.command} what="command" />
						)}
					</section>
				)}
				{hit.length > 0 && (
					<section>
						<h3 className="mb-2 font-medium text-soft text-sm">
							What it affects
						</h3>
						<div className="flex flex-col gap-2">
							{hit.map((r) => (
								<div
									key={r.id}
									className="rounded-card border border-line px-4 pt-3 pb-4"
								>
									<p className="mb-3 font-medium">{r.name}</p>
									<Track
										stops={r.stops.map((s) => ({
											...s,
											apps: s.apps.map(nameOf),
										}))}
									/>
								</div>
							))}
						</div>
					</section>
				)}
				{involved.length > 0 && (
					<section>
						<h3 className="mb-1 font-medium text-soft text-sm">
							Apps involved
						</h3>
						<ul className="-mx-2">
							{involved.map((a) => (
								<li key={a.id}>
									<a
										href={linkTo(`/apps/${a.id}`)}
										className="flex min-h-12 items-center gap-3 rounded-control px-2 py-1.5 transition-colors hover:bg-raised/60"
									>
										<Logo app={a} className="size-8" />
										<span className="flex-1 font-medium">{a.name}</span>
										<Status health={a.health}>{a.line}</Status>
									</a>
								</li>
							))}
						</ul>
					</section>
				)}
				<Saw lines={problem.saw} />
			</div>
		</Overlay>
	);
}
