import {
	ArrowUpRight,
	Clapperboard,
	Film as FilmIcon,
	Search,
	SearchX,
} from "lucide-react";
import { type FormEvent, useState } from "react";
import { FilmJourney } from "@/components/film-journey";
import { ListDetail, PickRow } from "@/components/list-detail";
import { Status } from "@/components/status";
import { Loading, Trouble } from "@/components/trouble";
import { Button } from "@/components/ui/button";
import { Card, Empty, PageHead } from "@/components/ui/card";
import { Segmented } from "@/components/ui/controls";
import { SearchField } from "@/components/ui/field";
import { go, pageOf } from "@/lib/router";
import { useAnswer, useStore, useWorld } from "@/lib/store";
import type { Film } from "@/model";
import { No } from "@/work";

type Listed = Pick<Film, "title" | "year">;

const idOf = ({ title, year }: Listed) => (year ? `${title} (${year})` : title);

function Count({ of, n }: { of: string; n: number }) {
	return (
		<>
			{of} <span className="text-faint tabular-nums">{n}</span>
		</>
	);
}

export function Films() {
	const { check } = useStore();
	const world = useWorld();
	const answer = useAnswer("films");
	const [typed, setTyped] = useState("");
	const [which, setWhich] = useState<"all" | "waiting" | "ready">("all");
	if (!answer) return <Loading>Looking up your films</Loading>;
	if (answer instanceof No)
		return (
			<Trouble
				title="Croft couldn't list your films"
				no={answer}
				onAgain={check}
			/>
		);
	const { films, why } = answer;
	const request = world.apps.find((a) => a.group === "Request" && a.port);
	const search = typed.trim();
	const ready = films.filter((f) => f.health === "ok").length;
	const found = films
		.filter(
			(f) => which === "all" || (f.health === "ok") === (which === "ready"),
		)
		.filter((f) => idOf(f).toLowerCase().includes(search.toLowerCase()))
		.sort((a, b) => Number(a.health === "ok") - Number(b.health === "ok"));
	const follow = (e: FormEvent) => {
		e.preventDefault();
		const [only, ...others] = found;
		if (search) go("/films", only && !others.length ? idOf(only) : search);
	};
	return (
		<>
			<PageHead title="Films" line="Where's my film?" />
			<ListDetail<Listed>
				page="/films"
				items={found}
				other={(title) =>
					films.find((f) => idOf(f) === title) ?? { title, year: 0 }
				}
				idOf={idOf}
				titleOf={idOf}
				detail={(film) => <FilmJourney title={film.title} />}
				list={(picked) => (
					<div className="flex flex-col gap-3">
						<form onSubmit={follow}>
							<SearchField
								label="Search films"
								value={typed}
								onValue={setTyped}
							/>
						</form>
						{films.length > 0 && (
							<Segmented
								label="Which films"
								value={which}
								onChange={setWhich}
								options={[
									{
										value: "all",
										label: <Count of="All" n={films.length} />,
									},
									{
										value: "waiting",
										label: <Count of="Waiting" n={films.length - ready} />,
									},
									{ value: "ready", label: <Count of="Ready" n={ready} /> },
								]}
							/>
						)}
						<Card className="flex flex-col gap-0.5 p-1">
							{found.map((film) => (
								<PickRow
									key={idOf(film)}
									page="/films"
									id={idOf(film)}
									picked={film === picked}
								>
									<span className="grid h-12 w-8.5 shrink-0 place-items-center rounded-[0.3125rem] border border-line bg-raised text-faint">
										<FilmIcon aria-hidden className="size-4" />
									</span>
									<span className="min-w-0 flex-1">
										<span className="block truncate font-medium">
											{film.title}{" "}
											{film.year > 0 && (
												<span className="font-normal text-faint">
													{film.year}
												</span>
											)}
										</span>
										<Status health={film.health}>{film.line}</Status>
									</span>
								</PickRow>
							))}
							{why && found.length > 0 && (
								<p className="px-3 py-2.5 text-soft text-sm">{why}</p>
							)}
							{!found.length && (
								<Empty
									icon={search ? <SearchX /> : <Clapperboard />}
									title={
										search ? `No film matches "${search}"` : "No films here"
									}
									line={
										search
											? "Croft can still follow it by its name."
											: why || "Films you ask for show up here."
									}
								>
									{search ? (
										<Button onClick={() => go("/films", search)}>
											<Search />
											Look for it
										</Button>
									) : (
										request && (
											<Button asChild>
												<a
													href={pageOf(request.port)}
													target="_blank"
													rel="noreferrer"
												>
													Ask in {request.name}
													<ArrowUpRight />
												</a>
											</Button>
										)
									)}
								</Empty>
							)}
						</Card>
					</div>
				)}
			/>
		</>
	);
}
