import {
	Clock,
	Gauge,
	HardDrive,
	History,
	House,
	Inbox,
	LayoutGrid,
	LoaderCircle,
	type LucideIcon,
	Plus,
	RefreshCw,
	Settings,
} from "lucide-react";
import type { ReactNode } from "react";
import { useNow } from "@/lib/hooks";
import { go, linkTo, useRoute } from "@/lib/router";
import { useAnswer, useNames, useStore, useWorld } from "@/lib/store";
import { cn } from "@/lib/utils";
import type { Picture } from "@/model";
import { ago } from "@/words";
import { No } from "@/work";
import { Logo } from "./logo";
import { Mark } from "./mark";
import { StatusIcon } from "./status";
import { waitOf } from "./steps";
import { Button } from "./ui/button";
import { Card } from "./ui/card";

const pages: { path: string; name: string; Icon: LucideIcon }[] = [
	{ path: "/", name: "Home", Icon: House },
	{ path: "/apps", name: "Apps", Icon: LayoutGrid },
	{ path: "/requests", name: "Requests", Icon: Inbox },
	{ path: "/storage", name: "Storage", Icon: HardDrive },
	{ path: "/performance", name: "Performance", Icon: Gauge },
	{ path: "/activity", name: "Activity", Icon: History },
	{ path: "/settings", name: "Settings", Icon: Settings },
];

/** A phone has no room for all of them. Settings leads to the rest. */
const onPhone = pages.filter((p) => p.path !== "/performance");

function useIsHere() {
	const { path } = useRoute();
	return (page: string) =>
		page === "/" ? path === "/" : path === page || path.startsWith(`${page}/`);
}

function Sidebar() {
	const world = useWorld();
	const updates = useAnswer("updates");
	const { path } = useRoute();
	const isHere = useIsHere();
	const counts: Record<string, number> = {
		"/": world.problems.length,
		"/apps":
			updates instanceof No ? 0 : (updates ?? []).filter((u) => u.newer).length,
	};
	return (
		<div className="shrink-0 border-line border-r bg-side max-md:hidden md:w-56 xl:w-60">
			<div className="sticky top-0 flex h-dvh flex-col overflow-y-auto p-3">
				<nav aria-label="Main" className="flex flex-col gap-0.5">
					<a
						href={linkTo("/")}
						className="mb-4 flex h-9 items-center gap-2.5 rounded-control px-2 font-semibold text-lg tracking-tight"
					>
						<Mark className="size-6" />
						Croft
					</a>
					{pages.map(({ path: page, name, Icon }) => (
						<a
							key={page}
							href={linkTo(page)}
							aria-current={isHere(page) ? "page" : undefined}
							className="flex h-8.5 items-center gap-2.5 rounded-control px-2.5 font-medium text-soft transition-colors hover:bg-raised/70 hover:text-ink aria-[current]:bg-raised aria-[current]:text-ink"
						>
							<Icon aria-hidden className="size-4" />
							{name}
							{!!counts[page] && (
								<span className="ml-auto text-faint text-xs tabular-nums">
									{counts[page]}
									<span className="sr-only">
										{page === "/" ? " to look at" : " updates"}
									</span>
								</span>
							)}
						</a>
					))}
				</nav>
				{world.apps.length > 0 && (
					<nav aria-label="Your apps" className="mt-6">
						<div className="mb-1 flex h-7 items-center justify-between pl-2.5">
							<span className="font-medium text-faint text-xs">Your apps</span>
							<Button look="ghost" size="icon" className="size-7" asChild>
								<a
									href={linkTo("/apps/add")}
									aria-label="Add an app"
									title="Add an app"
								>
									<Plus />
								</a>
							</Button>
						</div>
						{world.apps.map((app) => (
							<a
								key={app.id}
								href={linkTo(`/apps/${app.id}`)}
								aria-current={path === `/apps/${app.id}` ? "page" : undefined}
								className="flex h-8 items-center gap-2.5 rounded-control px-2.5 text-soft transition-colors hover:bg-raised/70 hover:text-ink aria-[current]:bg-raised aria-[current]:text-ink"
							>
								<Logo app={app} className="size-5" />
								<span className="truncate">{app.name}</span>
								{app.health !== "ok" && (
									<StatusIcon
										health={app.health}
										className="ml-auto size-3.5"
									/>
								)}
							</a>
						))}
					</nav>
				)}
			</div>
		</div>
	);
}

const gist = ({ headline, problems, apps }: Picture) =>
	JSON.stringify([headline, problems, apps]);

function TopBar() {
	const { scope, picture, checking, check, say } = useStore();
	const world = useWorld();
	const now = useNow();
	const looks = scope && !(scope instanceof No) && scope.chosen !== "";
	const checkNow = async () => {
		if (checking) return; // The button keeps the keyboard's place, so it isn't disabled.
		const found = await check();
		if (!found || found instanceof No) return;
		const same = gist(found) === gist(world);
		say(
			`Checked ${found.apps.length} apps. ${same ? "Nothing changed." : `${found.headline}.`}`,
		);
	};
	return (
		<header className="sticky top-0 z-30 flex h-14 items-center gap-3 border-line border-b bg-canvas/90 px-4 backdrop-blur-md md:px-8">
			<a
				href={linkTo("/")}
				className="flex min-w-0 items-center gap-2 rounded-control max-md:min-h-11"
			>
				<Mark className="size-6 md:hidden" />
				<StatusIcon health={world.health} className="max-md:hidden" />
				<span className="truncate font-medium">{world.server}</span>
			</a>
			{looks && (
				<div className="ml-auto flex items-center gap-3">
					{picture && !(picture instanceof No) && (
						<span className="text-faint text-sm max-sm:hidden">
							Checked {ago(new Date(picture.checked_at), now)}
						</span>
					)}
					<Button
						size="sm"
						onClick={checkNow}
						aria-disabled={checking || undefined}
					>
						<RefreshCw className={cn(checking && "animate-spin")} />
						{checking ? "Checking" : "Check now"}
					</Button>
				</div>
			)}
		</header>
	);
}

/** The way back to a change that goes on without the page. */
function Working() {
	const { job, open, show } = useStore();
	const named = useNames();
	const { apps } = useWorld();
	if (!job?.running || open?.kind === "plan" || open?.kind === "job")
		return null;
	const wait = job.waiting && job.steps.find((s) => s.state === "now");
	return (
		<Card className="flex items-center gap-3.5 py-2.5 pr-3 pl-4">
			{wait ? (
				<Clock aria-hidden className="size-5 shrink-0 text-soft" />
			) : (
				<LoaderCircle
					aria-hidden
					className="size-5 shrink-0 animate-spin text-accent"
				/>
			)}
			<div className="min-w-0 flex-1">
				<p className="font-medium">
					{wait ? waitOf(wait) : "Croft is changing something"}
				</p>
				<p className="truncate text-soft text-sm">
					{wait ? "Your apps are running already" : named(job.title)}
				</p>
			</div>
			<Button
				size="sm"
				onClick={() =>
					job.kind === "setup" && !apps.length
						? go("/setup")
						: show({ kind: "job" })
				}
			>
				See progress
			</Button>
		</Card>
	);
}

function BottomBar() {
	const isHere = useIsHere();
	return (
		<nav
			aria-label="Main"
			className="sticky bottom-0 z-30 grid grid-cols-6 border-line border-t bg-side/95 px-1 pb-[env(safe-area-inset-bottom)] backdrop-blur-md md:hidden"
		>
			{onPhone.map(({ path, name, Icon }) => (
				<a
					key={path}
					href={linkTo(path)}
					aria-current={isHere(path) ? "page" : undefined}
					className="flex h-14 flex-col items-center justify-center gap-1 font-medium text-[0.6875rem] text-soft aria-[current]:text-accent"
				>
					<Icon aria-hidden className="size-5" />
					{name}
				</a>
			))}
		</nav>
	);
}

export function Shell({ children }: { children: ReactNode }) {
	return (
		<div className="flex min-h-dvh">
			<Sidebar />
			<div className="flex min-w-0 flex-1 flex-col">
				<TopBar />
				<main className="mx-auto flex w-full max-w-[96rem] flex-1 flex-col gap-8 px-4 py-6 md:px-8 md:py-8">
					<Working />
					{children}
				</main>
				<BottomBar />
			</div>
		</div>
	);
}
