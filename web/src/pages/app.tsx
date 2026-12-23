import {
	ArrowUpRight,
	ChevronLeft,
	ChevronRight,
	Folder,
	HardDrive,
	KeyRound,
	Link2,
	type LucideIcon,
	MessageSquareWarning,
	PackageX,
	Play,
	Power,
	RotateCw,
	Trash2,
} from "lucide-react";
import { Collapsible } from "radix-ui";
import { LinkMap, linksOf } from "@/components/link-map";
import { Logo } from "@/components/logo";
import { OpenAtHome } from "@/components/open-home";
import { OwnerRow } from "@/components/owner";
import { ProblemList } from "@/components/problems";
import { Status, StatusIcon } from "@/components/status";
import { TryAnother } from "@/components/try-rows";
import { Button } from "@/components/ui/button";
import { Card, Empty, Section } from "@/components/ui/card";
import { newOf, updateOf } from "@/components/updates";
import { linkTo } from "@/lib/router";
import { useAnswer, usePage, useStore, useWorld } from "@/lib/store";
import type { Check, Topic } from "@/model";
import { No } from "@/work";

const topics: { topic: Topic; Icon: LucideIcon }[] = [
	{ topic: "Running", Icon: Power },
	{ topic: "Connections", Icon: Link2 },
	{ topic: "Accounts", Icon: KeyRound },
	{ topic: "Storage", Icon: HardDrive },
	{ topic: "Playback", Icon: Play },
	{ topic: "Reports", Icon: MessageSquareWarning },
];

function CheckRow({ check }: { check: Check }) {
	const line = (
		<>
			<StatusIcon health={check.health} />
			<span className="min-w-0 flex-1 break-words text-left">{check.say}</span>
		</>
	);
	if (!check.saw.length)
		return (
			<li className="flex min-h-10 items-center gap-3 px-4 py-2">{line}</li>
		);
	return (
		<Collapsible.Root asChild>
			<li>
				<Collapsible.Trigger className="group flex min-h-10 w-full items-center gap-3 px-4 py-2 transition-colors hover:bg-raised/50 max-md:min-h-11">
					{line}
					<ChevronRight
						aria-label="What Croft saw"
						className="size-4 text-faint transition-transform group-data-[state=open]:rotate-90"
					/>
				</Collapsible.Trigger>
				<Collapsible.Content>
					<ul className="mr-4 mb-3 ml-11 break-words rounded-control border border-line bg-canvas px-3 py-2 font-mono text-soft text-xs">
						{check.saw.map((line) => (
							<li key={line}>{line}</li>
						))}
					</ul>
				</Collapsible.Content>
			</li>
		</Collapsible.Root>
	);
}

function Checks({ checks }: { checks: Check[] }) {
	const good = checks.filter((k) => k.health === "ok").length;
	return (
		<Section
			title="Checks"
			action={
				<span className="text-faint text-sm tabular-nums">{`${good} of ${checks.length} passed`}</span>
			}
		>
			<Card className="divide-y divide-line overflow-hidden">
				{topics.map(({ topic, Icon }) => {
					const own = checks.filter((k) => k.topic === topic);
					return (
						own.length > 0 && (
							<div
								key={topic}
								className="grid sm:grid-cols-[10rem_minmax(0,1fr)]"
							>
								<h3 className="flex h-10 items-center gap-2.5 px-4 font-medium text-soft text-sm max-sm:-mb-2 sm:mt-1">
									<Icon aria-hidden className="size-4 text-faint" />
									{topic}
								</h3>
								<ul className="py-1 sm:border-line sm:border-l">
									{own.map((check) => (
										<CheckRow key={check.id} check={check} />
									))}
								</ul>
							</div>
						)
					);
				})}
			</Card>
		</Section>
	);
}

export function AppPage({ id }: { id: string }) {
	const page = usePage();
	const { scope, show } = useStore();
	const world = useWorld();
	const updates = useAnswer("updates");
	const app = world.apps.find((a) => a.id === id);
	if (!app)
		return (
			<Card>
				<Empty
					icon={<PackageX />}
					title="This app isn't installed"
					line="You can set it up from the catalogue."
				>
					<Button look="primary" asChild>
						<a href={linkTo("/apps/add")}>Browse all apps</a>
					</Button>
				</Empty>
			</Card>
		);
	const news =
		updates instanceof No
			? undefined
			: updates?.find((u) => u.container === id);
	const update = news?.newer ? news : undefined;
	const address = page(app.port);
	const problems = world.problems.filter((p) => p.apps.includes(id));
	const { from, to } = linksOf(app, world.apps);
	return (
		<>
			<div className="flex flex-col items-start gap-3">
				<Button look="ghost" size="sm" className="-ml-2.5" asChild>
					<a href={linkTo("/apps")}>
						<ChevronLeft />
						Apps
					</a>
				</Button>
				<header className="flex w-full flex-wrap items-center gap-x-4 gap-y-4">
					<Logo app={app} className="size-16" />
					<div className="min-w-0 flex-1 basis-48">
						<h1 className="font-semibold text-2xl tracking-tight">
							{app.name}
						</h1>
						<div className="flex flex-wrap items-center gap-x-3 text-soft">
							<Status health={app.health} className="text-base">
								{app.line}
							</Status>
							<span className="text-faint max-sm:hidden">{app.what}</span>
						</div>
					</div>
					<div className="flex flex-wrap gap-2 max-sm:w-full max-sm:*:flex-1">
						{scope && !(scope instanceof No) && scope.built && (
							<Button
								look="ghost"
								onClick={() =>
									show({
										kind: "plan",
										ask: { kind: "remove", of: app.id, reads: false },
										app,
									})
								}
							>
								<Trash2 />
								Remove
							</Button>
						)}
						{app.can_restart && (
							<Button
								onClick={() =>
									show({
										kind: "plan",
										ask: { kind: "restart", of: app.id, reads: false },
										app,
									})
								}
							>
								<RotateCw />
								Restart
							</Button>
						)}
						{address && (
							<Button look={update ? "secondary" : "primary"} asChild>
								<a href={address} target="_blank" rel="noreferrer">
									Open
									<ArrowUpRight />
								</a>
							</Button>
						)}
						{update && (
							<Button
								look="primary"
								onClick={() =>
									show({ kind: "plan", ask: updateOf(update), app })
								}
							>
								{newOf(update) ? `Update to ${newOf(update)}` : "Update"}
							</Button>
						)}
					</div>
				</header>
			</div>

			<div className="grid items-start gap-x-6 gap-y-8 xl:grid-cols-12">
				<div className="flex min-w-0 flex-col gap-8 xl:col-span-7">
					{problems.length > 0 && (
						<Section title="Needs you">
							<ProblemList problems={problems} quiet />
						</Section>
					)}
					<OwnerRow container={app.id} />
					<OpenAtHome key={app.id} app={app} />
					<Checks checks={app.checks} />
				</div>
				<div className="grid min-w-0 items-start gap-x-6 gap-y-8 max-xl:md:grid-cols-2 xl:col-span-5">
					{from.length + to.length > 0 && (
						<Section title="Works with" className="max-xl:md:col-span-2">
							<Card className="overflow-hidden px-4 py-5">
								<LinkMap app={app} from={from} to={to} />
							</Card>
						</Section>
					)}
					{app.group === "Watch" && <TryAnother container={app.id} />}
					{app.folders.length > 0 && (
						<Section title="Folders">
							<Card className="divide-y divide-line">
								{app.folders.map((f) => (
									<div
										key={f.path}
										className="flex items-center gap-3 px-4 py-3"
									>
										<Folder
											aria-hidden
											className="size-4 shrink-0 text-faint"
										/>
										<div className="min-w-0">
											<p className="font-medium">{f.what}</p>
											<p className="break-all font-mono text-soft text-xs">
												{f.path}
											</p>
										</div>
									</div>
								))}
							</Card>
						</Section>
					)}
					<Section title="About">
						<Card>
							<dl className="divide-y divide-line">
								<div className="flex justify-between gap-4 px-4 py-3">
									<dt className="text-soft">Version</dt>
									<dd className="tabular-nums">{app.version || "Not known"}</dd>
								</div>
								{address && (
									<div className="flex justify-between gap-4 px-4 py-3">
										<dt className="text-soft">Address</dt>
										<dd>{address.replace("http://", "")}</dd>
									</div>
								)}
								{news?.why && (
									<div className="px-4 py-3">
										<dt className="text-soft">Updates</dt>
										<dd className="mt-1 break-words">{news.why}</dd>
									</div>
								)}
							</dl>
						</Card>
					</Section>
				</div>
			</div>
		</>
	);
}
