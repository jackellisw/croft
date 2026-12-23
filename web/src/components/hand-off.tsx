import { Check, LoaderCircle } from "lucide-react";
import { useEffect, useState } from "react";
import { byHand, useCopy } from "@/lib/copy";
import { type Open, useStore } from "@/lib/store";
import type { Handoff } from "@/model";
import { croft, type Issue, No, or } from "@/work";
import { Status } from "./status";
import { Button, type ButtonProps } from "./ui/button";
import { Overlay } from "./ui/overlay";

const title = "Hand issue to agent";

/** Opens the text about a problem or a job. Closing the text leads back to this button. */
export function HandOffButton({
	issue,
	...props
}: { issue: Issue } & Pick<ButtonProps, "size" | "className">) {
	const { open, show } = useStore();
	const here = (): Open => {
		if (!open) return null; // The button is on the page itself.
		return "problem" in issue
			? { kind: "problem", id: issue.problem, back: true }
			: { kind: "job", back: true };
	};
	return (
		<Button
			{...props}
			data-back={(open && "back" in open && open.back) || undefined}
			onClick={() => show({ kind: "handoff", issue, after: here() })}
		>
			{title}
		</Button>
	);
}

type Wanted = Extract<Open, { kind: "handoff" }>;

/** The text that a person gives to their own AI agent. */
export function HandOffDialog() {
	const { open } = useStore();
	const wanted = open?.kind === "handoff" ? open : undefined;
	const [last, setLast] = useState<{ wanted: Wanted; turn: number }>();
	if (wanted && wanted !== last?.wanted)
		setLast({ wanted, turn: (last?.turn ?? 0) + 1 });
	// The last text stays while the dialog fades out. Every new one is asked for again.
	return last && <Text key={last.turn} {...last.wanted} open={!!wanted} />;
}

/** useText asks Croft while the dialog is open. Croft runs a whole check for it, so closing stops that. */
function useText(issue: Issue, open: boolean) {
	const [said, setSaid] = useState<Handoff | No>();
	const [turn, setTurn] = useState(0);
	// biome-ignore lint/correctness/useExhaustiveDependencies: a new turn asks again.
	useEffect(() => {
		if (!open) return;
		const stop = new AbortController();
		or(croft.handoff(issue, stop.signal)).then((now) => {
			if (!stop.signal.aborted) setSaid(now);
		});
		return () => stop.abort();
	}, [issue, open, turn]);
	const again = () => {
		setSaid(undefined);
		setTurn(turn + 1);
	};
	return { said, again };
}

function Text({ issue, after, open }: Wanted & { open: boolean }) {
	const { show } = useStore();
	const { said, again } = useText(issue, open);
	const no = said instanceof No ? said : undefined;
	const found = said instanceof No ? undefined : said;
	const { shown, state, copy } = useCopy<HTMLPreElement>(found?.text ?? "");
	const close = () => show(after);
	return (
		<Overlay
			place="middle"
			open={open}
			onClose={close}
			title={title}
			line={
				no
					? "Croft couldn't write the text."
					: "Copy this, then paste it into your AI agent."
			}
			footer={
				<>
					<Button look="ghost" onClick={close} className="ml-auto">
						Close
					</Button>
					{/* One button for all of it, so that the keyboard stays where it is. */}
					<Button
						look="primary"
						aria-disabled={!said || undefined}
						onClick={() => (no ? again() : found && copy())}
					>
						{state === "copied" && <Check />}
						{no ? "Try again" : state === "copied" ? "Copied" : "Copy"}
					</Button>
				</>
			}
		>
			{no && (
				<p role="alert" className="break-words">
					{no.message}
				</p>
			)}
			{found && (
				<>
					{found.note && (
						<div role="alert" className="mb-4">
							<Status health="warning" className="items-start [&>svg]:mt-0.5">
								{found.note}
							</Status>
						</div>
					)}
					<section
						aria-label="Text for your agent"
						// biome-ignore lint/a11y/noNoninteractiveTabindex: the keyboard has to reach it to scroll.
						tabIndex={0}
						className="h-[45dvh] overflow-y-auto overscroll-contain rounded-control border border-line bg-canvas p-3.5 md:h-80"
					>
						<pre
							ref={shown}
							className="whitespace-pre-wrap break-words font-mono text-soft text-xs"
						>
							{found.text}
						</pre>
					</section>
					<p className="mt-3 text-soft text-sm">
						Croft hides keys and passwords. Read it before you paste it.
					</p>
				</>
			)}
			<div role="status">
				{!said && (
					<p className="flex h-[45dvh] items-center justify-center gap-3 text-soft md:h-80">
						<LoaderCircle
							aria-hidden
							className="size-5 animate-spin text-accent"
						/>
						Croft checks everything again first
					</p>
				)}
				{found && !state && <p className="sr-only">The text is ready.</p>}
				{state === "copied" && <p className="sr-only">Copied</p>}
				{state === "selected" && <p className="mt-3 font-medium">{byHand}</p>}
			</div>
		</Overlay>
	);
}
