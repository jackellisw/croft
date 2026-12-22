import { ArrowRight } from "lucide-react";
import { useApp, useStore } from "@/lib/store";
import { cn } from "@/lib/utils";
import type { Update } from "@/model";
import { version } from "@/words";
import { Logo } from "./logo";
import { Button } from "./ui/button";
import { Card } from "./ui/card";

export const updateOf = (update: Update) =>
	({ kind: "update", of: update.container, reads: true }) as const;

/** newOf is the version that an update brings, if Croft knows it and it differs in more than the build. */
export const newOf = ({ from, to }: Update) =>
	to && version(to) !== version(from) ? version(to) : "";

export function UpdateList({
	updates,
	column,
}: {
	updates: Update[];
	/** One below the other on wide screens, for a narrow place. */
	column?: boolean;
}) {
	const { show } = useStore();
	const nameOf = useApp();
	return (
		<Card
			className={cn(
				"grid gap-px overflow-hidden bg-line *:bg-card",
				column
					? "flex-1 md:max-xl:grid-cols-2 md:max-xl:*:last:odd:col-span-2"
					: "md:grid-cols-2 md:*:last:odd:col-span-2",
			)}
		>
			{updates.map((u) => {
				const app = nameOf(u.container);
				return (
					<div key={u.container} className="flex items-center px-4 py-3">
						<Logo app={app} className="mr-3 size-9" />
						<div className="min-w-0 flex-1">
							<p className="font-medium">{app.name}</p>
							<p className="flex items-center gap-1 whitespace-nowrap text-soft text-sm tabular-nums">
								{u.from && newOf(u) ? (
									<>
										{version(u.from)}
										<ArrowRight
											role="img"
											aria-label="to"
											className="size-3 shrink-0 text-faint"
										/>
										{newOf(u)}
									</>
								) : (
									"Newer version"
								)}
							</p>
						</div>
						<Button
							size="sm"
							onClick={() => show({ kind: "plan", ask: updateOf(u), app })}
							aria-label={`Update ${app.name}`}
						>
							Update
						</Button>
					</div>
				);
			})}
		</Card>
	);
}
