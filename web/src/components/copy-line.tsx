import { Check, Copy } from "lucide-react";
import { useState } from "react";
import { Button } from "./ui/button";

/** Something to paste elsewhere, such as a path. */
export function CopyLine({ text, what }: { text: string; what: string }) {
	const [copied, setCopied] = useState(false);
	return (
		<div className="flex items-center gap-2 rounded-control border border-line bg-canvas py-1 pr-1 pl-3">
			<code className="min-w-0 flex-1 break-all text-soft text-xs">{text}</code>
			<Button
				look="ghost"
				size="icon"
				aria-label={copied ? "Copied" : `Copy ${what}`}
				onClick={() =>
					navigator.clipboard?.writeText(text).then(
						() => setCopied(true),
						() => {}, // The browser said no. The text is there to select.
					)
				}
			>
				{copied ? <Check /> : <Copy />}
			</Button>
		</div>
	);
}
