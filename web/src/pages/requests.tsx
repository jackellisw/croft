import { ArrowUpRight, CircleCheck, Search, SearchX } from "lucide-react";
import { type FormEvent, useState } from "react";
import { JourneyOf } from "@/components/journey";
import { kinds, pickOf, wantedIn } from "@/components/kinds";
import { ListDetail, PickRow } from "@/components/list-detail";
import { Status } from "@/components/status";
import { MiniTrack } from "@/components/track";
import { Loading, Trouble } from "@/components/trouble";
import { Button } from "@/components/ui/button";
import { Card, Empty, PageHead } from "@/components/ui/card";
import { Segmented } from "@/components/ui/controls";
import { SearchField } from "@/components/ui/field";
import { go } from "@/lib/router";
import { useAnswer, usePage, useStore, useWorld } from "@/lib/store";
import type { Health, Kind, Requests as Listed, Request } from "@/model";
import { No } from "@/work";

/** What the detail needs. Something that isn't in the list has no more than this. */
type Wanted = { kind: Kind | ""; title: string };

const titleOf = ({ title, year }: Request) =>
	year ? `${title} (${year})` : title;
const wantedOf = (item: Request): Wanted => ({
	kind: item.kind,
	title: titleOf(item),
});
const idOf = ({ kind, title }: Wanted) => (kind ? pickOf(kind, title) : title);

/** Which needs a person most. */
const order: Health[] = ["broken", "warning", "unknown", "ok"];
const byNeed = (a: Request, b: Request) =>
	order.indexOf(a.health) - order.indexOf(b.health);

function Count({ of, n }: { of: string; n: number }) {
	return (
		<>
			{of} <span className="text-faint tabular-nums">{n}</span>
		</>
	);
}

/** Requests that Croft can count but not name. Their app has the names. */
function UnnamedRow({ of }: { of: Listed["unnamed"][number] }) {
	const page = usePage();
	const app = useWorld().apps.find((a) => a.id === of.app);
	const { one, many } = kinds[of.kind];
	const row = "flex min-h-14 items-center gap-3 px-3 py-2.5";
	const what = (
		<span className="min-w-0 flex-1">
			<span className="block font-medium">
				{of.count} {of.count === 1 ? one : many}
			</span>
			<Status health={of.health}>{of.line}</Status>
		</span>
	);
	const href = page(app?.port);
	if (!app || !href) return <div className={row}>{what}</div>;
	return (
		<a
			href={href}
			target="_blank"
			rel="noreferrer"
			className={`${row} rounded-[0.5625rem] transition-colors hover:bg-raised/50`}
		>
			{what}
			<span className="flex items-center gap-1 text-sm text-soft">
				Open {app.name}
				<ArrowUpRight aria-hidden className="size-4" />
			</span>
		</a>
	);
}

/** Everything that somebody asked for and that hasn't arrived. A search also finds the rest. */
export function Requests() {
	const { check } = useStore();
	const answer = useAnswer("requests");
	const [typed, setTyped] = useState("");
	const [which, setWhich] = useState<"all" | Kind>("all");
	if (!answer) return <Loading>Looking up your requests</Loading>;
	if (answer instanceof No)
		return (
			<Trouble
				title="Croft couldn't list your requests"
				no={answer}
				onAgain={check}
			/>
		);
	const { items, unnamed, why } = answer;
	const search = typed.trim();
	const waiting = items.filter((i) => i.waiting);
	const counts = (kind: Kind) =>
		waiting.filter((i) => i.kind === kind).length +
		unnamed.filter((u) => u.kind === kind).reduce((sum, u) => sum + u.count, 0);
	const found = (search ? items : waiting)
		.filter((i) => titleOf(i).toLowerCase().includes(search.toLowerCase()))
		.sort(byNeed);
	const sections = answer.kinds
		.filter((kind) => which === "all" || which === kind)
		.map((kind) => ({
			kind,
			items: found.filter((i) => i.kind === kind),
			unnamed: search ? [] : unnamed.filter((u) => u.kind === kind),
		}))
		.filter((s) => s.items.length + s.unnamed.length > 0);
	const listed = sections.flatMap((s) => s.items);
	const follow = (e: FormEvent) => {
		e.preventDefault();
		const [only, ...others] = listed;
		if (search)
			go("/requests", only && !others.length ? idOf(wantedOf(only)) : search);
	};
	return (
		<>
			<PageHead title="Requests" line="What you asked for, and where it is" />
			<ListDetail<Wanted>
				page="/requests"
				items={listed.map(wantedOf)}
				other={wantedIn}
				idOf={idOf}
				titleOf={(wanted) => wanted.title}
				detail={(wanted) => <JourneyOf {...wanted} />}
				list={(picked) => (
					<div className="flex flex-col gap-3">
						<form onSubmit={follow}>
							<SearchField
								label="Search everything"
								value={typed}
								onValue={setTyped}
							/>
						</form>
						{answer.kinds.length > 1 && (
							<Segmented
								label="Which kind"
								value={which}
								onChange={setWhich}
								className="*:px-1.5"
								options={[
									{
										value: "all",
										label: (
											<Count
												of="All"
												n={answer.kinds.reduce((n, k) => n + counts(k), 0)}
											/>
										),
									},
									...answer.kinds.map((kind) => ({
										value: kind,
										label: <Count of={kinds[kind].name} n={counts(kind)} />,
									})),
								]}
							/>
						)}
						{sections.map((section) => {
							const { name, Icon } = kinds[section.kind];
							return (
								<section key={section.kind} aria-label={name}>
									{which === "all" && (
										<h2 className="mt-2 mb-2 flex items-center gap-2 px-1 font-medium text-soft text-sm">
											<Icon aria-hidden className="size-4" />
											{name}
										</h2>
									)}
									<Card className="flex flex-col gap-0.5 p-1">
										{section.items.map((item) => (
											<PickRow
												key={idOf(wantedOf(item))}
												page="/requests"
												id={idOf(wantedOf(item))}
												picked={
													!!picked && idOf(wantedOf(item)) === idOf(picked)
												}
											>
												<span className="min-w-0 flex-1">
													<span className="block truncate font-medium">
														{item.title}{" "}
														{item.year > 0 && (
															<span className="font-normal text-faint">
																{item.year}
															</span>
														)}
													</span>
													<Status health={item.health}>{item.line}</Status>
												</span>
												<MiniTrack stops={item.stops} />
											</PickRow>
										))}
										{section.unnamed.map((some) => (
											<UnnamedRow key={some.app + some.line} of={some} />
										))}
									</Card>
								</section>
							);
						})}
						{!sections.length && (
							<Card>
								<Nothing
									items={items.filter(
										(i) => which === "all" || i.kind === which,
									)}
									every={which === "all"}
									why={why}
									search={search}
								/>
							</Card>
						)}
						{why && sections.length > 0 && (
							<p className="px-1 text-soft text-sm">{why}</p>
						)}
					</div>
				)}
			/>
		</>
	);
}

/** What to say when no request shows. */
function Nothing({
	items,
	every,
	why,
	search,
}: {
	items: Request[];
	/** The items are of all kinds. */
	every: boolean;
	why: string;
	search: string;
}) {
	const page = usePage();
	const request = useWorld().apps.find(
		(a) => a.group === "Request" && page(a.port),
	);
	const calm = [
		every ? "Everything you asked for is" : "All of these are",
		// Only an app that shows it can say that it arrived.
		items.every((i) => i.health === "ok") ? "here." : "in the library.",
	].join(" ");
	return (
		<Empty
			icon={search ? <SearchX /> : why ? <Search /> : <CircleCheck />}
			title={
				search
					? `Nothing matches "${search}"`
					: why
						? "Croft can't see everything"
						: "Nothing is waiting"
			}
			line={
				search
					? "Croft can still look for it by its name."
					: why || (items.length ? calm : "What you ask for shows up here.")
			}
		>
			<div className="flex flex-wrap justify-center gap-2">
				{search && (
					<Button onClick={() => go("/requests", search)}>
						<Search />
						Look for it
					</Button>
				)}
				{request && (
					<Button asChild>
						<a href={page(request.port)} target="_blank" rel="noreferrer">
							Ask in {request.name}
							<ArrowUpRight />
						</a>
					</Button>
				)}
			</div>
		</Empty>
	);
}
