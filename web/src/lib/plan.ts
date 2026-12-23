import { useCallback, useEffect, useRef, useState } from "react";
import { type Ask, croft, No, or, type Plan } from "@/work";

/** usePlan asks for a plan, once it knows for what. A test that reads a film is on unless the person leaves it out. They see it first. */
export function usePlan(ask: Ask | undefined) {
	const [plan, setPlan] = useState<Plan | No>();
	// The answer to an earlier question can come last. It doesn't count.
	const turn = useRef(0);
	const look = useCallback(
		async (reads: boolean) => {
			if (!ask) return;
			const mine = ++turn.current;
			let made = await or(croft.plan({ ...ask, reads }));
			if (reads && !(made instanceof No) && !made.can_read)
				made = await or(croft.plan({ ...ask, reads: false }));
			if (mine === turn.current) setPlan(made);
		},
		[ask],
	);
	useEffect(() => {
		if (ask) look(ask.reads);
	}, [look, ask]);
	const again = (reads: boolean) => {
		setPlan(undefined);
		look(reads);
	};
	return { plan, look, again };
}
