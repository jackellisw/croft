import {
	CircleCheck,
	CircleDashed,
	CircleX,
	type LucideIcon,
	TriangleAlert,
} from "lucide-react";
import type { ReactNode } from "react";
import { cn } from "@/lib/utils";
import type { Health } from "@/model";

/** Each state has its own shape, so that nothing depends on colour. Not checked is dashed everywhere. */
export const states: Record<
	Health,
	{ word: string; Icon: LucideIcon; text: string }
> = {
	ok: { word: "Working", Icon: CircleCheck, text: "text-ok" },
	warning: { word: "Needs a look", Icon: TriangleAlert, text: "text-warn" },
	broken: { word: "Broken", Icon: CircleX, text: "text-bad" },
	unknown: { word: "Not checked", Icon: CircleDashed, text: "text-soft" },
};

export function StatusIcon({
	health,
	className,
}: {
	health: Health;
	className?: string;
}) {
	const { word, Icon, text } = states[health];
	return (
		<Icon
			role="img"
			aria-label={word}
			className={cn("size-4 shrink-0", text, className)}
		/>
	);
}

export function Status({
	health,
	children,
	className,
}: {
	health: Health;
	children?: ReactNode;
	className?: string;
}) {
	const { word, Icon, text } = states[health];
	return (
		<span
			className={cn(
				"inline-flex min-w-0 items-center gap-1.5 text-sm",
				health === "warning" || health === "broken" ? text : "text-soft",
				className,
			)}
		>
			<Icon aria-hidden className={cn("size-3.5 shrink-0", text)} />
			<span className="min-w-0">{children ?? word}</span>
		</span>
	);
}
