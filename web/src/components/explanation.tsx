import { Actions, More } from "@/components/more";
import { Button } from "@/components/ui/button";
import type { Detail } from "@/overview";
import { go } from "@/use-place";
import { curly, when } from "@/words";

type Props = {
	detail: Detail;
	checking: boolean;
	now: Date;
	onTest: () => void;
};

/** Explanation says why a step is as it is, and what to do about it. */
export function Explanation({ detail, checking, now, onTest }: Props) {
	const { title, stopped, text, notes, evidence, fix, problem, test } = detail;
	return (
		<section>
			<h3 className="mb-1 text-xl leading-[1.3] font-bold tracking-[-0.01em] wrap-anywhere">
				{curly(title)}
				{stopped && ` ${when(new Date(stopped), now)}`}
			</h3>
			{text && <p className="wrap-anywhere">{curly(text)}</p>}
			{notes?.map((note) => (
				<p key={note} className="mt-1 wrap-anywhere">
					{note}
				</p>
			))}
			{test && (
				<Button
					className="mt-1 font-bold aria-disabled:cursor-default aria-disabled:text-muted-foreground aria-disabled:no-underline"
					aria-disabled={checking}
					onClick={onTest}
				>
					Test playback
				</Button>
			)}
			{(fix || evidence) && (
				<Actions>
					{problem && (
						<Button
							className="font-bold"
							onClick={() => go({ page: "plan", kind: "fix", of: problem })}
						>
							Fix this
						</Button>
					)}
					{fix && (
						<More
							name={problem ? "Fix it yourself" : "How to fix it"}
							strong={!problem}
						>
							{curly(fix.say)}
							{fix.command && (
								<>
									{" In a terminal, run"}
									<code className="block">{fix.command}</code>
								</>
							)}
						</More>
					)}
					{evidence && (
						<More name="What Croft saw">
							{evidence.map((line) => (
								<span key={line} className="block">
									{line}
								</span>
							))}
						</More>
					)}
				</Actions>
			)}
			{problem && (
				<p className="text-muted-foreground">
					You see every step before anything changes.
				</p>
			)}
		</section>
	);
}
