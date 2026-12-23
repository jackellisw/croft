import { ChevronRight } from "lucide-react";
import { linkTo } from "@/lib/router";
import { useAnswer, useStore } from "@/lib/store";
import type { Try } from "@/model";
import { No } from "@/work";
import { Logo } from "./logo";
import { Status, StatusIcon } from "./status";
import { Button } from "./ui/button";
import { Card, Section } from "./ui/card";

function useTrial() {
	const found = useAnswer("try");
	return found instanceof No ? undefined : found;
}

const at = ({ with: to, main }: Try) =>
	linkTo(`/try/${to?.pack}/${main ? "main" : "on"}`);

/** On Home, for as long as the trial runs. */
export function Trying() {
	const found = useTrial();
	if (!found?.with || found.main) return null;
	const { of, with: to, unfinished } = found;
	const ready = !unfinished && found.copied === "ok";
	return (
		<Card className="relative flex items-center gap-3.5 px-4 py-3 transition-colors hover:bg-raised/50">
			<Logo app={to} />
			<div className="min-w-0 flex-1">
				<a href={at(found)} className="covers-row font-medium">
					{`You're trying ${to.name}`}
				</a>
				<p className="flex items-center gap-1.5 text-soft text-sm">
					<StatusIcon health={ready ? "ok" : "unknown"} className="size-3.5" />
					{ready
						? "Ready to compare"
						: unfinished && to.titles !== null && of && of.titles !== null
							? `${to.titles} of ${of.titles} titles found`
							: "Not ready yet"}
				</p>
			</div>
			<span className="font-medium text-soft text-sm">Compare</span>
		</Card>
	);
}

/** On the page of a media server: the others that somebody can try next to it, or the
    way to the one that they try. */
export function TryAnother({ container }: { container: string }) {
	const { show } = useStore();
	const found = useTrial();
	if (!found?.of) return null;
	const { of, with: to, why } = found;
	if (container !== of.container && container !== to?.container) return null;
	return (
		<Section title="Try another one">
			<Card className="divide-y divide-line overflow-hidden">
				{to && (
					<div className="relative flex items-center gap-3.5 px-4 py-3 transition-colors hover:bg-raised/50">
						<Logo app={to} />
						<div className="min-w-0 flex-1">
							<a href={at(found)} className="covers-row font-medium">
								{found.main
									? `${to.name} is your main one`
									: `You're trying ${to.name}`}
							</a>
							<p className="text-soft text-sm">{`Next to ${of.name}`}</p>
						</div>
						<ChevronRight aria-hidden className="size-4 shrink-0 text-faint" />
					</div>
				)}
				{why && (
					<div className="flex items-center gap-3.5 px-4 py-3">
						<Status health="unknown" className="flex-1">
							{why}
						</Status>
						{found.needs_key && (
							<Button
								size="sm"
								onClick={() => show({ kind: "key", app: of.container })}
							>
								Add key
							</Button>
						)}
					</div>
				)}
				{found.choices.map((s) => (
					<div key={s.pack} className="flex items-center gap-3.5 px-4 py-3">
						<Logo app={s} />
						<div className="min-w-0 flex-1">
							<p className="font-medium">{s.name}</p>
							<p className="text-soft text-sm">{s.line}</p>
						</div>
						<Button size="sm" asChild>
							<a href={linkTo(`/try/${s.pack}`)} aria-label={`Try ${s.name}`}>
								Try
							</a>
						</Button>
					</div>
				))}
			</Card>
		</Section>
	);
}
