import { pageOf } from "@/lib/router";

/** list joins names the way a person would say them. */
export const list = (names: string[]) =>
	new Intl.ListFormat("en-GB", { type: "conjunction" }).format(names);

export const clock = (at: Date) =>
	at.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });

const date = (at: Date) =>
	at.toLocaleDateString("en-GB", { day: "numeric", month: "short" });

/** dayOf sorts what happened into the parts of a history. */
export function dayOf(at: Date, now: Date): "Today" | "Yesterday" | "Earlier" {
	const before = new Date(now);
	before.setDate(before.getDate() - 1);
	if (at.toDateString() === now.toDateString()) return "Today";
	return at.toDateString() === before.toDateString() ? "Yesterday" : "Earlier";
}

/** when says at what time something happened, and the day if it wasn't today. */
export function when(at: Date, now: Date): string {
	const day = dayOf(at, now);
	if (day === "Today") return clock(at);
	return `${day === "Yesterday" ? day : date(at)}, ${clock(at)}`;
}

/** ago says how long ago a check was. */
export function ago(at: Date, now: Date): string {
	const minutes = Math.floor((now.getTime() - at.getTime()) / 60_000);
	if (minutes < 1) return "just now";
	if (minutes < 60) return `${minutes} minute${minutes === 1 ? "" : "s"} ago`;
	return when(at, now).toLowerCase();
}

/** sentence tidies an error that was written to follow "Croft couldn't check your stack:". */
export const sentence = (text: string) =>
	text.charAt(0).toUpperCase() +
	text.slice(1) +
	(/[.?!]$/.test(text) ? "" : ".");

/** headAndRest makes a title of the first sentence. */
export function headAndRest(text: string): [head: string, rest: string] {
	const [head = "", ...rest] = text.split(/(?<=[.?]) (?=[A-Z])/);
	return [head.replace(/\.$/, ""), rest.join(" ")];
}

/** version keeps the part of a version that people compare. An image adds its own build number. */
export const version = (full: string) =>
	full.match(/^v?(\d+(?:\.\d+){1,2})/)?.[1] ?? full;

/** size says how much room there is, the way a disk is sold. */
export function size(bytes: number): string {
	const [amount, unit, digits] =
		bytes >= 1e12 ? [bytes / 1e12, "TB", 1] : [bytes / 1e9, "GB", 0];
	return `${amount.toLocaleString("en", { maximumFractionDigits: digits })} ${unit}`;
}

/** taskOf reads one line of what is left to do, such as "Open Seerr at http://localhost:5055 to
    choose a login. Then ...". A line that isn't like that stays as it is. */
export function taskOf(line: string) {
	const [, app, port, path = "", what, more = ""] =
		line.match(
			/^Open (.+?) at http:\/\/localhost:(\d+)(\/\S*)? to (.+?)\.(?: (.+))?$/s,
		) ?? [];
	if (!app || !what) return { line, more };
	return {
		app,
		href: `${pageOf(Number(port))}${path}`,
		line: what.charAt(0).toUpperCase() + what.slice(1),
		more,
	};
}
