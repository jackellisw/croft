import { useSyncExternalStore } from "react";

function subscribe(changed: () => void) {
	addEventListener("hashchange", changed);
	return () => removeEventListener("hashchange", changed);
}

/** The part after "#": a path, and what is picked on that page. So the back button works. */
export function useRoute() {
	const hash = useSyncExternalStore(subscribe, () => location.hash);
	const [path = "", query = ""] = hash.replace(/^#/, "").split("?");
	return { path: path || "/", pick: new URLSearchParams(query).get("pick") };
}

export const linkTo = (path: string, pick?: string) =>
	`#${path}${pick ? `?${new URLSearchParams({ pick })}` : ""}`;

export function go(path: string, pick?: string) {
	location.hash = linkTo(path, pick);
}

/** An app's own page is on the same machine as Croft's. */
export const pageOf = (port: number) => `http://${location.hostname}:${port}`;
