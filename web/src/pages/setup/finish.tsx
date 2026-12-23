import { ArrowRight, ChevronRight } from "lucide-react";
import { Collapsible } from "radix-ui";
import { HandOffButton } from "@/components/hand-off";
import { Logo } from "@/components/logo";
import { Mark } from "@/components/mark";
import { Left } from "@/components/plan-dialog";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { go, pageOf } from "@/lib/router";
import type { Choices } from "@/setup";
import type { Job } from "@/work";

/** taskOf reads one line of what is left to do, such as "Open Seerr at http://localhost:5055 to
    choose a login. Then ...". A line that isn't like that stays as it is. */
export function taskOf(line: string) {
	const [, app, port, path = "", what, more = ""] =
		line.match(
			/^Open (.+?) at http:\/\/localhost:(\d+)(\/\S*)? to (.+?)\.(?: (.+))?$/s,
		) ?? [];
	if (!app || !what) return { line, more };
	return {
		app,
		href: `${pageOf(Number(port))}${path}`,
		line: what.charAt(0).toUpperCase() + what.slice(1),
		more,
	};
}

function Task({
	n,
	text,
	found,
}: {
	n: number;
	text: string;
	found?: Choices;
}) {
	const { app, href, line, more } = taskOf(text);
	const pack = found?.apps.find((a) => a.name === app)?.id;
	return (
		<Collapsible.Root className="p-4">
			<div className="flex items-center gap-4">
				<span className="w-3 text-center font-medium text-faint tabular-nums">
					{n}
				</span>
				{app ? (
					<Logo app={{ pack: pack ?? "", name: app }} className="size-12" />
				) : (
					<Mark className="size-12" />
				)}
				<div className="min-w-0 flex-1">
					{app && <h2 className="font-medium text-lg">{app}</h2>}
					<p className="break-words text-soft">{line}</p>
					{more && (
						<Collapsible.Trigger className="group mt-1 flex items-center gap-1 font-medium text-soft text-sm transition-colors hover:text-ink max-md:h-11">
							<ChevronRight
								aria-hidden
								className="size-3.5 transition-transform group-data-[state=open]:rotate-90"
							/>
							What to do there
						</Collapsible.Trigger>
					)}
				</div>
				{href && (
					<Button asChild>
						<a
							href={href}
							target="_blank"
							rel="noreferrer"
							aria-label={`Open ${app}`}
						>
							Open
						</a>
					</Button>
				)}
			</div>
			<Collapsible.Content>
				<p className="mt-3 break-words rounded-control border border-line bg-canvas px-3 py-2.5 text-soft text-sm sm:ml-23">
					{more}
				</p>
			</Collapsible.Content>
		</Collapsible.Root>
	);
}

export function Finish({ job, found }: { job: Job; found?: Choices }) {
	return (
		<>
			{job.finish.length > 0 && (
				<Card className="divide-y divide-line">
					{job.finish.map((text, i) => (
						<Task key={text} n={i + 1} text={text} found={found} />
					))}
				</Card>
			)}
			<Left lines={job.more} />
			<div className="mt-3 flex flex-wrap gap-2 max-sm:*:w-full">
				<Button look="primary" size="lg" onClick={() => go("/")}>
					Go to Home
					<ArrowRight />
				</Button>
				{!job.running && !job.worked && (
					<HandOffButton size="lg" issue={{ job: job.plan }} />
				)}
			</div>
		</>
	);
}
