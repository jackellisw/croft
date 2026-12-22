import { Button } from "@/components/ui/button";
import {
	Collapsible,
	CollapsibleContent,
	CollapsibleTrigger,
} from "@/components/ui/collapsible";
import { list } from "@/words";

const few = 3;

/** Unknown names the containers that Croft didn't check. A long list opens on request. */
export function Unknown({ names }: { names: string[] }) {
	if (names.length === 0) return null;
	const one = names.length === 1;
	const count = `${names.length} container${one ? "" : "s"}`;
	const rest = `so it didn’t check ${one ? "it" : "them"}.`;
	return (
		<footer className="mt-11 text-[15px] text-muted-foreground">
			{names.length <= few ? (
				<p className="wrap-anywhere">
					Croft doesn’t know {count}, {list(names)}, {rest}
				</p>
			) : (
				<Collapsible>
					Croft doesn’t know {count}, {rest}{" "}
					<CollapsibleTrigger asChild>
						<Button className="ml-2 text-foreground">Which ones</Button>
					</CollapsibleTrigger>
					<CollapsibleContent className="wrap-anywhere">
						{list(names)}
					</CollapsibleContent>
				</Collapsible>
			)}
		</footer>
	);
}
