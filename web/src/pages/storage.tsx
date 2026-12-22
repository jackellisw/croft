import { CloudDownload, Folder as FolderIcon, HardDrive } from "lucide-react";
import { CopyLine } from "@/components/copy-line";
import { DiskBar } from "@/components/disk";
import { ListDetail, PickRow } from "@/components/list-detail";
import { Logo, LogoRow } from "@/components/logo";
import { Status } from "@/components/status";
import { Loading, Trouble } from "@/components/trouble";
import { Card, Empty, PageHead } from "@/components/ui/card";
import { linkTo } from "@/lib/router";
import { useAnswer, useApp, useStore, useWorld } from "@/lib/store";
import { cn } from "@/lib/utils";
import type { Storage as Found } from "@/model";
import { size } from "@/words";
import { No } from "@/work";

type Disk = Found["disks"][number];
type Folder = Found["folders"][number];

function DiskCard({ disk, alone }: { disk: Disk; alone: boolean }) {
	const { free, used, path } = disk;
	return (
		<Card className="p-5 sm:p-6">
			<div className="flex flex-wrap items-baseline justify-between gap-x-4">
				<h2 className="font-semibold text-xl tabular-nums tracking-tight">
					{size(free)} free
				</h2>
				<p className="text-soft tabular-nums">
					{size(used)} used of {size(used + free)}
				</p>
			</div>
			<DiskBar disk={disk} className="mt-4 h-3" />
			<ul className="mt-4 flex flex-wrap gap-x-6 gap-y-2 text-sm">
				{[
					{ name: "Used", n: used, look: "bg-accent" },
					{
						name: "Free",
						n: free,
						look: "bg-raised shadow-[inset_0_0_0_1px_var(--line-strong)]",
					},
				].map(({ name, n, look }) => (
					<li key={name} className="flex items-center gap-2">
						<span aria-hidden className={cn("size-2.5 rounded-[3px]", look)} />
						{name}
						<span className="text-soft tabular-nums">{size(n)}</span>
					</li>
				))}
				{!alone && (
					<li className="ml-auto break-all font-mono text-soft text-xs">
						{path}
					</li>
				)}
			</ul>
		</Card>
	);
}

function FolderDetail({ folder, disks }: { folder: Folder; disks: Disk[] }) {
	const { apps } = useWorld();
	const nameOf = useApp();
	const disk = disks.find((d) => d.path === folder.disk);
	return (
		<div className="flex flex-col gap-6">
			<CopyLine text={folder.path} what="path" />
			{(disk || !folder.disk) && (
				<div>
					<p className="font-semibold text-lg tabular-nums">
						{disk ? `${size(disk.free)} free` : "No space used"}
					</p>
					<p className="text-soft text-sm">
						{disk ? "On the disk it shares" : "Films play without a copy here"}
					</p>
					{disk ? (
						<DiskBar disk={disk} className="mt-3 h-2" />
					) : (
						<div
							aria-hidden
							className="stripes mt-3 h-2 rounded-full bg-raised"
						/>
					)}
				</div>
			)}
			{folder.apps.length > 0 && (
				<section>
					<h3 className="mb-1 font-medium text-soft text-sm">Used by</h3>
					<ul className="-mx-2">
						{folder.apps.map(nameOf).map((app) => (
							<li key={app.id}>
								<a
									href={linkTo(`/apps/${app.id}`)}
									className="flex min-h-12 items-center gap-3 rounded-control px-2 py-1.5 transition-colors hover:bg-raised/60"
								>
									<Logo app={app} className="size-8" />
									<span className="flex-1 font-medium">{app.name}</span>
									<span className="text-right text-soft text-sm">
										{apps.find((a) => a.id === app.id)?.what}
									</span>
								</a>
							</li>
						))}
					</ul>
				</section>
			)}
		</div>
	);
}

const head = <PageHead title="Storage" line="Where your films live" />;

export function Storage() {
	const { check } = useStore();
	const nameOf = useApp();
	const found = useAnswer("storage");
	if (!found) return <Loading>Looking at your disks</Loading>;
	if (found instanceof No)
		return (
			<Trouble
				title="Croft couldn't look at your disks"
				no={found}
				onAgain={check}
			/>
		);
	const { disks, folders } = found;
	return (
		<>
			{head}
			{disks.map((disk) => (
				<DiskCard key={disk.path} disk={disk} alone={disks.length === 1} />
			))}
			{folders.length ? (
				<ListDetail
					page="/storage"
					items={folders}
					idOf={(f) => f.path}
					titleOf={(f) => f.name}
					detail={(f) => <FolderDetail folder={f} disks={disks} />}
					list={(picked) => (
						<Card className="flex flex-col gap-0.5 p-1">
							{folders.map((f) => (
								<PickRow
									key={f.path}
									page="/storage"
									id={f.path}
									picked={f === picked}
								>
									<span className="grid size-10 shrink-0 place-items-center rounded-control bg-raised text-soft">
										{f.disk ? (
											<FolderIcon aria-hidden className="size-5" />
										) : (
											<CloudDownload aria-hidden className="size-5" />
										)}
									</span>
									<span className="min-w-0 flex-1">
										<span className="block font-medium">{f.name}</span>
										<Status health={f.health}>{f.line}</Status>
									</span>
									<LogoRow
										apps={f.apps.map(nameOf)}
										className="shrink-0 max-xl:hidden"
									/>
								</PickRow>
							))}
						</Card>
					)}
				/>
			) : (
				<Card>
					<Empty
						icon={<HardDrive />}
						title="No folders yet"
						line="Setting up makes them for you."
					/>
				</Card>
			)}
		</>
	);
}
