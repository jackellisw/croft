import { ChevronRight } from "lucide-react";
import { Collapsible } from "radix-ui";

/** Proof for people who want it. It comes from the apps, so it is only ever shown as text. */
export function Saw({ lines }: { lines: string[] }) {
	if (!lines.length) return null;
	return (
		<Collapsible.Root>
			<Collapsible.Trigger className="group flex h-9 items-center gap-1.5 rounded-control font-medium text-soft text-sm transition-colors hover:text-ink max-md:h-11">
				<ChevronRight className="size-4 transition-transform group-data-[state=open]:rotate-90" />
				What Croft saw
			</Collapsible.Trigger>
			<Collapsible.Content>
				<ul className="mt-1 divide-y divide-line rounded-card border border-line bg-canvas">
					{lines.map((line) => (
						<li
							key={line}
							className="break-words px-3 py-2.5 font-mono text-soft text-xs"
						>
							{line}
						</li>
					))}
				</ul>
			</Collapsible.Content>
		</Collapsible.Root>
	);
}
