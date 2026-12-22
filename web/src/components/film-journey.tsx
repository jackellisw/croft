import { ArrowUpRight, LoaderCircle } from "lucide-react";
import { useEffect, useState } from "react";
import { linkTo, pageOf } from "@/lib/router";
import { useStore, useWorld } from "@/lib/store";
import type { Health, Journey } from "@/model";
import { croft, No, or } from "@/work";
import { ProblemList } from "./problems";
import { StatusIcon } from "./status";
import { Track, Trail } from "./track";
import { Button } from "./ui/button";

/** useJourney asks where one film is. It waits a moment first, so typing in the search doesn't ask for each film that passes by. */
function useJourney(title: string) {
	const { picture } = useStore();
	const [found, setFound] = useState<Journey | No>();
	const [again, setAgain] = useState(0);
	// biome-ignore lint/correctness/useExhaustiveDependencies: a new check asks again.
	useEffect(() => {
		let gone = false;
		const timer = setTimeout(async () => {
			const journey = await or(croft.film(title));
			if (!gone) setFound(journey);
		}, 300);
		return () => {
			gone = true;
			clearTimeout(timer);
		};
	}, [title, picture, again]);
	return [found, () => setAgain(again + 1)] as const;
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

/** Where one film is on its way to the TV, and where it is stuck. */
export function FilmJourney({ title }: { title: string }) {
	const world = useWorld();
	const [journey, again] = useJourney(title);
	if (!journey)
		return (
			<p className="flex items-center gap-3 py-6 text-soft">
				<LoaderCircle aria-hidden className="size-5 animate-spin text-accent" />
				Following the film
			</p>
		);
	if (journey instanceof No)
		return (
			<div className="flex flex-col items-start gap-3">
				<p className="break-words text-soft">{journey.message}</p>
				<Button onClick={again}>Try again</Button>
			</div>
		);
	if (journey.choices.length > 0)
		return (
			<section>
				<h3 className="mb-2 font-medium text-soft text-sm">Which one?</h3>
				<ul className="flex flex-col gap-2">
					{journey.choices.map((choice) => (
						<li key={choice}>
							<Button asChild>
								<a href={linkTo("/films", choice)}>{choice}</a>
							</Button>
						</li>
					))}
				</ul>
			</section>
		);
	const stops = journey.stops.map((s) => ({
		...s,
		apps: s.app
			? [{ id: s.app, pack: s.pack, name: nameIn(world, s.app) }]
			: [],
	}));
	const stuck = stops.find(
		(s) => s.health === "warning" || s.health === "broken",
	);
	const target = (stuck ?? stops.at(-1))?.apps[0];
	const port = world.apps.find((a) => a.id === target?.id)?.port;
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
				{!!port && target && (
					<Button look="primary" className="@max-lg:w-full" asChild>
						<a href={pageOf(port)} target="_blank" rel="noreferrer">
							Open {target.name}
							<ArrowUpRight />
						</a>
					</Button>
				)}
			</div>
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
