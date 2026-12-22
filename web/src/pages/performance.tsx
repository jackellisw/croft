import {
	ArrowUpRight,
	Gauge,
	LoaderCircle,
	MonitorPlay,
	Network,
	Server,
} from "lucide-react";
import { useEffect } from "react";
import { shades } from "@/components/disk";
import { Saw } from "@/components/saw";
import { ConnectionsTip, SpeedSetting } from "@/components/speed-setting";
import { Status } from "@/components/status";
import { Loading, Trouble } from "@/components/trouble";
import { Button } from "@/components/ui/button";
import { Card, Empty, PageHead, Section } from "@/components/ui/card";
import { WarmUp } from "@/components/warm-up";
import { useNow } from "@/lib/hooks";
import { linkTo } from "@/lib/router";
import { useAnswer, useStore, useWorld } from "@/lib/store";
import { cn } from "@/lib/utils";
import type { Performance as Found, Health, Measure } from "@/model";
import { ago } from "@/words";
import { No } from "@/work";

/** How this server does next to another machine, which is the end of the line. */
function Compare({ compare }: { compare: NonNullable<Measure["compare"]> }) {
	return (
		<div className="mt-5">
			<div aria-hidden className="h-1.5 rounded-full bg-raised">
				<div
					className={cn(
						"h-full rounded-full",
						compare.fast ? "bg-accent" : "bg-warn",
					)}
					style={{ width: `${compare.score * 100}%` }}
				/>
			</div>
			<p className="mt-2 flex justify-between gap-3 text-faint text-xs">
				<span>This server</span>
				<span className="tabular-nums">
					{compare.machine} {compare.value}
				</span>
			</p>
		</div>
	);
}

/** A number by itself is no judgement. Only a comparison can make it fast. */
function Tile({ measure }: { measure: Measure }) {
	const { name, line, value, compare } = measure;
	return (
		<Card className="p-5">
			<h2 className="font-medium">{name}</h2>
			<p className="text-soft text-sm">{line}</p>
			<p
				className={cn(
					"mt-4 font-semibold text-3xl tabular-nums tracking-tight",
					!value && "text-faint",
				)}
			>
				{value || "–"}
			</p>
			{!value && <Status health="unknown">Not tested</Status>}
			{value && compare && (
				<>
					<Status health={compare.fast ? "ok" : "warning"}>
						{compare.fast ? "Fast" : "Could be faster"}
					</Status>
					<Compare compare={compare} />
				</>
			)}
		</Card>
	);
}

const ways: Record<
	Found["plays"][number]["way"],
	{ health: Health; word: string }
> = {
	direct: { health: "ok", word: "Direct" },
	converted: { health: "warning", word: "Converted" },
	unknown: { health: "unknown", word: "Can't tell" },
};

/** Whether each device gets the file as it is, and if not, why. */
function DirectPlay({ plays }: { plays: Found["plays"] }) {
	const direct = plays.filter((p) => p.way === "direct").length;
	return (
		<Section
			title="Direct play"
			action={
				plays.length > 0 && (
					<span className="text-soft text-sm">
						{direct} of the last {plays.length}
					</span>
				)
			}
		>
			<Card className="divide-y divide-line">
				{plays.map(({ device, app, title, way, why }) => (
					<div
						key={`${app} ${device}`}
						className="flex min-h-16 items-center gap-x-3.5 px-4 py-3"
					>
						<div className="min-w-0 flex-1 break-words">
							<p className="font-medium">{device}</p>
							<p className="text-soft text-sm">{why || title}</p>
						</div>
						<Status health={ways[way].health} className="shrink-0">
							{ways[way].word}
						</Status>
					</div>
				))}
				{!plays.length && (
					<Empty
						icon={<MonitorPlay />}
						title="Nothing seen playing yet"
						line="Play a film, then press Check now."
					/>
				)}
			</Card>
		</Section>
	);
}

/** Which app the wait is for. */
function Parts({ measure }: { measure: Measure }) {
	return (
		<div className="p-5">
			<div className="flex flex-wrap items-baseline justify-between gap-x-4">
				<h3 className="font-medium">
					{measure.name}{" "}
					<span className="font-normal text-soft tabular-nums">
						{measure.value}
					</span>
				</h3>
				<p className="text-soft text-sm">{measure.so}</p>
			</div>
			<div
				aria-hidden
				className="mt-3 flex h-3 gap-0.5 overflow-hidden rounded-full"
			>
				{measure.parts.map((p, i) => (
					<span
						key={p.name}
						className={shades[i]}
						style={{ width: `${p.share * 100}%` }}
					/>
				))}
			</div>
			<ul className="mt-3 flex flex-wrap gap-x-6 gap-y-2 text-sm">
				{measure.parts.map((p, i) => (
					<li key={p.name} className="flex items-center gap-2">
						<span
							aria-hidden
							className={cn("size-2.5 shrink-0 rounded-[3px]", shades[i])}
						/>
						{p.name}
						<span className="text-soft tabular-nums">{p.value}</span>
					</li>
				))}
			</ul>
		</div>
	);
}

function Tips({ tips }: { tips: Found["tips"] }) {
	return (
		<Section title="Make it faster" count={tips.length}>
			<Card className="divide-y divide-line">
				{tips.map((t) =>
					t.provider ? (
						<ConnectionsTip key={t.id} tip={t} />
					) : (
						<div
							key={t.id}
							className="flex min-h-16 items-center gap-x-3.5 px-4 py-3"
						>
							<span className="grid size-10 shrink-0 place-items-center rounded-[23%] bg-raised text-soft">
								<Network aria-hidden className="size-4.5" />
							</span>
							<div className="min-w-0 flex-1">
								<p className="font-medium">{t.title}</p>
								<p className="text-soft text-sm">{t.line}</p>
							</div>
							{t.helps && (
								<span className="flex items-center gap-1 text-soft text-sm max-sm:hidden">
									<ArrowUpRight aria-hidden className="size-4 text-accent" />
									{t.helps}
								</span>
							)}
						</div>
					),
				)}
			</Card>
		</Section>
	);
}

/** A test can go on that another page began, so this page asks until it is done. */
function useFollowed(running: boolean) {
	const { renew } = useStore();
	useEffect(() => {
		if (!running) return;
		const timer = setInterval(() => renew("performance"), 3000);
		return () => clearInterval(timer);
	}, [running, renew]);
}

/** How fast films start, skip and arrive, and where the time goes. */
export function Performance() {
	const { show, check, timing } = useStore();
	const { apps } = useWorld();
	const now = useNow();
	const found = useAnswer("performance");
	const known = found instanceof No ? undefined : found;
	const running = timing || !!known?.running;
	useFollowed(!!known?.running && !timing);
	if (!apps.length)
		return (
			<>
				<PageHead title="Performance" line="How fast your films play" />
				<Card>
					<Empty
						icon={<Gauge />}
						title="Nothing to measure yet"
						line="Set up your server first."
					>
						<Button look="primary" asChild>
							<a href={linkTo("/setup")}>Set up</a>
						</Button>
					</Empty>
				</Card>
			</>
		);
	if (!found) return <Loading>Looking at your server</Loading>;
	if (found instanceof No)
		return (
			<Trouble
				title="Croft couldn't look at the speed"
				no={found}
				onAgain={check}
			/>
		);
	const { tested_at, film, problem, cant_test, costs, measures } = found;
	const parted = measures.filter((m) => m.parts.length);
	const line = tested_at
		? `Tested ${ago(new Date(tested_at), now)} with ${film}`
		: cant_test || "Not tested yet";
	return (
		<>
			<PageHead title="Performance" line={running ? "Testing now" : line}>
				{!cant_test && (
					<Button
						look={tested_at ? "secondary" : "primary"}
						aria-disabled={running || undefined}
						onClick={() => !running && show({ kind: "speed", costs })}
					>
						{running ? <LoaderCircle className="animate-spin" /> : <Gauge />}
						{running ? "Testing" : tested_at ? "Test again" : "Test speed"}
					</Button>
				)}
			</PageHead>

			{problem && !running && (
				<Card className="px-4 py-3">
					<p>
						<Status health="unknown">The last test gave no numbers</Status>
					</p>
					<p className="mt-0.5 break-words text-soft text-sm">{problem}</p>
				</Card>
			)}

			<div className="grid gap-3 md:grid-cols-3">
				{measures.map((m) => (
					<Tile key={m.id} measure={m} />
				))}
			</div>

			<DirectPlay plays={found.plays} />

			{found.tips.length > 0 && <Tips tips={found.tips} />}

			{parted.length > 0 && (
				<Section title="Where the time goes">
					<Card className="grid divide-line max-lg:divide-y lg:grid-cols-2 lg:divide-x">
						{parted.map((m) => (
							<Parts key={m.id} measure={m} />
						))}
					</Card>
					<div className="mt-2">
						<Saw lines={found.saw} />
					</div>
				</Section>
			)}

			<WarmUp />

			{found.speed && <SpeedSetting speed={found.speed} />}

			{found.machine.length > 0 && (
				<Section title="This server">
					<Card className="flex flex-wrap items-center gap-x-10 gap-y-4 p-5">
						<Server aria-hidden className="size-5 text-faint max-sm:hidden" />
						<dl className="contents">
							{found.machine.map((f) => (
								<div key={f.name}>
									<dt className="text-faint text-xs">{f.name}</dt>
									<dd className="font-medium">{f.value}</dd>
								</div>
							))}
						</dl>
					</Card>
				</Section>
			)}
		</>
	);
}
