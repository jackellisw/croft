import { LoaderCircle, Unplug } from "lucide-react";
import type { No } from "@/work";
import { Button } from "./ui/button";
import { Card, Empty } from "./ui/card";

/** Croft didn't answer, or it said no. The page shows this in place of what it can't know. */
export function Trouble({
	title,
	no,
	onAgain,
}: {
	title: string;
	no: No;
	onAgain: () => void;
}) {
	const gone = no.why === "gone";
	return (
		<Card role="alert">
			<Empty
				icon={<Unplug />}
				title={gone ? "Croft isn't running" : title}
				line={gone ? "Start it with croft serve, then try again." : no.message}
				heading
			>
				<Button look="primary" onClick={() => onAgain()}>
					Try again
				</Button>
			</Empty>
		</Card>
	);
}

/** The first check takes a few seconds, because every app has to answer. */
export function Loading({ children = "Checking your apps" }) {
	return (
		<p className="m-auto flex items-center gap-3 py-14 text-soft">
			<LoaderCircle aria-hidden className="size-5 animate-spin text-accent" />
			{children}
		</p>
	);
}
