import { FolderPlus, HardDrive } from "lucide-react";
import { Choice, PickRow } from "@/components/choice";
import { Logo } from "@/components/logo";
import { Card } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { fitsNote, paces } from "@/lib/pace";
import {
	type Choice as App,
	type Choices,
	chosen,
	type Draft,
	extras,
	type From,
	finds,
	hasPace,
	type Kind,
	listed,
	options,
	paceOf,
	picked,
	pickedAll,
	pickedSites,
	qualityOf,
	saver,
	scraperSites,
	type Way,
	wants,
} from "@/setup";
import {
	Apps,
	familiar,
	Logos,
	logoOf,
	Question,
	Services,
	Sites,
	type StepProps,
} from "./pick";

/** What a library can hold. The logos are those of the usual apps for these jobs. */
const kinds: { id: Kind; title: string; line: string; ways: Way[] }[] = [
	{
		id: "films",
		title: "Films and TV",
		line: "Watch on your TV, phone and laptop",
		ways: ["film-manager", "series-manager"],
	},
	{
		id: "music",
		title: "Music",
		line: "Your own library, on every device",
		ways: ["music-manager"],
	},
	{
		id: "books",
		title: "Books",
		line: "Ebooks, audiobooks and comics",
		ways: ["book-server", "book-manager"],
	},
];

export const kindsOf = (draft: Draft) =>
	kinds.filter((k) => wants(draft, k.id)).map((k) => k.title);

/** toggled takes one ID out of a list, or puts it in. */
const toggled = (list: string[], id: string) =>
	list.includes(id) ? list.filter((x) => x !== id) : [...list, id];

const toggledApp = (on: App[], app: App) =>
	toggled(
		on.map((a) => a.id),
		app.id,
	);

export function Library({ found, draft, change }: StepProps) {
	return kinds.map((k) => (
		<Choice
			key={k.id}
			kind="checkbox"
			group="kinds"
			on={wants(draft, k.id)}
			onPick={() => {
				const next = toggled(draft.kinds, k.id);
				change({
					kinds: kinds.map((x) => x.id).filter((id) => next.includes(id)),
				});
			}}
			icon={
				<Logos
					apps={k.ways.flatMap((way) =>
						options(found.apps, draft, way).slice(0, 1),
					)}
				/>
			}
			title={k.title}
			line={k.line}
		/>
	));
}

/** onlyIf makes a list of one, or of none. */
const onlyIf = <T,>(one: T | undefined): T[] => (one ? [one] : []);

export function Watch({ found, draft, change }: StepProps) {
	const { picks } = draft;
	const on = picked(found.apps, draft, "media-server");
	const listens = picked(found.apps, draft, "music-server");
	return (
		<Apps
			kind="radio"
			group="player"
			apps={options(found.apps, draft, "media-server")}
			on={onlyIf(on)}
			onPick={(a) =>
				change({
					picks: {
						...picks,
						"media-server": a.id,
						// Who wants one app for films and music still wants one.
						...(listens && listens === on && { "music-server": a.id }),
					},
				})
			}
			size="size-14"
		/>
	);
}

export function Music({ found, draft, change }: StepProps) {
	return (
		<Apps
			kind="radio"
			group="listen"
			apps={options(found.apps, draft, "music-server")}
			on={onlyIf(picked(found.apps, draft, "music-server"))}
			onPick={(a) =>
				change({ picks: { ...draft.picks, "music-server": a.id } })
			}
			best="Best for music"
			lineOf={(a) =>
				a.job === "music-server"
					? a.short
					: wants(draft, "films")
						? "One app for films and music"
						: "Also plays films, if you add them later"
			}
		/>
	);
}

export function Books({ found, draft, change }: StepProps) {
	const on = pickedAll(found.apps, draft, "book-server");
	const finder = picked(found.apps, draft, "book-manager");
	const find = (id: string) =>
		change({ picks: { ...draft.picks, "book-manager": id } });
	return (
		<>
			<Apps
				kind="checkbox"
				group="read"
				apps={options(found.apps, draft, "book-server")}
				on={on}
				onPick={(a) =>
					change({
						several: { ...draft.several, "book-server": toggledApp(on, a) },
					})
				}
			/>
			<Question title="Which app finds new ones?" />
			<Apps
				kind="radio"
				group="books"
				best=""
				apps={options(found.apps, draft, "book-manager")}
				on={onlyIf(finder)}
				onPick={(a) => find(a.id)}
			/>
			<Choice
				kind="radio"
				group="books"
				on={!finder}
				onPick={() => find("")}
				icon={<Tile Icon={FolderPlus} />}
				title="None"
				line="I add my own books"
			/>
		</>
	);
}

const sources: { id: From; title: string }[] = [
	{ id: "usenet", title: "Usenet" },
	{ id: "torrents", title: "Torrents" },
	{ id: "both", title: "Both" },
];

export const titleOf = (from?: From) =>
	sources.find((s) => s.id === from)?.title;

export function Source({ found, draft, change }: StepProps) {
	const streams = options(
		found.apps,
		{ ...draft, from: "torrents" },
		"torrents",
	).some((a) => a.source === "debrid");
	const line: Record<From, string> = {
		usenet: "Fast, needs a paid account",
		torrents: streams
			? "Streamed, or saved to your disk"
			: "Saved to your disk, best with a VPN",
		both: "Finds the most",
	};
	return sources.map(({ id, title }) => (
		<Choice
			key={id}
			kind="radio"
			group="source"
			on={draft.from === id}
			onPick={() => change({ from: id })}
			icon={
				<Logos
					apps={[
						...new Set(
							(["usenet", "torrents"] as const).flatMap((way) =>
								id === way || id === "both"
									? onlyIf(picked(found.apps, { ...draft, from: id }, way))
									: [],
							),
						),
					]}
				/>
			}
			title={title}
			line={line[id]}
		/>
	));
}

export function Torrents({ found, draft, change }: StepProps) {
	const scrapers = options(found.apps, draft, "scraper");
	const on = pickedAll(found.apps, draft, "scraper");
	const sites = scraperSites(found, draft);
	const pick = (id: string) => {
		const had = draft.sites.scraper ?? [];
		const next = had.includes(id) ? had.filter((s) => s !== id) : [...had, id];
		change({ sites: { ...draft.sites, scraper: next } });
	};
	const app = picked(found.apps, draft, "torrents");
	const saves = app?.source === "debrid" && saver(found.apps, draft);
	return (
		<>
			<Apps
				kind="radio"
				group="torrents"
				apps={options(found.apps, draft, "torrents")}
				on={onlyIf(app)}
				onPick={(a) => change({ picks: { ...draft.picks, torrents: a.id } })}
			/>
			{saves && (
				<p className="mt-1 pl-0.5 text-soft text-sm">
					{app.name} only streams. {saves.name} saves your books.
				</p>
			)}
			{scrapers.length + sites.length > 0 && (
				<>
					<Question
						title="Which scrapers should it search?"
						line="They find the torrents. Pick one or more."
					/>
					<Services
						label="Scrapers"
						open={
							on.some((a) => scrapers.indexOf(a) >= familiar) ||
							pickedSites(found, draft).some(
								(s) => scrapers.length + sites.indexOf(s) >= familiar,
							)
						}
					>
						{[
							...scrapers.map((a) => (
								<PickRow
									key={a.id}
									kind="checkbox"
									group="scrapers"
									on={on.includes(a)}
									onPick={() =>
										change({
											several: { ...draft.several, scraper: toggledApp(on, a) },
										})
									}
									title={a.name}
									line={a.short}
									note={a.usual ? "Best for most" : undefined}
								/>
							)),
							...sites.map((s) => (
								<PickRow
									key={s.id}
									kind="checkbox"
									group="scrapers"
									on={!!draft.sites.scraper?.includes(s.id)}
									onPick={() => pick(s.id)}
									title={s.name}
									line={s.short ?? ""}
								/>
							)),
						]}
					</Services>
				</>
			)}
		</>
	);
}

/** What to ask about each account that has services to pick from. */
const askSites: Record<string, { title: string; line: string }> = {
	"usenet-provider": {
		title: "Which providers do you have?",
		line: "They hold the files. Pick your main one first.",
	},
	"usenet-indexer": {
		title: "Which indexers do you have?",
		line: "They find the files. More indexers find more.",
	},
};

export function Usenet({ found, draft, change }: StepProps) {
	return listed(found, draft).map((a) => {
		const ask = askSites[a.id] ?? { title: a.name, line: "Pick yours." };
		return (
			<div key={a.id} className="mb-6 flex flex-col gap-3 last:mb-0">
				<Question {...ask} />
				<Sites account={a} label={ask.title} draft={draft} change={change} />
			</div>
		);
	});
}

export function Extras({ found, draft, change }: StepProps) {
	const saves = saver(found.apps, draft);
	const words = {
		subtitles: {
			title: "Subtitles",
			on: (app: App) => `Finds them for every film, with ${app.name}`,
			off: "You can add them later",
		},
		usenet: {
			title: "Stream from usenet",
			// The apps for films and music use both, in turn.
			on: (app: App) =>
				saves
					? `With ${app.name}. ${saves.name} saves your books, and some of the rest`
					: `${app.short}, with ${app.name}`,
			off: "",
		},
		vpn: {
			title: "VPN for torrents",
			on: (app: App) => `Needs a VPN account, with ${app.name}`,
			off: "Others can then see your home address",
		},
	};
	return extras(found.apps, draft).map(({ way, app, on, without }) => {
		const say = words[way as keyof typeof words];
		const instead = found.apps.find((a) => a.id === without);
		return (
			<Choice
				key={way}
				kind="checkbox"
				group="extras"
				on={on}
				onPick={() =>
					change({ picks: { ...draft.picks, [way]: on ? without : app.id } })
				}
				icon={<Logo app={logoOf(app)} className="size-12" />}
				title={say.title}
				line={
					on
						? say.on(app)
						: instead
							? `${instead.name} saves ${wants(draft, "films") ? "films" : "music"} on your disk instead`
							: say.off
				}
			/>
		);
	});
}

/** The amount stands out in a size such as "About 75 GB a film". */
function Size({ size }: { size: string }) {
	const [, amount = size, per] = size.match(/^(.+? [KMGT]B) (.+)$/) ?? [];
	return (
		<>
			{amount}{" "}
			{per && (
				<span className="block font-normal text-soft text-xs">{per}</span>
			)}
		</>
	);
}

export function Quality({ found, draft, change }: StepProps) {
	const on = qualityOf(found, draft);
	return (
		<Card
			role="radiogroup"
			aria-label="How good should it look?"
			className="overflow-hidden"
		>
			{found.quality?.choices.map((c) => (
				<PickRow
					key={c.id}
					group="quality"
					on={c === on}
					onPick={() => change({ quality: c.id })}
					title={c.name}
					line={c.say.replace(/\.$/, "")}
					note={c.usual ? "Best picture" : undefined}
					aside={<Size size={c.size} />}
				/>
			))}
		</Card>
	);
}

const Tile = ({ Icon }: { Icon: typeof HardDrive }) => (
	<span className="grid size-12 shrink-0 place-items-center rounded-[23%] bg-raised text-soft">
		<Icon aria-hidden className="size-5" />
	</span>
);

/** The folders that a person sees on their disk, below the one they choose. */
const foldersOf = (found: Choices, draft: Draft) => {
	const streams = chosen(found.apps, draft).some((a) =>
		["usenet-streamed", "debrid"].includes(a.source),
	);
	return [
		["data/library", "Everything you keep"],
		...(finds(draft) ? [["data/downloads", "Where new files arrive"]] : []),
		...(streams ? [["data/streams", "What plays without being saved"]] : []),
		["settings", "What your apps remember"],
	];
};

export function Server({ found, draft, change }: StepProps) {
	const usual = draft.folder === undefined;
	const folder = draft.folder ?? found.folder;
	const speeds = hasPace(found, draft);
	return (
		<>
			{speeds && (
				<Question
					title="Where should it live?"
					line="Most films need a big disk."
				/>
			)}
			<Choice
				kind="radio"
				group="folder"
				on={usual}
				onPick={() => change({ folder: undefined })}
				icon={<Tile Icon={HardDrive} />}
				title={found.folder}
				line={found.room || "A new folder"}
			/>
			<Choice
				kind="radio"
				group="folder"
				on={!usual}
				onPick={() => usual && change({ folder: "" })}
				icon={<Tile Icon={FolderPlus} />}
				title="Another folder"
				line="On any disk of this server"
			/>
			{!usual && (
				<Field
					label="Folder"
					hint="A full path, such as /mnt/films"
					value={folder}
					onChange={(e) => change({ folder: e.target.value })}
				/>
			)}
			<Card className="mt-2 divide-y divide-line">
				{foldersOf(found, draft).map(([name, line]) => (
					<div
						key={name}
						className="flex flex-wrap justify-between gap-x-4 px-4 py-3"
					>
						<code className="break-all text-sm">
							<span className="text-faint">{folder}/</span>
							{name}
						</code>
						<span className="text-soft text-sm">{line}</span>
					</div>
				))}
			</Card>
			{speeds && (
				<Question title="How fast should it be?" line={found.machine} />
			)}
			{speeds &&
				paces.map(({ id, name, line, Icon }) => (
					<Choice
						key={id}
						kind="radio"
						group="pace"
						on={paceOf(found, draft) === id}
						onPick={() => change({ pace: id })}
						icon={<Tile Icon={Icon} />}
						title={name}
						line={line}
						note={id === found.fits ? fitsNote : undefined}
					/>
				))}
		</>
	);
}
