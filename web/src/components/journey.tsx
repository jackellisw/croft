import { ArrowUpRight, LoaderCircle } from "lucide-react";
import { useEffect, useState } from "react";
import { linkTo } from "@/lib/router";
import { usePage, useStore, useWorld } from "@/lib/store";
import type { Health, Journey, Kind } from "@/model";
import { croft, No, or } from "@/work";
import { kinds, pickOf } from "./kinds";
import { ProblemList } from "./problems";
import { Status, StatusIcon } from "./status";
import { Track, Trail } from "./track";
import { Button } from "./ui/button";

/** useJourney asks where one item is. It waits a moment first, so typing in the search doesn't ask for each one that passes by. */
function useJourney(kind: Kind | "", title: string) {
	const { picture, job } = useStore();
	const [found, setFound] = useState<Journey | No>();
	const [again, setAgain] = useState(0);
	const search = found instanceof No ? "" : found?.search;
	const searched =
		job?.kind === "search" && !job.running && job.worked && job.of === search
			? job.started
			: "";
	// A search takes the app a moment, and the check right after it comes too soon.
	useEffect(() => {
		if (!searched) return;
		const timer = setTimeout(() => setAgain((n) => n + 1), 30_000);
		return () => clearTimeout(timer);
	}, [searched]);
	// biome-ignore lint/correctness/useExhaustiveDependencies: a new check asks again.
	useEffect(() => {
		let gone = false;
		const timer = setTimeout(async () => {
			const journey = await or(croft.request(kind, title));
			if (!gone) setFound(journey);
		}, 300);
		return () => {
			gone = true;
			clearTimeout(timer);
		};
	}, [kind, title, picture, again]);
	return [found, () => setAgain((n) => n + 1)] as const;
}

const brief: Record<Health, string> = {
	ok: "Done",
	warning: "Stuck here",
	broken: "Stuck here",
	unknown: "Waiting",
};

/** From left to right, there is room for a few words below each stop. */
const inShort = <T extends { say: string; health: Health }>(stop: T): T => {
	const say = stop.say.replace(/\.$/, "");
	return { ...stop, say: say.length > 19 ? brief[stop.health] : say };
};

/** Which one is meant, when a title can mean several. */
function Choices({ choices }: Pick<Journey, "choices">) {
	const mixed = choices.some((c) => c.kind !== choices[0]?.kind);
	return (
		<section>
			<h3 className="mb-2 font-medium text-soft text-sm">Which one?</h3>
			<ul className="flex flex-col gap-2">
				{choices.map(({ kind, title }) => {
					const { Icon, one } = kinds[kind];
					return (
						<li key={pickOf(kind, title)}>
							<Button asChild>
								<a href={linkTo("/requests", pickOf(kind, title))}>
									{mixed && <Icon role="img" aria-label={one} />}
									{title}
								</a>
							</Button>
						</li>
					);
				})}
			</ul>
		</section>
	);
}

function Missing({ missing, missing_total }: Journey) {
	const more = missing_total - missing.length;
	return (
		<section>
			<h3 className="mb-2 font-medium text-soft text-sm">Still missing</h3>
			<ul className="divide-y divide-line rounded-card border border-line">
				{missing.map((part) => (
					<li
						key={part.name}
						className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 px-4 py-3"
					>
						<span className="min-w-0 break-words font-medium">{part.name}</span>
						<Status health={part.health}>{part.line}</Status>
					</li>
				))}
				{more > 0 && (
					<li className="px-4 py-3 text-soft text-sm">And {more} more</li>
				)}
			</ul>
		</section>
	);
}

/** Where one film, show, album or book is on its way, and where it is stuck. */
export function JourneyOf({ kind, title }: { kind: Kind | ""; title: string }) {
	const page = usePage();
	const world = useWorld();
	const { show } = useStore();
	const [journey, again] = useJourney(kind, title);
	if (!journey)
		return (
			<p className="flex items-center gap-3 py-6 text-soft">
				<LoaderCircle aria-hidden className="size-5 animate-spin text-accent" />
				Following it
			</p>
		);
	if (journey instanceof No)
		return (
			<div className="flex flex-col items-start gap-3">
				<p className="break-words text-soft">{journey.message}</p>
				<Button onClick={again}>Try again</Button>
			</div>
		);
	if (journey.choices.length > 0) return <Choices choices={journey.choices} />;
	const stops = journey.stops.map((s) => ({
		...s,
		apps: s.app
			? [{ id: s.app, pack: s.pack, name: nameIn(world, s.app) }]
			: [],
	}));
	const stuck = stops.find(
		(s) => s.health === "warning" || s.health === "broken",
	);
	const target = world.apps.find((a) => a.id === journey.app);
	const href = page(target?.port);
	const related = world.problems.filter((p) => p.id === journey.problem);
	return (
		<div className="@container flex flex-col gap-6">
			{stops.length > 0 && (
				<>
					<Track
						stops={stops.map(inShort)}
						className="mt-2 mb-3 px-7 @max-lg:hidden"
					/>
					<Trail dim stops={stops} className="@lg:hidden" />
				</>
			)}
			<div className="flex flex-wrap items-center gap-x-4 gap-y-3 rounded-card border border-line bg-canvas p-4">
				<StatusIcon health={journey.health} className="size-5" />
				<div className="min-w-0 flex-1">
					<p className="break-words font-medium">
						{stuck ? `Stuck at "${stuck.name}"` : journey.say}
					</p>
					{stuck && (
						<p className="break-words text-soft text-sm">{journey.say}</p>
					)}
				</div>
				<div className="flex gap-2 empty:hidden @max-lg:w-full @max-lg:*:flex-1">
					{target && href && (
						<Button look={journey.search ? "secondary" : "primary"} asChild>
							<a href={href} target="_blank" rel="noreferrer">
								Open {target.name}
								<ArrowUpRight />
							</a>
						</Button>
					)}
					{journey.search && (
						<Button
							look="primary"
							onClick={() =>
								show({
									kind: "plan",
									ask: { kind: "search", of: journey.search, reads: false },
									app: target,
								})
							}
						>
							{stuck?.name === "Fetched" ? "Try again" : "Search again"}
						</Button>
					)}
				</div>
			</div>
			{journey.missing.length > 0 && <Missing {...journey} />}
			{related.length > 0 && (
				<section>
					<h3 className="mb-2 font-medium text-soft text-sm">
						This may be why
					</h3>
					<ProblemList problems={related} quiet />
				</section>
			)}
		</div>
	);
}

const nameIn = (world: ReturnType<typeof useWorld>, id: string) =>
	world.apps.find((a) => a.id === id)?.name ?? id;
