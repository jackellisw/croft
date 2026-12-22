import { X } from "lucide-react";
import { Fragment } from "react";
import { linkTo } from "@/lib/router";
import type { AppRef } from "@/lib/store";
import { cn } from "@/lib/utils";
import type { Health } from "@/model";
import { Logo } from "./logo";
import { StatusIcon, states } from "./status";

export type Stop = {
	name: string;
	apps: AppRef[];
	health: Health;
	/** What to write below a stop that isn't ok, if Croft has a word for it. */
	word?: string;
	say?: string;
};

const across: Record<Health, string> = {
	ok: "border-ok/70",
	warning: "border-warn/70",
	broken: "border-bad",
	unknown: "border-dashed border-faint/70",
};

/** The line into a stop: solid when checked, dashed when not, and cut when broken. */
function Line({ health, down }: { health: Health; down?: boolean }) {
	const line = cn("flex-1", down ? "border-l-2" : "border-t-2", across[health]);
	return (
		<span
			aria-hidden
			className={cn("flex flex-1 items-center", down && "flex-col")}
		>
			<span className={line} />
			{health === "broken" && (
				<>
					<X
						className={cn(
							"size-4 shrink-0 stroke-3 text-bad",
							down ? "my-0.5" : "mx-0.5",
						)}
					/>
					<span className={cn(line, "opacity-60")} />
				</>
			)}
		</span>
	);
}

/** The status on the corner of a stop's logo. */
function Badge({ health }: { health: Health }) {
	return (
		<span className="absolute -top-2 -right-2 z-1 grid place-items-center rounded-full bg-card p-0.5">
			<StatusIcon health={health} className="size-3.5" />
		</span>
	);
}

/** A stop that needs a look has a ring around all its logos. */
const ring: Record<Health, string> = {
	ok: "",
	warning: "ring-1 ring-warn/70 ring-offset-3 ring-offset-card",
	broken: "ring-2 ring-bad ring-offset-3 ring-offset-card",
	unknown: "",
};

/** The way a film or a series takes, from left to right. Each logo opens its app. A "plain" one is only a picture.
    With "say" a stop belongs to one of them, and the stops that it hasn't reached are pale. */
export function Track({
	stops,
	plain,
	className,
}: {
	stops: Stop[];
	plain?: boolean;
	className?: string;
}) {
	// Many apps in little space sit on top of each other, like cards.
	const crowded = stops.flatMap((s) => s.apps).length > 7;
	return (
		<ol
			className={cn(
				"@container flex w-full items-start px-2 pt-2 max-md:pr-4",
				className,
			)}
		>
			{stops.map((stop, i) => {
				const waits = !!stop.say && stop.health === "unknown";
				const hasWord = !plain && !stop.say && stop.health !== "ok";
				return (
					<li key={stop.name} className="contents">
						{i > 0 && (
							<span
								className={cn(
									"flex h-7 min-w-3 flex-1 px-1.5 @lg:px-3",
									plain ? "@lg:h-14" : "@lg:h-11",
									// The break needs room to be seen on a phone.
									stop.health === "broken" && "@max-lg:flex-[3]",
								)}
							>
								<Line health={stop.health} />
							</span>
						)}
						<div className="flex flex-col items-center">
							<div
								className={cn(
									"relative flex gap-0.5 rounded-[0.65rem] @lg:gap-1.5",
									!plain && ring[stop.health],
								)}
							>
								{stop.apps.map((app) =>
									plain ? (
										<Logo
											key={app.id}
											app={app}
											className="size-7 @lg:size-14"
										/>
									) : (
										<a
											key={app.id}
											href={linkTo(`/apps/${app.id}`)}
											data-crowded={crowded}
											aria-label={app.name}
											title={app.name}
											className={cn(
												"relative rounded-[23%] transition-transform duration-150 @max-lg:data-[crowded=true]:not-first:-ml-4 @max-lg:data-[crowded=true]:ring-2 @max-lg:data-[crowded=true]:ring-card before:absolute before:-inset-x-0.5 before:-inset-y-2 hover:-translate-y-0.5",
												waits && "opacity-45",
											)}
										>
											<Logo app={app} className="size-7 @lg:size-11" />
										</a>
									),
								)}
								{!plain && !waits && <Badge health={stop.health} />}
							</div>
							<span className="mt-2.5 flex w-0 justify-center whitespace-nowrap font-medium text-xs @lg:text-sm">
								{stop.name}
							</span>
							{hasWord && (
								<span
									aria-hidden
									className={cn(
										"mt-0.5 flex w-0 justify-center whitespace-nowrap text-xs",
										states[stop.health].text,
									)}
								>
									{stop.word || states[stop.health].word}
								</span>
							)}
							{stop.say && (
								<span
									className={cn(
										"mt-0.5 flex w-0 justify-center whitespace-nowrap text-xs @max-lg:sr-only",
										ring[stop.health] ? states[stop.health].text : "text-soft",
									)}
								>
									{stop.say}
								</span>
							)}
						</div>
					</li>
				);
			})}
		</ol>
	);
}

/** The stops of one request as a small line of signs, for a row in a list. */
export function MiniTrack({
	stops,
	className,
}: {
	stops: Pick<Stop, "name" | "health">[];
	className?: string;
}) {
	return (
		<span aria-hidden className={cn("flex items-center gap-1", className)}>
			{stops.map(({ name, health }, i) => {
				const { Icon, text } = states[health];
				return (
					<Fragment key={name}>
						{i > 0 && (
							<span className={cn("w-2.5 border-t-2", across[health])} />
						)}
						{health === "unknown" ? (
							<span className="size-2.5 rounded-full border border-faint/70 border-dashed" />
						) : (
							<Icon className={cn("size-3.5", text)} />
						)}
					</Fragment>
				);
			})}
		</span>
	);
}

/** The same way from top to bottom, with room for words. A stop without apps is still to come.
    "dim" fades the stops that it hasn't reached. */
export function Trail({
	stops,
	dim,
	className,
}: {
	stops: Stop[];
	dim?: boolean;
	className?: string;
}) {
	return (
		<ol className={className}>
			{stops.map((stop, i) => {
				const [first, ...rest] = stop.apps;
				const known = stop.health !== "unknown";
				return (
					<li key={stop.name}>
						{i > 0 && (
							<span className="flex h-7 w-9 justify-center py-1">
								<Line health={stop.health} down />
							</span>
						)}
						<div className="flex items-center gap-3">
							{first ? (
								<span className="relative shrink-0">
									<Logo
										app={first}
										className={cn("size-9", dim && !known && "opacity-45")}
									/>
									{known && <Badge health={stop.health} />}
								</span>
							) : (
								<span
									aria-hidden
									className="size-9 shrink-0 rounded-[23%] bg-raised/70"
								/>
							)}
							<span className="min-w-0">
								<span
									className={cn("block", first ? "font-medium" : "text-faint")}
								>
									{stop.name}
								</span>
								<span
									className={cn(
										"block text-sm",
										ring[stop.health]
											? states[stop.health].text
											: first
												? "text-soft"
												: "text-faint",
									)}
								>
									{stop.say}
								</span>
							</span>
							{rest.length > 0 && (
								<span className="ml-auto flex gap-1">
									{rest.map((app) => (
										<Logo key={app.id} app={app} className="size-7" />
									))}
								</span>
							)}
						</div>
					</li>
				);
			})}
		</ol>
	);
}
