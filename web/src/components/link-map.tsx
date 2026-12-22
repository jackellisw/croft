import { linkTo } from "@/lib/router";
import { cn } from "@/lib/utils";
import type { App, Health } from "@/model";
import { Logo } from "./logo";
import { StatusIcon } from "./status";

type Link = { app: App; health: Health };

const row = 52;

/** Which apps this one talks to, in both directions. */
export function linksOf(app: App, apps: App[]) {
	const others = apps.filter((a) => a.id !== app.id);
	const to = others.flatMap((a): Link[] =>
		app.links
			.filter((l) => l.to === a.id)
			.map(({ health }) => ({ app: a, health })),
	);
	const from = others.flatMap((a): Link[] =>
		a.links
			.filter((l) => l.to === app.id && !to.some((o) => o.app === a))
			.map(({ health }) => ({ app: a, health })),
	);
	return { from, to };
}

const stroke: Record<Health, string> = {
	ok: "stroke-ok/70",
	warning: "stroke-warn/70",
	broken: "stroke-bad",
	unknown: "stroke-faint/70 [stroke-dasharray:4_4]",
};

function Lines({
	links,
	height,
	flip,
}: {
	links: Link[];
	height: number;
	flip?: boolean;
}) {
	const top = (height - links.length * row) / 2 + row / 2;
	return (
		<svg
			aria-hidden
			viewBox={`0 0 100 ${height}`}
			preserveAspectRatio="none"
			className={cn("h-full w-full", flip && "-scale-x-100")}
		>
			{links.map((l, i) => (
				<path
					key={l.app.id}
					d={`M0 ${height / 2} C 55 ${height / 2}, 45 ${top + i * row}, 100 ${top + i * row}`}
					vectorEffect="non-scaling-stroke"
					className={cn("fill-none stroke-2", stroke[l.health])}
				/>
			))}
		</svg>
	);
}

function Side({
	links,
	title,
	left,
}: {
	links: Link[];
	title: string;
	left?: boolean;
}) {
	return (
		<ul aria-label={title} className="flex flex-col justify-center">
			{links.map(({ app, health }) => (
				<li key={app.id} className="h-13 py-1.5">
					<a
						href={linkTo(`/apps/${app.id}`)}
						className={cn(
							"flex h-10 items-center gap-2.5 whitespace-nowrap rounded-control pr-2 font-medium text-sm transition-colors hover:text-accent sm:text-base",
							left && "flex-row-reverse pr-0 pl-2",
						)}
					>
						<Logo app={app} className="size-9" />
						{app.name}
						{health !== "ok" && <StatusIcon health={health} />}
					</a>
				</li>
			))}
		</ul>
	);
}

export function LinkMap({
	app,
	from,
	to,
}: {
	app: App;
	from: Link[];
	to: Link[];
}) {
	const height = Math.max(from.length, to.length, 2) * row;
	return (
		<div className="flex justify-center" style={{ height }}>
			{from.length > 0 && (
				<>
					<Side links={from} title={`Apps that use ${app.name}`} left />
					<div className="w-full min-w-6 max-w-28 px-1.5">
						<Lines links={from} height={height} flip />
					</div>
				</>
			)}
			<Logo app={app} className="size-14 self-center" />
			{to.length > 0 && (
				<>
					<div className="w-full min-w-6 max-w-28 px-1.5">
						<Lines links={to} height={height} />
					</div>
					<Side links={to} title={`Apps that ${app.name} uses`} />
				</>
			)}
		</div>
	);
}
