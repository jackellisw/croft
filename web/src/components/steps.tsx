import { Check, Clock, LoaderCircle, Undo2, X } from "lucide-react";
import { useNames } from "@/lib/store";
import { cn } from "@/lib/utils";
import type { Part, State, Step } from "@/work";

const words: Record<State, string> = {
	todo: "Waiting",
	now: "Running",
	done: "Done",
	failed: "Failed",
	"put back": "Put back",
};

const marks: Record<State, string> = {
	todo: "bg-raised text-soft",
	now: "bg-raised text-soft",
	done: "bg-ok/15 text-ok",
	failed: "bg-bad/15 text-bad",
	"put back": "bg-raised text-soft",
};

const signs = {
	now: <LoaderCircle className="size-3.5 animate-spin text-accent" />,
	done: <Check className="size-3.5 stroke-3" />,
	failed: <X className="size-3.5 stroke-3" />,
	"put back": <Undo2 className="size-3.5" />,
};

function Commands({ step, several }: { step: Step; several: boolean }) {
	const named = useNames();
	return (
		<>
			{several && (
				<span className="mt-3 block text-soft text-sm">{named(step.say)}</span>
			)}
			{step.command && (
				<code className="mt-1.5 block whitespace-pre-wrap break-all rounded-control border border-line bg-canvas px-2.5 py-2 text-soft text-xs">
					{step.command}
				</code>
			)}
		</>
	);
}

/** waitOf says what Croft waits for now. */
export const waitOf = ({ say }: Step) =>
	(say.split(". ")[0] ?? "").replace(/^Wait /, "Waiting ");

/** The steps of a plan. "live" is true once it runs, and then each step says how far it is. */
export function Steps({
	lines,
	live,
	commands,
}: {
	lines: Part[];
	live?: boolean;
	commands?: boolean;
}) {
	const named = useNames();
	return (
		<ol className="flex flex-col">
			{lines.map(({ say, state, steps }, i) => {
				const [first = "", ...rest] = say.split(/(?<=\.) /);
				const now = steps.find((s) => s.state === "now");
				const waits = live && now?.waits;
				const fixed = steps.some((s) => s.effect === "Can't be undone");
				return (
					// biome-ignore lint/suspicious/noArrayIndexKey: a plan can have two equal steps, and they stay in order.
					<li key={i} className="relative flex gap-3 pb-4 last:pb-0">
						{i < lines.length - 1 && (
							<span
								aria-hidden
								className={cn(
									"absolute top-7 bottom-1 left-[0.6875rem] w-0.5 rounded-full transition-colors",
									live && state === "done" ? "bg-ok/60" : "bg-line-strong",
								)}
							/>
						)}
						<span
							className={cn(
								"grid size-6 shrink-0 place-items-center rounded-full font-medium text-xs tabular-nums",
								live ? marks[state] : marks.todo,
							)}
						>
							{waits ? (
								<Clock className="size-3.5" />
							) : live && state !== "todo" ? (
								signs[state]
							) : (
								i + 1
							)}
						</span>
						<span className="min-w-0 flex-1 pt-0.5">
							<span
								className={cn(
									"break-words",
									live && state === "todo" && "text-soft",
								)}
							>
								{named(waits ? waitOf(now) : first.replace(/\.$/, ""))}
							</span>
							{live && steps.length > 1 && now && (
								<span className="mt-0.5 block text-soft text-sm">
									{named(now.say.split(". ")[0] ?? "")}
								</span>
							)}
							{!live && fixed && (
								<span className="ml-2 text-soft text-sm">Can't be undone</span>
							)}
							{(commands || waits || (!live && steps[0]?.waits)) &&
								rest.length > 0 && (
									<span className="mt-0.5 block text-soft text-sm">
										{rest.join(" ")}
									</span>
								)}
							{commands &&
								steps.map((step) => (
									<Commands
										key={step.say}
										step={step}
										several={steps.length > 1}
									/>
								))}
						</span>
						{live && <span className="sr-only">{words[state]}</span>}
					</li>
				);
			})}
		</ol>
	);
}

/** How far a plan is. */
export const doneOf = (steps: Step[]) =>
	steps.filter((s) => s.state !== "todo" && s.state !== "now").length /
	Math.max(steps.length, 1);

export function Bar({ value, label }: { value: number; label: string }) {
	return (
		<div
			role="progressbar"
			aria-label={label}
			aria-valuenow={Math.round(value * 100)}
			aria-valuemin={0}
			aria-valuemax={100}
			className="h-1 w-full overflow-hidden rounded-full bg-raised"
		>
			<div
				className="h-full origin-left rounded-full bg-accent transition-transform duration-500 ease-out"
				style={{ transform: `scaleX(${value})` }}
			/>
		</div>
	);
}
