/** curly swaps typewriter apostrophes for real ones. Go writes plain ones for the terminal. */
export const curly = (text: string) => text.replaceAll("'", "’");

/** list joins names the way a person would say them. */
export const list = (names: string[]) =>
	new Intl.ListFormat("en-GB", { type: "conjunction" }).format(names);

const clock = (at: Date) =>
	at.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });

/** when says at what time something happened, and the day if it wasn't today. */
export function when(at: Date, now: Date): string {
	const day =
		at.toDateString() === now.toDateString()
			? ""
			: ` on ${at.toLocaleDateString("en-GB", { day: "numeric", month: "long" })}`;
	return `at ${clock(at)}${day}`;
}

/** ago says how long ago a check was. */
export function ago(at: Date, now: Date): string {
	const minutes = Math.floor((now.getTime() - at.getTime()) / 60_000);
	if (minutes < 1) return "just now";
	if (minutes < 60) return `${minutes} minute${minutes === 1 ? "" : "s"} ago`;
	return when(at, now);
}

/** sentence tidies an error that was written to follow "Croft couldn't check your stack:". */
export const sentence = (text: string) =>
	text.charAt(0).toUpperCase() +
	text.slice(1) +
	(/[.?!]$/.test(text) ? "" : ".");
