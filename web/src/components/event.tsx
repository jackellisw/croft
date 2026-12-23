import {
	CircleCheck,
	CircleX,
	Clock,
	LoaderCircle,
	type LucideIcon,
	Undo2,
} from "lucide-react";
import { cn } from "@/lib/utils";
import type { Event } from "@/model";

export const results: Record<
	Event["result"],
	{ word: string; Icon: LucideIcon; look: string }
> = {
	worked: { word: "Worked", Icon: CircleCheck, look: "text-ok" },
	failed: { word: "Failed", Icon: CircleX, look: "text-bad" },
	undone: { word: "Undone", Icon: Undo2, look: "text-soft" },
	"not fixed": { word: "Not fixed", Icon: CircleX, look: "text-bad" },
	unfinished: { word: "Unfinished", Icon: Clock, look: "text-soft" },
	running: {
		word: "Running",
		Icon: LoaderCircle,
		look: "animate-spin text-accent",
	},
};

export function ResultIcon({
	result,
	className,
}: {
	result: Event["result"];
	className?: string;
}) {
	const { word, Icon, look } = results[result];
	return (
		<Icon
			role="img"
			aria-label={word}
			className={cn("size-4 shrink-0", look, className)}
		/>
	);
}
