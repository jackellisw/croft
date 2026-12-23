import { useSyncExternalStore } from "react";

// A session has two halves. The browser sends the cookie to every app on the
// server, whatever its port. This key stays with Croft's own page.

const place = "key";
const listeners = new Set<() => void>();
let out = false;

function setOut(next: boolean) {
	out = next;
	for (const tell of listeners) tell();
}

export const sessionKey = () => localStorage.getItem(place) ?? "";

/** An empty key means that nobody has to sign in. */
export function signedIn(key: string) {
	if (key) localStorage.setItem(place, key);
	else localStorage.removeItem(place);
	setOut(false);
}

/** signedOut asks for the password, unless there is a newer key than the one that Croft refused. */
export function signedOut(used: string) {
	if (used === sessionKey()) setOut(true);
}

const listen = (tell: () => void) => {
	listeners.add(tell);
	return () => listeners.delete(tell);
};

export const useSignedOut = () => useSyncExternalStore(listen, () => out);
