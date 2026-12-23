import { History, Terminal, Undo2 } from "lucide-react";
import { useState } from "react";
import { ResultIcon, results } from "@/components/event";
import { ListDetail, PickRow } from "@/components/list-detail";
import { Logo } from "@/components/logo";
import { Mark } from "@/components/mark";
import { undo } from "@/components/plan-dialog";
import { Loading, Trouble } from "@/components/trouble";
import { Button } from "@/components/ui/button";
import { Card, Empty, PageHead } from "@/components/ui/card";
import { useNow } from "@/lib/hooks";
import { useAnswer, useApp, useNames, useStore } from "@/lib/store";
import { cn } from "@/lib/utils";
import type { Event } from "@/model";
import { clock, dayOf, when } from "@/words";
import { No } from "@/work";

const days = ["Today", "Yesterday", "Earlier"] as const;

function EventSteps({ event }: { event: Event }) {
	const named = useNames();
	const [commands, setCommands] = useState(false);
	return (
		<section>
			<div className="mb-2 flex min-h-8 items-center justify-between gap-3">
				<h3 className="font-medium text-soft text-sm">What Croft did</h3>
				{event.steps.some((s) => s.command) && (
					<Button
						look="ghost"
						size="sm"
						onClick={() => setCommands(!commands)}
						aria-expanded={commands}
					>
						<Terminal />
						{commands ? "Hide commands" : "Show commands"}
					</Button>
				)}
			</div>
			<ol>
				{event.steps.map((step, i) => (
					<li
						// biome-ignore lint/suspicious/noArrayIndexKey: two steps can be equal, and they stay in order.
						key={i}
						className="relative flex gap-3 pb-3.5 last:pb-0"
					>
						{i < event.steps.length - 1 && (
							<span
								aria-hidden
								className="absolute top-6 bottom-0.5 left-[0.6875rem] w-0.5 rounded-full bg-line-strong"
							/>
						)}
						<span className="grid size-6 shrink-0 place-items-center rounded-full bg-raised font-medium text-soft text-xs tabular-nums">
							{i + 1}
						</span>
						<span className="min-w-0 flex-1 break-words pt-0.5">
							<span className={cn(!step.done && "text-soft")}>
								{named(step.say)}
							</span>
							{!step.done && event.result !== "running" && (
								<span className="ml-2 text-faint text-sm">Not done</span>
							)}
							{commands && step.command && (
								<code className="mt-1.5 block whitespace-pre-wrap break-all rounded-control border border-line bg-canvas px-2.5 py-2 text-soft text-xs">
									{step.command}
								</code>
							)}
						</span>
					</li>
				))}
			</ol>
		</section>
	);
}

function EventDetail({ event }: { event: Event }) {
	const { show, job } = useStore();
	const nameOf = useApp();
	const now = useNow();
	const app = event.app
		? { ...nameOf(event.app), pack: event.pack }
		: undefined;
	return (
		<div className="flex flex-col gap-6">
			<dl className="grid grid-cols-3 divide-x divide-line rounded-card border border-line *:px-4 *:py-3 [&_dt]:text-faint [&_dt]:text-xs">
				<div>
					<dt>Result</dt>
					<dd className="mt-1 flex items-center gap-1.5 font-medium">
						<ResultIcon result={event.result} className="max-sm:hidden" />
						{results[event.result].word}
					</dd>
				</div>
				<div>
					<dt>When</dt>
					<dd className="mt-1 font-medium tabular-nums">
						{when(new Date(event.started), now)}
					</dd>
				</div>
				<div>
					<dt>App</dt>
					<dd className="mt-1 break-words font-medium">
						{app?.name ?? "All apps"}
					</dd>
				</div>
			</dl>
			{event.say && event.result !== "worked" && (
				<p className="break-words">{event.say}</p>
			)}
			<EventSteps event={event} />
			<div className="flex min-h-9 items-center justify-between gap-4 border-line border-t pt-5">
				<p className="text-soft text-sm">
					{event.can_undo
						? "You can still go back."
						: event.result === "undone"
							? "Croft put it back."
							: "Croft can't take this one back."}
				</p>
				{event.can_undo && (!job?.running || job.waiting) && (
					<Button
						look="primary"
						onClick={() => show({ kind: "plan", ask: undo, app })}
					>
						<Undo2 />
						Undo
					</Button>
				)}
			</div>
		</div>
	);
}

function EventRow({ event, picked }: { event: Event; picked: boolean }) {
	const nameOf = useApp();
	const named = useNames();
	const now = useNow();
	const at = new Date(event.started);
	return (
		<PickRow page="/activity" id={String(event.id)} picked={picked}>
			{event.app ? (
				<Logo
					app={{ ...nameOf(event.app), pack: event.pack }}
					className="size-9"
				/>
			) : (
				<Mark className="size-9" />
			)}
			<span className="min-w-0 flex-1">
				<span className="block truncate font-medium">{named(event.title)}</span>
				<span className="flex items-center gap-1.5 text-soft text-sm">
					<ResultIcon result={event.result} className="size-3.5" />
					<span aria-hidden>{results[event.result].word}</span>
				</span>
			</span>
			<span className="shrink-0 text-faint text-sm tabular-nums">
				{dayOf(at, now) === "Earlier" ? when(at, now).split(",")[0] : clock(at)}
			</span>
		</PickRow>
	);
}

export function Activity() {
	const { check } = useStore();
	const now = useNow();
	const named = useNames();
	const events = useAnswer("activity");
	if (!events) return <Loading>Reading the history</Loading>;
	if (events instanceof No)
		return (
			<Trouble
				title="Croft couldn't read its history"
				no={events}
				onAgain={check}
			/>
		);
	return (
		<>
			<PageHead title="Activity" line="Everything Croft changed" />
			{events.length ? (
				<ListDetail
					page="/activity"
					items={events}
					idOf={(e) => String(e.id)}
					titleOf={(e) => named(e.title)}
					detail={(e) => <EventDetail event={e} />}
					list={(picked) => (
						<div className="flex flex-col gap-5">
							{days.map((day) => {
								const own = events.filter(
									(e) => dayOf(new Date(e.started), now) === day,
								);
								return (
									own.length > 0 && (
										<section key={day}>
											<h2 className="mb-2 pl-0.5 font-medium text-soft text-sm">
												{day}
											</h2>
											<Card className="flex flex-col gap-0.5 p-1">
												{own.map((e) => (
													<EventRow
														key={e.id}
														event={e}
														picked={e === picked}
													/>
												))}
											</Card>
										</section>
									)
								);
							})}
						</div>
					)}
				/>
			) : (
				<Card>
					<Empty
						icon={<History />}
						title="Nothing yet"
						line="Every change shows up here."
					/>
				</Card>
			)}
		</>
	);
}
