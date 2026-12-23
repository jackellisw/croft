import { useRef, useState } from "react";

/** The browser copies what is selected. Without this, the text would bring its colours along. */
const plainly = (text: string) => (e: ClipboardEvent) => {
	e.clipboardData?.setData("text/plain", text);
	e.preventDefault();
};

function copySelected(text: string) {
	const plain = plainly(text);
	document.addEventListener("copy", plain);
	try {
		return document.execCommand("copy");
	} catch {
		return false;
	} finally {
		document.removeEventListener("copy", plain);
	}
}

/** copy returns whether the text is on the clipboard. If it isn't, the text is selected where the
    page shows it. */
async function copy(text: string, shown: Node) {
	try {
		await navigator.clipboard.writeText(text);
		return true;
	} catch {
		// The browser said no, or the page has no https, and then there is no navigator.clipboard.
	}
	getSelection()?.selectAllChildren(shown);
	const copied = copySelected(text);
	if (copied) getSelection()?.removeAllRanges();
	return copied;
}

/** What to say when only the person can copy. */
export const byHand = "Press Ctrl+C or Cmd+C to copy it.";

/** useCopy copies a text that the page shows in the element with the ref "shown". */
export function useCopy<T extends HTMLElement>(text: string) {
	const shown = useRef<T>(null);
	const [state, setState] = useState<"copied" | "selected">();
	return {
		shown,
		state,
		copy: async () => {
			if (!shown.current) return;
			setState((await copy(text, shown.current)) ? "copied" : "selected");
		},
	};
}
