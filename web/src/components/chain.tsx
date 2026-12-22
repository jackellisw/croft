import { useSyncExternalStore } from "react";
import { Explanation } from "@/components/explanation";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import type { Source } from "@/overview";
import { useReset } from "@/use-reset";
import "./chain.css";

type Props = {
	source: Source;
	checking: boolean;
	now: Date;
	onTest: () => void;
};

/** Chain draws one unbroken line through every step that works, and breaks it where the stack does. */
export function Chain({ source, ...rest }: Props) {
	const { steps, status } = source;
	const worst = steps.find((s) => s.status === status) ?? steps[0];
	const last = steps[steps.length - 1];
	const start = status === "ok" ? last?.name : worst?.name;
	const [picked, pick] = useReset(start, `${status} ${worst?.name}`);
	// A new check can drop a step.
	const current = steps.some((s) => s.name === picked) ? picked : start;
	const vertical = useNarrow();

	return (
		<Tabs
			value={current}
			onValueChange={pick}
			orientation={vertical ? "vertical" : "horizontal"}
		>
			<TabsList
				className="chain"
				data-steps={steps.length}
				aria-label={`Steps for ${source.name}`}
			>
				{steps.map((step, i) => (
					<TabsTrigger
						key={step.name}
						value={step.name}
						className="step"
						data-status={step.status}
						data-next={steps[i + 1]?.status}
					>
						<b>{step.name}</b>
						<span className="rail">
							{step.status === "broken" && <Shear />}
						</span>
						<small>
							{step.apps.join(", ")}
							{step.word ? (
								<em>{` ${step.word}`}</em>
							) : (
								<span className="sr-only">, working</span>
							)}
						</small>
					</TabsTrigger>
				))}
			</TabsList>
			{steps.map((step) => (
				<TabsContent
					key={step.name}
					value={step.name}
					className="mt-6 min-h-26 max-w-[36em] space-y-5 narrow:mt-2.5 narrow:min-h-0"
				>
					{step.details.map((detail) => (
						<Explanation
							key={detail.title + detail.text}
							detail={detail}
							{...rest}
						/>
					))}
				</TabsContent>
			))}
		</Tabs>
	);
}

/** Shear is the line coming apart, drawn along the row and down the column. */
function Shear() {
	return (
		<>
			<svg className="across" width="58" height="30" aria-hidden="true">
				<path d="M0 15H15L25 28M31 2L41 15H58" />
			</svg>
			<svg className="down" width="30" height="46" aria-hidden="true">
				<path d="M2 0V7L14 15M-9 23L2 31V45" />
			</svg>
		</>
	);
}

// The same width as "narrow" in index.css. It decides which arrow keys move
// between steps, so they match the way the line runs.
const narrow = window.matchMedia("(width <= 620px)");

function useNarrow(): boolean {
	return useSyncExternalStore(
		(changed) => {
			narrow.addEventListener("change", changed);
			return () => narrow.removeEventListener("change", changed);
		},
		() => narrow.matches,
	);
}
