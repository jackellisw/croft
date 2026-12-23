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

/** Whether this browser runs on the server itself, as far as the address says. */
export const onServer = () =>
	/^(localhost|127\.\d+\.\d+\.\d+|\[::1\])$/.test(location.hostname);

/** What the page knows about who can open an app. */
type Reach = { port: number; everywhere: boolean; at: string };

/** pageOf is the address of the app at a port, or nothing if it can't open from here. An app
    that Croft hasn't seen yet opens for sure only on the server. */
export function pageOf(port: number, apps: Reach[]): string {
	if (!port) return "";
	const here = location.hostname;
	const app = apps.find((a) => a.port === port);
	if (app?.everywhere) return `http://${here}:${port}`;
	const at = app?.at ?? "";
	const elsewhere = at !== "" && !at.startsWith("127.") && at !== "::1";
	if (elsewhere && (onServer() || at === here))
		return `http://${at.includes(":") ? `[${at}]` : at}:${port}`;
	return onServer() && !elsewhere ? `http://${here}:${port}` : "";
}
