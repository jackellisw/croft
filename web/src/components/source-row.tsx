import { useState } from "react";
import { Chain } from "@/components/chain";
import {
	Collapsible,
	CollapsibleContent,
	CollapsibleTrigger,
} from "@/components/ui/collapsible";
import { cn } from "@/lib/utils";
import type { Source } from "@/overview";

type Props = {
	source: Source;
	startOpen: boolean;
	checking: boolean;
	now: Date;
	onTest: () => void;
};

/** SourceRow is one line for a way films arrive. It opens to show the chain. */
export function SourceRow({ source, startOpen, ...rest }: Props) {
	// Open the row when it becomes the one to look at. Never close it for the user.
	const [open, setOpen] = useState(startOpen);
	const [wasFirst, setWasFirst] = useState(startOpen);
	if (startOpen !== wasFirst) {
		setWasFirst(startOpen);
		if (startOpen) setOpen(true);
	}
	return (
		<Collapsible open={open} onOpenChange={setOpen}>
			<h2>
				<CollapsibleTrigger className="group flex min-h-12 w-full cursor-pointer items-center gap-3 text-left narrow:flex-wrap narrow:gap-x-2.5 narrow:gap-y-0">
					<b className="text-lg tracking-[-0.008em]">{source.name}</b>
					<span
						className={cn(
							"text-muted-foreground",
							source.status === "broken" && "font-bold text-destructive",
							source.summary !== "Working" &&
								"narrow:order-1 narrow:-mt-2 narrow:basis-full",
						)}
					>
						{source.summary}
					</span>
					{/* A taut line says the chain holds. Open, the chain itself says it. */}
					<span
						className={cn(
							"h-0.5 min-w-5 flex-1 narrow:invisible",
							!open && "bg-foreground",
						)}
					/>
					<span className="text-muted-foreground underline-offset-[5px] group-hover:text-foreground group-hover:underline">
						{open ? "Hide" : "Show"} steps
					</span>
				</CollapsibleTrigger>
			</h2>
			<CollapsibleContent>
				<Chain source={source} {...rest} />
			</CollapsibleContent>
		</Collapsible>
	);
}
