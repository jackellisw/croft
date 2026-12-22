import { useSyncExternalStore } from "react";
import type { Kind } from "@/work";

/** A Place is one page of Croft. It lives after the # in the address, so the back button works. */
export type Place =
	| { page: "home" | "updates" | "job" }
	| { page: "setup"; step: SetupStep }
	| { page: "plan"; kind: Exclude<Kind, "setup">; of: string };

const steps = ["choose", "apps", "accounts", "review"] as const;
export type SetupStep = (typeof steps)[number];

export function address(place: Place): string {
	if (place.page === "setup") return `#/setup/${place.step}`;
	if (place.page !== "plan")
		return place.page === "home" ? "#/" : `#/${place.page}`;
	return `#/${place.kind}/${encodeURIComponent(place.of)}`;
}

export const go = (place: Place) => {
	window.location.hash = address(place);
};

function read(hash: string): Place {
	const [, page = "", of = ""] = hash.split("/");
	if (page === "setup")
		return { page, step: steps.find((s) => s === of) ?? "choose" };
	if (page === "updates" || page === "job") return { page };
	if (
		page === "fix" ||
		page === "update" ||
		page === "undo" ||
		page === "restart"
	)
		return { page: "plan", kind: page, of: decode(of) };
	return { page: "home" };
}

function decode(text: string): string {
	try {
		return decodeURIComponent(text);
	} catch {
		return text;
	}
}

export function usePlace(): Place {
	const hash = useSyncExternalStore(
		(changed) => {
			window.addEventListener("hashchange", changed);
			return () => window.removeEventListener("hashchange", changed);
		},
		() => window.location.hash,
	);
	return read(hash);
}
