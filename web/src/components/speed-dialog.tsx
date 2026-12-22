import { CircleCheck, Coins, LoaderCircle, Undo2 } from "lucide-react";
import { useState } from "react";
import { type Open, useStore } from "@/lib/store";
import type { Performance } from "@/model";
import { No } from "@/work";
import { Saw } from "./saw";
import { StatusIcon } from "./status";
import { Button } from "./ui/button";
import { Overlay } from "./ui/overlay";

const steps = [
	"Start a film as it is, not converted",
	"Skip to new places in it",
	"Read one long part at full speed",
];

/** A test changes nothing, so it needs a yes and no password. It says beforehand what it can use. */
export function SpeedDialog() {
	const { open, show, timing, testSpeed } = useStore();
	const [last, setLast] = useState<Open>();
	const [found, setFound] = useState<Performance | No>();
	const wanted = open?.kind === "speed" ? open : undefined;
	if (wanted && wanted !== last) {
		setLast(wanted);
		setFound(undefined);
	}
	const close = () => show(null);
	const props = { place: "middle", open: !!wanted, onClose: close } as const;
	if (timing)
		return (
			<Overlay
				{...props}
				title="Testing speed"
				line="Closing this tab stops the test."
			>
				<p role="status" className="flex items-center gap-3 text-soft">
					<LoaderCircle
						aria-hidden
						className="size-5 animate-spin text-accent"
					/>
					This can take two minutes
				</p>
			</Overlay>
		);
	if (found) {
		const problem = found instanceof No ? found.message : found.problem;
		return (
			<Overlay
				{...props}
				title={problem ? "The test gave no numbers" : "Speed measured"}
				line={problem || (found instanceof No ? "" : `With ${found.film}`)}
				before={
					problem ? (
						<StatusIcon health="unknown" className="mt-1 size-8" />
					) : (
						<CircleCheck className="mt-1 size-8 shrink-0 text-ok" />
					)
				}
				footer={
					<Button look="primary" onClick={close} className="ml-auto">
						Done
					</Button>
				}
			>
				{!problem && !(found instanceof No) && (
					<>
						<dl className="mb-3 divide-y divide-line rounded-card border border-line text-sm">
							{found.measures.map((m) => (
								<div key={m.id} className="flex gap-3 px-3.5 py-3">
									<dt className="w-28 shrink-0 text-soft">{m.name}</dt>
									<dd className="tabular-nums">{m.value || "Not tested"}</dd>
								</div>
							))}
						</dl>
						<Saw lines={found.saw} />
					</>
				)}
			</Overlay>
		);
	}
	return (
		<Overlay
			{...props}
			title="Test speed"
			line="Croft reads parts of one film, the way your TV would."
			footer={
				<Button
					look="primary"
					onClick={async () => setFound(await testSpeed())}
					className="ml-auto"
				>
					Test speed
				</Button>
			}
		>
			<ol className="mb-4 flex flex-col gap-2.5">
				{steps.map((step, i) => (
					<li key={step} className="flex gap-3">
						<span
							aria-hidden
							className="grid size-6 shrink-0 place-items-center rounded-full bg-raised text-soft text-xs tabular-nums"
						>
							{i + 1}
						</span>
						{step}
					</li>
				))}
			</ol>
			<dl className="divide-y divide-line rounded-card border border-line text-sm">
				<div className="flex gap-3 px-3.5 py-3">
					<Coins aria-hidden className="mt-0.5 size-4 shrink-0 text-faint" />
					<dt className="w-20 shrink-0 text-soft">Uses</dt>
					<dd>{last?.kind === "speed" && last.costs}</dd>
				</div>
				<div className="flex gap-3 px-3.5 py-3">
					<Undo2 aria-hidden className="mt-0.5 size-4 shrink-0 text-faint" />
					<dt className="w-20 shrink-0 text-soft">To undo</dt>
					<dd>Nothing to undo. A test changes nothing.</dd>
				</div>
			</dl>
		</Overlay>
	);
}
