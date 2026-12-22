import type { ReactNode } from "react";
import { Button } from "@/components/ui/button";
import {
	Collapsible,
	CollapsibleContent,
	CollapsibleTrigger,
} from "@/components/ui/collapsible";

/** More is an action that opens text below the row of actions. */
export function More(props: {
	name: string;
	strong?: boolean;
	children: ReactNode;
}) {
	return (
		<Collapsible className="contents">
			<CollapsibleTrigger asChild>
				<Button className={props.strong ? "font-bold" : undefined}>
					{props.name}
				</Button>
			</CollapsibleTrigger>
			<CollapsibleContent className="order-1 mt-1 basis-full text-muted-foreground wrap-anywhere">
				{props.children}
			</CollapsibleContent>
		</Collapsible>
	);
}

/** Actions is a row of them. */
export function Actions({ children }: { children: ReactNode }) {
	return <div className="mt-1 flex flex-wrap gap-x-6.5">{children}</div>;
}
