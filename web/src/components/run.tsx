import { Actions, More } from "@/components/more";
import { cn } from "@/lib/utils";
import { curly } from "@/words";
import type { State, Step } from "@/work";
import "./run.css";

const words: Record<State, string> = {
	todo: "Not started",
	now: "Running now",
	done: "Done",
	failed: "Failed",
	"put back": "Put back",
};

type Props = {
	steps: Step[];
	/** plan means that nothing has started, so each step says what it costs. */
	plan?: boolean;
	short?: boolean;
	children?: React.ReactNode;
};

/** Run draws the steps of a plan down the page. The last one can hold more. */
export function Run({ steps, plan, short, children }: Props) {
	return (
		<ol className={cn("run", plan && "plan", short && "short")}>
			{steps.map((step, i) => {
				const [first = "", ...rest] = curly(`${step.say}.`).split(/(?<=\.) /);
				const beside = plan ? step.effect : words[step.state];
				return (
					<li
						// biome-ignore lint/suspicious/noArrayIndexKey: two steps can say the same, and they keep their order.
						key={i}
						data-state={step.state}
						aria-current={step.state === "now" ? "step" : undefined}
					>
						<span className="line">
							{step.state === "now" && <i />}
							{step.state === "failed" && (
								<svg width="30" height="46" aria-hidden="true">
									<path d="M2 0V7L14 15M-9 23L2 31V45" />
								</svg>
							)}
						</span>
						<div>
							<div className="flex flex-wrap items-baseline justify-between gap-x-3.5">
								<h2 className="text-lg leading-[1.35] font-bold tracking-[-0.008em] wrap-anywhere">
									{first.replace(/\.$/, "")}
								</h2>
								{beside && (
									<em
										className={cn(
											"text-muted-foreground not-italic",
											(beside === "Can't be undone" || step.state === "now") &&
												"font-bold text-foreground",
										)}
									>
										{curly(beside)}
									</em>
								)}
							</div>
							{!short && rest.length > 0 && (
								<p className="max-w-[36em] text-pretty wrap-anywhere">
									{rest.join(" ")}
								</p>
							)}
							{plan && !short && step.command && (
								<Actions>
									<More name="Exact command">
										<code className="block whitespace-pre-wrap">
											{step.command.replaceAll("\n   ", "\n")}
										</code>
									</More>
								</Actions>
							)}
							{!short && i === steps.length - 1 && children}
						</div>
					</li>
				);
			})}
		</ol>
	);
}
