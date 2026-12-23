import { Box, ChevronRight } from "lucide-react";
import { linkTo } from "@/lib/router";
import { useAnswer } from "@/lib/store";
import { cn } from "@/lib/utils";
import type { Several } from "@/model";
import { No } from "@/work";
import { Card } from "./ui/card";

const wordsFor = ({ container, apps, moved }: Several) => {
	if (!container)
		return ["Some folders stay closed to Croft", "There can be apps in them"];
	return moved
		? ["The old container is still there", "Stopped and still complete"]
		: [`${container} holds ${apps} apps`, "Move them to separate apps"];
};

/** The way to a container that holds several apps, if there is one. unsure also shows
    that Croft can't tell. */
export function MoveRow({
	unsure,
	className,
}: {
	unsure?: boolean;
	className?: string;
}) {
	const found = useAnswer("several");
	if (!found || found instanceof No) return null;
	if (!found.container && !(unsure && found.unsure)) return null;
	const [title, line] = wordsFor(found);
	return (
		<Card
			className={cn(
				"relative flex items-center gap-3.5 px-4 py-3 transition-colors hover:bg-raised/50",
				className,
			)}
		>
			<span className="grid size-10 shrink-0 place-items-center rounded-[23%] bg-raised text-soft">
				<Box aria-hidden className="size-4.5" />
			</span>
			<div className="min-w-0 flex-1">
				<a
					href={linkTo(found.moved ? "/move/done" : "/move")}
					className="covers-row break-words font-medium"
				>
					{title}
				</a>
				<p className="text-soft text-sm">{line}</p>
			</div>
			<ChevronRight aria-hidden className="size-4 shrink-0 text-faint" />
		</Card>
	);
}
