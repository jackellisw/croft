import { ArrowUpRight, Plus } from "lucide-react";
import { DiskBar } from "@/components/disk";
import { ResultIcon } from "@/components/event";
import { Logo } from "@/components/logo";
import { Mark } from "@/components/mark";
import { MoveRow } from "@/components/move-row";
import { OwnerRow } from "@/components/owner";
import { ProblemList } from "@/components/problems";
import { Status, StatusIcon, states } from "@/components/status";
import { Track } from "@/components/track";
import { Trying } from "@/components/try-rows";
import { Button } from "@/components/ui/button";
import { Card, Section } from "@/components/ui/card";
import { UpdateList } from "@/components/updates";
import { useNow } from "@/lib/hooks";
import { linkTo } from "@/lib/router";
import {
	useAnswer,
	useApp,
	useNames,
	usePage,
	useStore,
	useWorld,
} from "@/lib/store";
import { cn } from "@/lib/utils";
import type { App, Health, Route } from "@/model";
import { size, when } from "@/words";
import { No } from "@/work";
import { Welcome } from "./welcome";

const halo: Record<Health, string> = {
	ok: "bg-ok/12",
	warning: "bg-warn/12",
	broken: "bg-bad/14",
	unknown: "bg-raised",
};

function Headline() {
	const world = useWorld();
	const count = world.apps.length;
	const tally = (["ok", "warning", "broken", "unknown"] as const).map(
		(health) => ({
			health,
			n: world.apps.filter((a) => a.health === health).length,
		}),
	);
	return (
		<header className="flex flex-wrap items-center gap-x-4 gap-y-4">
			<span
				className={cn(
					"grid size-12 shrink-0 place-items-center rounded-card",
					halo[world.health],
				)}
			>
				<StatusIcon health={world.health} className="size-6" />
			</span>
			<div className="min-w-0 flex-1 basis-60">
				<h1 className="font-semibold text-2xl tracking-tight">
					{world.headline}
				</h1>
				<p className="mt-0.5 text-soft">
					{count} {count === 1 ? "app" : "apps"} on this server
				</p>
			</div>
			<ul className="flex gap-5 max-sm:w-full" aria-label="Apps by status">
				{tally.map(
					({ health, n }) =>
						n > 0 &&
						n < count && (
							<li key={health} className="flex flex-col">
								<span className="font-semibold text-xl tabular-nums tracking-tight">
									{n}
								</span>
								<Status health={health}>{states[health].word}</Status>
							</li>
						),
				)}
			</ul>
		</header>
	);
}

function AppTile({ app }: { app: App }) {
	const href = usePage()(app.port);
	return (
		<Card className="group relative flex flex-col p-3.5 transition-colors hover:border-line-strong hover:bg-raised/50">
			<Logo app={app} className="size-11" />
			<a
				href={linkTo(`/apps/${app.id}`)}
				className="covers-row mt-3 font-medium"
			>
				{app.name}
			</a>
			<Status health={app.health} className="mt-0.5 items-start [&>svg]:mt-0.5">
				{app.line}
			</Status>
			{href && (
				<Button
					look="ghost"
					size="icon"
					asChild
					className="absolute top-2 right-2 max-md:top-0.5 max-md:right-0.5"
				>
					<a
						href={href}
						target="_blank"
						rel="noreferrer"
						aria-label={`Open ${app.name}`}
						title={`Open ${app.name}`}
					>
						<ArrowUpRight />
					</a>
				</Button>
			)}
		</Card>
	);
}

function RouteRow({ route }: { route: Route }) {
	const { show } = useStore();
	const nameOf = useApp();
	return (
		<div className="px-4 pt-3.5 pb-5 sm:px-5">
			<div className="mb-4 flex min-h-8 flex-wrap items-center justify-between gap-x-3">
				<h3 className="font-medium">{route.name}</h3>
				{route.test ? (
					<Button
						size="sm"
						onClick={() => show({ kind: "test", route: route.id })}
					>
						Test playback
					</Button>
				) : (
					<Status health={route.health}>{route.line}</Status>
				)}
			</div>
			<Track
				stops={route.stops.map((s) => ({ ...s, apps: s.apps.map(nameOf) }))}
			/>
		</div>
	);
}

/** What stands in a small card when Croft couldn't find out. */
const Unsure = ({ children }: { children: string }) => (
	<Card className="p-4">
		<Status health="unknown">{children}</Status>
	</Card>
);

function RecentActivity() {
	const named = useNames();
	const events = useAnswer("activity");
	const nameOf = useApp();
	const now = useNow();
	if (!events) return null;
	return (
		<Section
			title="Activity"
			action={
				<Button look="ghost" size="sm" asChild>
					<a href={linkTo("/activity")}>See all</a>
				</Button>
			}
		>
			{events instanceof No ? (
				<Unsure>Croft couldn't read its history</Unsure>
			) : (
				<Card className="divide-y divide-line overflow-hidden">
					{events.slice(0, 3).map((e) => (
						<a
							key={e.id}
							href={linkTo("/activity", String(e.id))}
							className="flex min-h-15 items-center gap-3 px-4 py-2 transition-colors hover:bg-raised/50"
						>
							{e.app ? (
								<Logo
									app={{ ...nameOf(e.app), pack: e.pack }}
									className="size-9"
								/>
							) : (
								<Mark className="size-9" />
							)}
							<span className="min-w-0 flex-1">
								<span className="block truncate font-medium">
									{named(e.title)}
								</span>
								<span className="flex items-center gap-1.5 text-soft text-sm">
									<ResultIcon result={e.result} className="size-3.5" />
									{when(new Date(e.started), now)}
								</span>
							</span>
						</a>
					))}
					{!events.length && (
						<p className="px-4 py-3 text-soft">Nothing changed yet</p>
					)}
				</Card>
			)}
		</Section>
	);
}

function StorageCard() {
	const storage = useAnswer("storage");
	if (!storage) return null;
	if (storage instanceof No)
		return (
			<Section title="Storage">
				<Unsure>Croft couldn't look at your disks</Unsure>
			</Section>
		);
	const { disks } = storage;
	if (!disks.length) return null;
	return (
		<Section title="Storage">
			<Card className="relative flex flex-col gap-4 p-4 transition-colors hover:bg-raised/50">
				{disks.map((disk, i) => (
					<div key={disk.path}>
						<div className="mb-3 flex items-baseline justify-between gap-3 tabular-nums">
							{i === 0 ? (
								<a href={linkTo("/storage")} className="covers-row font-medium">
									{size(disk.free)} free
								</a>
							) : (
								<span className="font-medium">{size(disk.free)} free</span>
							)}
							<span className="text-soft text-sm">
								of {size(disk.used + disk.free)}
							</span>
						</div>
						<DiskBar disk={disk} className="h-2" />
					</div>
				))}
			</Card>
		</Section>
	);
}

/** On a phone, the apps come before their updates. */
export function Home() {
	const world = useWorld();
	const found = useAnswer("updates");
	if (!world.apps.length) return <Welcome />;
	const { problems } = world;
	const updates =
		found instanceof No || !found ? [] : found.filter((u) => u.newer);
	const both = problems.length > 0 && updates.length > 0;
	return (
		<>
			<Headline />
			<Trying />
			<OwnerRow />
			<div className="grid grid-cols-1 gap-x-6 gap-y-8 xl:grid-cols-12">
				{problems.length > 0 && (
					<Section
						title="Needs you"
						count={problems.length}
						className={both ? "xl:col-span-8" : "xl:col-span-12"}
					>
						<ProblemList problems={problems} />
					</Section>
				)}
				{updates.length > 0 && (
					<Section
						title="Updates"
						count={updates.length}
						className={cn(
							"max-md:order-1",
							both ? "xl:col-span-4" : "xl:col-span-12",
						)}
					>
						<UpdateList updates={updates} column={both} />
					</Section>
				)}
				<Section
					title="Apps"
					count={world.apps.length}
					className="@container xl:col-span-12"
				>
					<div className="grid grid-cols-2 gap-3 @2xl:grid-cols-5">
						{world.apps.map((app) => (
							<AppTile key={app.id} app={app} />
						))}
						<a
							href={linkTo("/apps/add")}
							className="flex min-h-32 flex-col items-center justify-center gap-2 rounded-card border border-line font-medium text-soft transition-colors hover:border-line-strong hover:bg-raised/50 hover:text-ink"
						>
							<Plus aria-hidden className="size-5" />
							Add an app
						</a>
					</div>
				</Section>
				<MoveRow className="max-md:order-1 xl:col-span-12" />
				<Section
					title="How films reach your TV"
					className="max-md:order-1 xl:col-span-8"
				>
					<Card className="flex-1 divide-y divide-line">
						{world.routes.map((r) => (
							<RouteRow key={r.id} route={r} />
						))}
					</Card>
				</Section>
				<div className="grid grid-cols-1 content-start gap-x-6 gap-y-8 max-md:order-1 md:max-xl:grid-cols-2 xl:col-span-4">
					<RecentActivity />
					<StorageCard />
				</div>
			</div>
		</>
	);
}
