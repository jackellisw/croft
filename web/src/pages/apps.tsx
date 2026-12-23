import { ArrowUpRight, Plus, SearchX } from "lucide-react";
import { useState } from "react";
import { Logo } from "@/components/logo";
import { Status } from "@/components/status";
import { Button } from "@/components/ui/button";
import { Card, Empty, Group, PageHead, Section } from "@/components/ui/card";
import { Segmented } from "@/components/ui/controls";
import { SearchField } from "@/components/ui/field";
import { UpdateList } from "@/components/updates";
import { groups } from "@/lib/groups";
import { linkTo } from "@/lib/router";
import { useAnswer, usePage, useWorld } from "@/lib/store";
import type { App } from "@/model";
import { No } from "@/work";

function AppRow({ app }: { app: App }) {
	const href = usePage()(app.port);
	return (
		<div className="relative grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-3.5 px-4 py-3 transition-colors hover:bg-raised/40 sm:grid-cols-[auto_minmax(0,5fr)_minmax(0,4fr)_5.5rem] xl:grid-cols-[auto_minmax(0,5fr)_minmax(0,4fr)_minmax(0,2fr)_5.5rem]">
			<Logo app={app} />
			<div className="min-w-0">
				<a href={linkTo(`/apps/${app.id}`)} className="covers-row font-medium">
					{app.name}
				</a>
				<p className="truncate text-soft text-sm max-sm:hidden">{app.what}</p>
				<Status health={app.health} className="flex sm:hidden">
					{app.line}
				</Status>
			</div>
			<Status health={app.health} className="max-sm:hidden">
				{app.line}
			</Status>
			<span className="truncate text-faint text-sm tabular-nums max-xl:hidden">
				{app.version.split(".").slice(0, 3).join(".")}
			</span>
			{href ? (
				<Button size="sm" asChild className="relative z-1 justify-self-end">
					<a
						href={href}
						target="_blank"
						rel="noreferrer"
						aria-label={`Open ${app.name}`}
					>
						Open
						<ArrowUpRight />
					</a>
				</Button>
			) : (
				<span className="justify-self-end pr-3 text-faint text-sm">
					{app.port ? "Server only" : "No page"}
				</span>
			)}
		</div>
	);
}

export function Apps() {
	const world = useWorld();
	const all = useAnswer("updates");
	const [search, setSearch] = useState("");
	const [which, setWhich] = useState<"all" | "look">("all");
	const troubled = world.apps.filter((a) => a.health !== "ok");
	const found = (which === "all" ? world.apps : troubled).filter((a) =>
		`${a.name} ${a.what} ${a.group}`
			.toLowerCase()
			.includes(search.trim().toLowerCase()),
	);
	const filtered = search !== "" || which !== "all";
	const updates = all instanceof No || !all ? [] : all.filter((u) => u.newer);
	const news = !all
		? ", looking for updates"
		: all instanceof No
			? ", couldn't look for updates"
			: updates.length
				? ""
				: ", no updates found";
	return (
		<>
			<PageHead title="Apps" line={`${world.apps.length} installed${news}`}>
				<Segmented
					label="Which apps"
					value={which}
					onChange={setWhich}
					options={[
						{ value: "all", label: "All" },
						{
							value: "look",
							label: (
								<>
									Needs a look
									<span className="text-faint tabular-nums">
										{troubled.length}
									</span>
								</>
							),
						},
					]}
					className="max-sm:order-1 max-sm:w-full"
				/>
				<SearchField
					label="Search apps"
					value={search}
					onValue={setSearch}
					className="w-60 max-sm:w-0 max-sm:flex-1"
				/>
				<Button look="primary" asChild>
					<a href={linkTo("/apps/add")}>
						<Plus />
						Add an app
					</a>
				</Button>
			</PageHead>

			{updates.length > 0 && !filtered && (
				<Section title="Updates" count={updates.length}>
					<UpdateList updates={updates} />
				</Section>
			)}

			{found.length ? (
				<div className="flex flex-col gap-4">
					{groups.map((group) => {
						const apps = found.filter((a) => a.group === group);
						return (
							apps.length > 0 && (
								<Group key={group} title={group}>
									<Card className="divide-y divide-line overflow-hidden">
										{apps.map((app) => (
											<AppRow key={app.id} app={app} />
										))}
									</Card>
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
							search
								? `No app matches "${search}"`
								: filtered
									? "Nothing needs a look"
									: "No apps yet"
						}
						line={
							search
								? "Look in the catalogue."
								: filtered
									? "Croft checked all of them."
									: "Set one up to start."
						}
					>
						<Button asChild>
							<a href={linkTo("/apps/add")}>Browse all apps</a>
						</Button>
					</Empty>
				</Card>
			)}

			{!filtered && world.others.length > 0 && (
				<Group title="Also here" line="Never touched by Croft">
					<ul className="flex flex-wrap gap-2 py-3">
						{world.others.map((name) => (
							<li key={name}>
								<Status
									health="unknown"
									className="h-8 rounded-full border border-line px-3"
								>
									{name}
								</Status>
							</li>
						))}
					</ul>
				</Group>
			)}
		</>
	);
}
