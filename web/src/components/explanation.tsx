import type { ReactNode } from "react";
import { Button } from "@/components/ui/button";
import {
	Collapsible,
	CollapsibleContent,
	CollapsibleTrigger,
} from "@/components/ui/collapsible";
import type { Detail } from "@/overview";
import { curly, when } from "@/words";

type Props = {
	detail: Detail;
	checking: boolean;
	now: Date;
	onTest: () => void;
};

/** Explanation says why a step is as it is, and what to do about it. */
export function Explanation({ detail, checking, now, onTest }: Props) {
	const { title, stopped, text, notes, evidence, fix, test } = detail;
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
				<div className="mt-1 flex flex-wrap gap-x-6.5">
					{fix && (
						<More name="How to fix it" strong>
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
				</div>
			)}
		</section>
	);
}

/** More is an action that opens text below the row of actions. */
function More(props: { name: string; strong?: boolean; children: ReactNode }) {
	return (
		<Collapsible className="contents">
			<CollapsibleTrigger asChild>
				<Button className={props.strong ? "font-bold" : undefined}>
					{props.name}
				</Button>
			</CollapsibleTrigger>
			<CollapsibleContent className="order-1 mt-1 basis-full text-muted-foreground wrap-anywhere">
				{props.children}
			</CollapsibleContent>
		</Collapsible>
	);
}
