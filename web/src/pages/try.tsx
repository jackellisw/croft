import {
	ArrowRight,
	ArrowUpRight,
	Ban,
	ChevronLeft,
	Clapperboard,
	Eye,
	KeyRound,
	type LucideIcon,
	MonitorPlay,
	Sparkles,
	Tv,
	Undo2,
} from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";
import { Logo } from "@/components/logo";
import { Status } from "@/components/status";
import { Loading, Trouble } from "@/components/trouble";
import { Button } from "@/components/ui/button";
import { Card, Empty, Section } from "@/components/ui/card";
import { useNow } from "@/lib/hooks";
import { linkTo } from "@/lib/router";
import { type AppRef, useAnswer, usePage, useStore } from "@/lib/store";
import type { Try as Found, Health, TryServer } from "@/model";
import { when } from "@/words";
import { croft, type Kind, No, or } from "@/work";

type Named = { pack: string; name: string };
type Trial = Found & { of: TryServer; with: TryServer };

const refOf = ({ pack, name }: Named): AppRef => ({ id: pack, pack, name });

function Head({
	of,
	to,
	title,
	line,
	children,
}: {
	of: TryServer;
	to: Named;
	title: string;
	line: ReactNode;
	children?: ReactNode;
}) {
	return (
		<div className="flex flex-col items-start gap-3">
			<Button look="ghost" size="sm" className="-ml-2.5" asChild>
				<a href={linkTo(`/apps/${of.container}`)}>
					<ChevronLeft />
					{of.name}
				</a>
			</Button>
			<header className="flex w-full flex-wrap items-center gap-x-4 gap-y-4">
				<span className="flex items-center">
					<Logo app={of} className="size-12" />
					<Logo app={to} className="-ml-2.5 size-16 ring-4 ring-canvas" />
				</span>
				<div className="min-w-0 flex-1 basis-56">
					<h1 className="font-semibold text-2xl tracking-tight">{title}</h1>
					<div className="mt-0.5 text-soft">{line}</div>
				</div>
				<div className="flex flex-wrap gap-2 max-sm:w-full max-sm:*:flex-1">
					{children}
				</div>
			</header>
		</div>
	);
}

function Row({
	Icon,
	title,
	line,
}: {
	Icon: LucideIcon;
	title: string;
	line: string;
}) {
	return (
		<li className="flex min-h-14 items-center gap-3.5 px-4 py-2.5">
			<Icon aria-hidden className="size-4 shrink-0 text-faint" />
			<div className="min-w-0 flex-1">
				<p className="font-medium">{title}</p>
				<p className="text-soft text-sm">{line}</p>
			</div>
		</li>
	);
}

const Face = ({ name }: { name: string }) => (
	<span
		aria-hidden
		className="grid size-8 shrink-0 place-items-center rounded-full bg-raised font-medium text-soft text-sm uppercase"
	>
		{[...name][0]}
	</span>
);

/** Who uses the first server, and what happens to the history of each. */
function People({
	found,
	of,
	say,
	title,
	className,
}: {
	found: Found;
	of: TryServer;
	say: (person: Found["people"][number]) => [Health, string];
	title: string;
	className?: string;
}) {
	return (
		<Section title={title} className={className}>
			<Card>
				{found.people_unknown ? (
					<p className="p-4">
						<Status health="unknown">{`Croft couldn't ask who uses ${of.name}`}</Status>
					</p>
				) : (
					<ul className="divide-y divide-line">
						{found.people.map((p) => {
							const [health, line] = say(p);
							return (
								<li
									key={p.name}
									className="flex min-h-14 items-center gap-3.5 px-4 py-2.5"
								>
									<Face name={p.name} />
									<div className="min-w-0 flex-1">
										<p className="break-words font-medium">{p.name}</p>
										<Status health={health}>{line}</Status>
									</div>
								</li>
							);
						})}
					</ul>
				)}
			</Card>
		</Section>
	);
}

/** Before the trial: what comes along, what doesn't, and whose history. */
function Before({
	found,
	of,
	to,
}: {
	found: Found;
	of: TryServer;
	to: Found["choices"][number];
}) {
	const { show } = useStore();
	return (
		<>
			<Head
				of={of}
				to={to}
				title={`Try ${to.name}`}
				line={`${of.name} stays as it is. Stop whenever you like.`}
			>
				<Button
					look="primary"
					onClick={() =>
						show({
							kind: "plan",
							ask: { kind: "try", of: to.pack, reads: false },
							app: refOf(to),
						})
					}
				>
					{`Try ${to.name}`}
					<ArrowRight />
				</Button>
			</Head>
			<div className="grid items-start gap-x-6 gap-y-8 lg:grid-cols-2">
				<Section title="Comes along">
					<Card>
						<ul className="divide-y divide-line">
							<Row
								Icon={Clapperboard}
								title="Your whole library"
								line="The same files, so no extra space"
							/>
							<Row
								Icon={Eye}
								title="Watch history"
								line={`Copied from ${of.name} every hour`}
							/>
							{found.managers.length > 0 && (
								<Row
									Icon={Sparkles}
									title="New films and shows"
									line="Show up in both"
								/>
							)}
						</ul>
					</Card>
				</Section>
				<Section title="Doesn't come along">
					<Card>
						<ul className="divide-y divide-line">
							<Row Icon={KeyRound} title="Passwords" line={to.logins} />
							<Row
								Icon={Tv}
								title="Apps on your TVs"
								line={`Install ${to.name} on each one`}
							/>
							{to.paid && (
								<Row
									Icon={Ban}
									title={to.paid}
									line="Some features cost extra"
								/>
							)}
						</ul>
					</Card>
				</Section>
				<People
					title="Whose watch history?"
					className="lg:col-span-2"
					found={found}
					of={of}
					say={(p) =>
						p.owner
							? ["ok", "Comes along"]
							: ["unknown", "Croft can't copy this yet"]
					}
				/>
			</div>
		</>
	);
}

/** One thing in both servers, next to each other. */
function Versus({
	what,
	cells,
}: {
	what: string;
	cells: [Health | undefined, string][];
}) {
	return (
		<tr className="border-line border-t">
			<th scope="row" className="px-4 py-3 text-left font-medium">
				{what}
			</th>
			{cells.map(([health, say], i) => (
				<td key={i ? "new" : "old"} className="px-3 py-3 last:pr-4">
					{health ? (
						<Status health={health} className="items-start [&>svg]:mt-0.5">
							{say}
						</Status>
					) : (
						<span className="text-soft">{say}</span>
					)}
				</td>
			))}
		</tr>
	);
}

const unchecked: [Health, string] = ["unknown", "Not checked"];
const titles = (n: number) => `${n} title${n === 1 ? "" : "s"}`;

function libraryOf({ of, with: to, unfinished }: Trial): [Health, string][] {
	const first: [Health, string] =
		of.titles === null ? unchecked : ["ok", titles(of.titles)];
	if (to.titles === null) return [first, unchecked];
	if (unfinished)
		return [
			first,
			[
				"unknown",
				of.titles === null
					? `${titles(to.titles)} so far`
					: `${to.titles} of ${of.titles} so far`,
			],
		];
	const less = (of.titles ?? 0) - to.titles;
	return [
		first,
		less > 0
			? ["warning", `${titles(to.titles)}, ${less} fewer`]
			: ["ok", titles(to.titles)],
	];
}

const toldOf = ({ told }: TryServer): [Health, string] =>
	told === "ok"
		? ["ok", "Show up"]
		: told === "unknown"
			? unchecked
			: ["warning", "Don't show up"];

function playsOf(s: TryServer, now: Date): [Health, string] {
	if (!s.tested) return ["unknown", "Not tested"];
	return s.problem
		? ["broken", "Didn't play"]
		: ["ok", `Tested ${when(new Date(s.tested), now).toLowerCase()}`];
}

function SideBySide({ found }: { found: Trial }) {
	const page = usePage();
	const { renew, checking } = useStore();
	const { of, with: to, main, requests } = found;
	const now = useNow();
	const [testing, setTesting] = useState(false);
	const [no, setNo] = useState<No>();
	const test = async () => {
		setTesting(true);
		setNo(undefined);
		const said = await or(croft.tryFilm());
		if (said instanceof No) setNo(said);
		await renew("try");
		setTesting(false);
	};
	const why = no?.message ?? to.problem;
	return (
		<Section title="Side by side" className="xl:col-span-7">
			<Card className="overflow-hidden">
				<table className="w-full table-fixed text-sm">
					<thead>
						<tr>
							<td className="w-[28%]" />
							{[of, to].map((s) => (
								<th
									key={s.pack}
									scope="col"
									className="px-3 py-3 text-left font-medium"
								>
									<span className="flex items-center gap-2.5">
										<Logo app={s} className="size-7 max-sm:hidden" />
										<span className="text-base">{s.name}</span>
										{main === (s === to) && (
											<span className="rounded-full bg-accent/14 px-2 py-0.5 text-accent text-xs max-sm:sr-only">
												Main
											</span>
										)}
									</span>
								</th>
							))}
						</tr>
					</thead>
					<tbody>
						<Versus what="Library" cells={libraryOf(found)} />
						{found.managers.length > 0 && (
							<Versus what="New films" cells={[toldOf(of), toldOf(to)]} />
						)}
						<Versus
							what="Plays a film"
							cells={[
								playsOf(of, now),
								testing ? ["unknown", "Testing"] : playsOf(to, now),
							]}
						/>
						{requests && (
							<Versus
								what="Requests"
								cells={[
									[undefined, `From ${requests}`],
									[undefined, "Not possible yet"],
								]}
							/>
						)}
					</tbody>
				</table>
			</Card>
			<div className="mt-3 flex flex-wrap items-center gap-2">
				<Button
					size="sm"
					onClick={test}
					disabled={testing || checking}
					aria-describedby="test-costs"
				>
					Test a film
				</Button>
				{page(to.port) && (
					<Button size="sm" asChild>
						<a href={page(to.port)} target="_blank" rel="noreferrer">
							{`Open ${to.name}`}
							<ArrowUpRight />
						</a>
					</Button>
				)}
				<span id="test-costs" className="text-soft text-sm">
					A test reads about 1 MB
				</span>
			</div>
			<div role="status">
				{why && !testing && (
					<p className="mt-3 break-words text-soft text-sm">{why}</p>
				)}
			</div>
		</Section>
	);
}

/** What the trial waits for, if it waits for anything. */
function progressOf(found: Trial, busy: boolean): [Health, string] {
	if (found.unfinished)
		return busy
			? ["unknown", "Still finding your films"]
			: ["warning", "The last steps are left"];
	if (found.copied === "ok") return ["ok", "Ready to compare"];
	return found.copied === "unknown"
		? ["unknown", "Croft can't see the history"]
		: ["warning", "Your watch history isn't there"];
}

function historyOf(
	{ with: to, main, copied }: Trial,
	person: Found["people"][number],
): [Health, string] {
	if (!person.owner) {
		if (person.joined === "unknown") return unchecked;
		return [
			"unknown",
			person.joined === "ok"
				? "Croft can't copy this history yet"
				: `Hasn't joined ${to.name} yet`,
		];
	}
	if (copied === "unknown") return unchecked;
	if (copied !== "ok") return ["unknown", `History isn't in ${to.name} yet`];
	return ["ok", main ? "Copied both ways" : `History is in ${to.name}`];
}

/** How often the page looks how many films the new one has, while it looks through them. */
const looksEvery = 30_000;

/** While both run: what is the same, what isn't yet, and the choice at the end. */
function During({ found }: { found: Trial }) {
	const { show, job, renew } = useStore();
	const { of, with: to, main, unfinished } = found;
	const busy = !!job?.running && job.kind === "try";
	const [health, line] = progressOf(found, busy);
	const waits = unfinished && busy;
	useEffect(() => {
		if (!waits) return;
		const timer = setInterval(() => renew("try"), looksEvery);
		return () => clearInterval(timer);
	}, [waits, renew]);
	const plan =
		(kind: Kind, app: Named = to) =>
		() =>
			show({
				kind: "plan",
				ask: { kind, of: to.pack, reads: false },
				app: refOf(app),
			});
	return (
		<>
			<Head
				of={of}
				to={to}
				title={
					main ? `${to.name} is your main one` : `You're trying ${to.name}`
				}
				line={
					main ? (
						found.requests ? (
							`${of.name} still runs, because your requests need it.`
						) : (
							`${of.name} still runs, so you can switch back.`
						)
					) : (
						<Status health={health} className="text-base">
							{line}
						</Status>
					)
				}
			>
				{main ? (
					<Button onClick={plan("try-back", of)}>
						<Undo2 />
						Switch back
					</Button>
				) : (
					<>
						<Button onClick={plan("try-stop")}>Stop trying</Button>
						{unfinished && !busy ? (
							<Button look="primary" onClick={plan("try")}>
								Carry on
							</Button>
						) : (
							<Button
								look="primary"
								disabled={unfinished || found.copied !== "ok"}
								onClick={plan("try-main")}
							>
								Make it my main one
							</Button>
						)}
					</>
				)}
			</Head>
			<div className="grid items-start gap-x-6 gap-y-8 xl:grid-cols-12">
				<SideBySide found={found} />
				<People
					title="People"
					className="xl:col-span-5"
					found={found}
					of={of}
					say={(p) => historyOf(found, p)}
				/>
			</div>
		</>
	);
}

/** Another media server next to the one that is there. What Croft found decides what
    the page shows, so an old address of it still shows the truth. */
export function Try({ pack }: { pack: string }) {
	const found = useAnswer("try");
	const { renew } = useStore();
	if (!found) return <Loading>Looking at your media server</Loading>;
	if (found instanceof No)
		return (
			<Trouble
				title="Croft couldn't look at your media server"
				no={found}
				onAgain={() => renew("try")}
			/>
		);
	const { of, with: to } = found;
	if (of && to) return <During found={{ ...found, of, with: to }} />;
	const choice = found.choices.find((c) => c.pack === pack);
	if (of && choice) return <Before found={found} of={of} to={choice} />;
	return (
		<Card>
			<Empty
				icon={<MonitorPlay />}
				title={found.why ? "Croft can't do this here" : "Nothing to try here"}
				line={found.why || "Croft knows no media server with that name."}
				heading
			>
				<Button look="primary" asChild>
					<a href={linkTo(of ? `/apps/${of.container}` : "/apps")}>
						{of ? `Back to ${of.name}` : "Back to your apps"}
					</a>
				</Button>
			</Empty>
		</Card>
	);
}
