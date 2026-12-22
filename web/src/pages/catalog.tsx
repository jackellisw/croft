import { ChevronLeft, CircleCheck, Eye, SearchX } from "lucide-react";
import { useState } from "react";
import { Logo } from "@/components/logo";
import { Loading, Trouble } from "@/components/trouble";
import { Button } from "@/components/ui/button";
import { Card, Empty, Group, PageHead } from "@/components/ui/card";
import { Segmented } from "@/components/ui/controls";
import { SearchField } from "@/components/ui/field";
import { Overlay } from "@/components/ui/overlay";
import { groups } from "@/lib/groups";
import { useLast } from "@/lib/hooks";
import { linkTo } from "@/lib/router";
import { useAnswer, useStore, useWorld } from "@/lib/store";
import type { CatalogApp } from "@/model";
import { type Ask, No } from "@/work";

const byHand = (app: CatalogApp) =>
	app.support === "sets up" ? "Add it yourself" : "Checks only";

/** What it takes to add an app: a plan for a stack that Croft built, or the wizard if there is none
    yet. To a stack that somebody made by hand, Croft can't add one. */
function useAdding(): ((app: CatalogApp) => Ask | "wizard") | null {
	const { scope } = useStore();
	const { apps } = useWorld();
	if (!scope || scope instanceof No) return null;
	if (!scope.chosen || !apps.length) return () => "wizard";
	const folder = scope.stacks.find((s) => s.name === scope.chosen)?.folder;
	if (!scope.built || !folder) return null;
	return (app) => ({
		kind: "setup",
		of: "",
		reads: false,
		setup: {
			folder,
			apps: [...new Set([...apps.map((a) => a.pack), app.pack])],
			typed: {},
		},
	});
}

function SetUp({ app, ask }: { app: CatalogApp; ask: Ask | "wizard" }) {
	const { show } = useStore();
	const label = `Set up ${app.name}`;
	if (ask === "wizard")
		return (
			<Button size="sm" asChild>
				<a href={linkTo("/setup")} aria-label={label}>
					Set up
				</a>
			</Button>
		);
	const { pack, name } = app;
	return (
		<Button
			size="sm"
			onClick={() => show({ kind: "plan", ask, app: { id: pack, pack, name } })}
			aria-label={label}
		>
			Set up
		</Button>
	);
}

function CatalogCard({
	app,
	ask,
	onByHand,
}: {
	app: CatalogApp;
	/** What "Set up" asks for. Without it, the person has to add the app. */
	ask?: Ask | "wizard";
	onByHand: () => void;
}) {
	// Croft knows an app by its pack here, and by its container everywhere else.
	const container = useWorld().apps.find((a) => a.pack === app.pack)?.id;
	return (
		<Card className="relative flex gap-4 p-4 max-sm:items-center sm:flex-col transition-colors has-[.covers-row]:hover:bg-raised/40">
			<div className="flex min-w-0 items-center gap-3.5 max-sm:flex-1 sm:items-start">
				<Logo app={app} className="size-12" />
				<div className="min-w-0 flex-1">
					<h3 className="font-medium">
						{app.installed && container ? (
							<a href={linkTo(`/apps/${container}`)} className="covers-row">
								{app.name}
							</a>
						) : (
							app.name
						)}
					</h3>
					<p className="text-soft text-sm">{app.what}</p>
				</div>
			</div>
			<div className="flex min-h-8 items-center justify-between gap-2 max-sm:flex-col-reverse max-sm:items-end max-sm:justify-center sm:mt-auto">
				{app.installed ? (
					<span className="flex items-center gap-1.5 text-soft text-sm">
						<CircleCheck aria-hidden className="size-3.5" />
						Installed
					</span>
				) : ask ? (
					<SetUp app={app} ask={ask} />
				) : (
					<Button
						size="sm"
						look="ghost"
						className="max-sm:-mr-3 sm:-ml-2.5"
						onClick={onByHand}
						aria-label={`${app.name}: ${byHand(app).toLowerCase()}`}
					>
						<Eye />
						{byHand(app)}
					</Button>
				)}
				{app.usual && (
					<span className="rounded-full bg-accent/14 px-2.5 py-1 font-medium text-accent text-xs">
						Best for most
					</span>
				)}
			</div>
		</Card>
	);
}

export function Catalog() {
	const { check } = useStore();
	const catalog = useAnswer("catalog");
	const adding = useAdding();
	const [search, setSearch] = useState("");
	const [which, setWhich] = useState<"all" | "new">("all");
	const [picked, setPicked] = useState<CatalogApp>();
	const about = useLast(picked);
	if (!catalog) return <Loading>Looking up the apps</Loading>;
	if (catalog instanceof No)
		return (
			<Trouble
				title="Croft couldn't list the apps"
				no={catalog}
				onAgain={check}
			/>
		);
	const found = catalog.filter(
		(a) =>
			(which === "all" || !a.installed) &&
			`${a.name} ${a.what} ${a.group}`
				.toLowerCase()
				.includes(search.trim().toLowerCase()),
	);
	return (
		<>
			<div className="flex flex-col items-start gap-3">
				<Button look="ghost" size="sm" className="-ml-2.5" asChild>
					<a href={linkTo("/apps")}>
						<ChevronLeft />
						Apps
					</a>
				</Button>
				<div className="w-full">
					<PageHead
						title="Add an app"
						line={`${catalog.length} apps that Croft knows`}
					>
						<div className="flex w-full flex-wrap gap-2">
							<Segmented
								label="Which apps"
								value={which}
								onChange={setWhich}
								options={[
									{ value: "all", label: "All" },
									{ value: "new", label: "Not installed" },
								]}
								className="max-sm:w-full"
							/>
							<SearchField
								label="Search apps"
								value={search}
								onValue={setSearch}
								className="w-60 max-sm:w-full"
							/>
						</div>
					</PageHead>
				</div>
			</div>

			{found.length ? (
				<div className="flex flex-col gap-6">
					{groups.map((group) => {
						const apps = found.filter((a) => a.group === group);
						return (
							apps.length > 0 && (
								<Group key={group} title={group}>
									<div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
										{apps.map((app) => (
											<CatalogCard
												key={app.pack}
												app={app}
												ask={
													app.support === "sets up" ? adding?.(app) : undefined
												}
												onByHand={() => setPicked(app)}
											/>
										))}
									</div>
								</Group>
							)
						);
					})}
				</div>
			) : (
				<Card>
					<Empty
						icon={<SearchX />}
						title={
							search ? `No app matches "${search}"` : "Everything is installed"
						}
						line={
							search ? "Try another name." : "There is nothing left to add."
						}
					>
						{search && (
							<Button onClick={() => setSearch("")}>Clear search</Button>
						)}
					</Empty>
				</Card>
			)}

			<Overlay
				place="middle"
				open={!!picked}
				onClose={() => setPicked(undefined)}
				title={about ? `${about.name}: ${byHand(about).toLowerCase()}` : ""}
				line={
					about?.support === "sets up"
						? "Croft adds apps only to a stack that it built."
						: "Croft can't set it up yet."
				}
				before={about && <Logo app={about} />}
				footer={
					<Button
						look="primary"
						className="ml-auto"
						onClick={() => setPicked(undefined)}
					>
						Got it
					</Button>
				}
			>
				<ol className="flex flex-col gap-3">
					{[
						"Install it yourself",
						"Press Check now",
						"Croft finds it and checks it from then on",
					].map((step, i) => (
						<li key={step} className="flex items-center gap-3">
							<span className="grid size-6 place-items-center rounded-full bg-raised font-medium text-soft text-xs">
								{i + 1}
							</span>
							{step}
						</li>
					))}
				</ol>
			</Overlay>
		</>
	);
}
