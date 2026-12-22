import { useState } from "react";

/**
 * useReset keeps a choice until a new check changes what matters, and then
 * goes back to the start. A key would do the same, but it would rebuild the
 * row and throw away the keyboard's place on the page.
 */
export function useReset<T>(start: T, matters: string) {
	const [state, setState] = useState({ value: start, matters });
	if (state.matters !== matters) setState({ value: start, matters });
	return [
		state.matters === matters ? state.value : start,
		(value: T) => setState({ value, matters }),
	] as const;
}
