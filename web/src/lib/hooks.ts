import { useEffect, useRef, useState, useSyncExternalStore } from "react";

export function useMedia(query: string) {
	return useSyncExternalStore(
		(changed) => {
			const media = matchMedia(query);
			media.addEventListener("change", changed);
			return () => media.removeEventListener("change", changed);
		},
		() => matchMedia(query).matches,
	);
}

/** Keeps the last value while a panel that lost it slides away. */
export function useLast<T>(value: T | undefined) {
	const last = useRef(value);
	useEffect(() => {
		if (value !== undefined) last.current = value;
	});
	return value ?? last.current;
}

/** Keeps "2 minutes ago" true while the page stays open. It asks Croft nothing. */
export function useNow(): Date {
	const [now, setNow] = useState(() => new Date());
	useEffect(() => {
		const timer = setInterval(() => setNow(new Date()), 30_000);
		return () => clearInterval(timer);
	}, []);
	return now;
}
