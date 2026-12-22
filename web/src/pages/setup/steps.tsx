import { FolderPlus, HardDrive } from "lucide-react";
import { Choice } from "@/components/choice";
import { Logo } from "@/components/logo";
import { Card } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import {
	type Choices,
	chosen,
	type Draft,
	type From,
	has,
	options,
	picked,
	type Way,
} from "@/setup";

export type StepProps = {
	found: Choices;
	draft: Draft;
	change: (next: Partial<Draft>) => void;
};

const logoOf = ({ id, name }: { id: string; name: string }) => ({
	pack: id,
	name,
});

export function Player({ found, draft, change }: StepProps) {
	const on = picked(found.apps, draft, "media-server");
	return options(found.apps, "media-server").map((a) => (
		<Choice
			key={a.id}
			kind="radio"
			group="player"
			on={a === on}
			onPick={() => change({ picks: { ...draft.picks, "media-server": a.id } })}
			icon={<Logo app={logoOf(a)} className="size-14" />}
			title={a.name}
			line={a.short}
			note={a.usual ? "Best for most" : undefined}
		/>
	));
}

const sources: { id: From; title: string; line: string }[] = [
	{ id: "usenet", title: "Usenet", line: "Fast, needs a paid account" },
	{ id: "torrents", title: "Torrents", line: "Free, best with a VPN" },
	{ id: "both", title: "Both", line: "Finds the most films" },
];

export const titleOf = (from?: From) =>
	sources.find((s) => s.id === from)?.title;

export function Sources({ found, draft, change }: StepProps) {
	return sources.map((s) => {
		const apps = (["usenet", "torrents"] as const).flatMap((way) =>
			has({ ...draft, from: s.id }, way)
				? (picked(found.apps, draft, way) ?? [])
				: [],
		);
		return (
			<Choice
				key={s.id}
				kind="radio"
				group="source"
				on={draft.from === s.id}
				onPick={() => change({ from: s.id })}
				icon={
					<span className="flex w-18 justify-center -space-x-3">
						{apps.map((a) => (
							<Logo
								key={a.id}
								app={logoOf(a)}
								className="size-11 ring-2 ring-card"
							/>
						))}
					</span>
				}
				title={s.title}
				line={s.line}
			/>
		);
	});
}

export function Extras({ found, draft, change }: StepProps) {
	const pick = (way: Way, id: string) =>
		change({ picks: { ...draft.picks, [way]: id } });
	const [subtitles] = options(found.apps, "subtitles");
	const [vpn] = has(draft, "torrents") ? options(found.apps, "vpn") : [];
	const usenet = has(draft, "usenet") ? options(found.apps, "usenet") : [];
	const streams = usenet.find((a) => a.source === "usenet-streamed");
	const saves = usenet.find((a) => a.source === "usenet-downloaded");
	const extras = [
		subtitles && {
			way: "subtitles" as const,
			app: subtitles,
			title: "Subtitles",
			on: `Finds them for every film, with ${subtitles.name}`,
			off: "You can add them later",
			without: "",
		},
		streams &&
			saves && {
				way: "usenet" as const,
				app: streams,
				title: "Stream from usenet",
				on: `${streams.short}, with ${streams.name}`,
				off: `${saves.name} saves films on your disk instead`,
				without: saves.id,
			},
		vpn && {
			way: "vpn" as const,
			app: vpn,
			title: "VPN for torrents",
			on: `Needs a VPN account, with ${vpn.name}`,
			off: "Others can then see your home address",
			without: "",
		},
	].filter((e) => !!e);
	return extras.map(({ way, app, title, on, off, without }) => {
		const isOn = picked(found.apps, draft, way) === app;
		return (
			<Choice
				key={way}
				kind="checkbox"
				group="extras"
				on={isOn}
				onPick={() => pick(way, isOn ? without : app.id)}
				icon={<Logo app={logoOf(app)} className="size-12" />}
				title={title}
				line={isOn ? on : off}
			/>
		);
	});
}

const Tile = ({ Icon }: { Icon: typeof HardDrive }) => (
	<span className="grid size-12 shrink-0 place-items-center rounded-[23%] bg-raised text-soft">
		<Icon aria-hidden className="size-5" />
	</span>
);

export function Place({ found, draft, change }: StepProps) {
	const usual = draft.folder === undefined;
	const folder = draft.folder ?? found.folder;
	const streams = chosen(found.apps, draft).some(
		(a) => a.source === "usenet-streamed",
	);
	return (
		<>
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
				{[
					["data/library", "Films and TV you keep"],
					["data/downloads", "Where new files arrive"],
					...(streams ? [["data/streams", "Films that play from usenet"]] : []),
					["settings", "What your apps remember"],
				].map(([name, line]) => (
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
		</>
	);
}
