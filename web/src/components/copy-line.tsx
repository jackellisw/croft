import { Check, Copy } from "lucide-react";
import { byHand, useCopy } from "@/lib/copy";
import { Button } from "./ui/button";

/** Something to paste elsewhere, such as a path. */
export function CopyLine({ text, what }: { text: string; what: string }) {
	const { shown, state, copy } = useCopy<HTMLElement>(text);
	const copied = state === "copied";
	return (
		<div>
			<div className="flex items-center gap-2 rounded-control border border-line bg-canvas py-1 pr-1 pl-3">
				<code
					ref={shown}
					className="min-w-0 flex-1 break-all text-soft text-xs"
				>
					{text}
				</code>
				<Button
					look="ghost"
					size="icon"
					aria-label={copied ? "Copied" : `Copy ${what}`}
					onClick={copy}
				>
					{copied ? <Check /> : <Copy />}
				</Button>
			</div>
			<p role="status" className="text-soft text-xs not-empty:mt-1.5">
				{state === "selected" && byHand}
			</p>
		</div>
	);
}
