import { useEffect, useState } from "react";
import { Actions, More } from "@/components/more";
import { Run } from "@/components/run";
import { Shell, Title } from "@/components/shell";
import { Button } from "@/components/ui/button";
import { go } from "@/use-place";
import { curly } from "@/words";
import { type Job, job, type Kind, No } from "@/work";

const doing: Record<Kind, string> = {
	fix: "Fixing it.",
	update: "Updating.",
	undo: "Putting it back.",
	setup: "Building your stack.",
	restart: "Restarting it.",
};

/** useJob follows the plan that runs. It stops asking when the plan is done. */
export function useJob(): Job | No | null | undefined {
	const [found, setFound] = useState<Job | No | null>();
	useEffect(() => {
		let timer = 0;
		let gone = false;
		const ask = async () => {
			const now = await job().catch((e: No) => e);
			if (gone) return;
			setFound(now);
			// Croft carries on without the page, so a lost answer isn't the end.
			if (now instanceof No || now?.running)
				timer = window.setTimeout(ask, 1000);
		};
		ask();
		return () => {
			gone = true;
			window.clearTimeout(timer);
		};
	}, []);
	return found;
}

/** JobPage shows a plan as it runs, and how it went. */
export function JobPage() {
	const found = useJob();
	if (found === undefined) return <Shell>{null}</Shell>;
	if (found === null || found instanceof No)
		return (
			<Shell>
				<Title
					text={
						found ? "Croft doesn't answer." : "Croft isn't changing anything."
					}
					note={
						found
							? `${found.message} This page keeps trying.`
							: "To see what it did before, run croft history in a terminal."
					}
				/>
				<Home />
			</Shell>
		);
	const { running, steps, kind } = found;
	const at = steps.findIndex((s) => s.state === "now") + 1;
	const [first = "", ...rest] = curly(found.say).split(/(?<=\.) /);
	// What a person does next goes before what Croft did.
	const next = found.finish.length > 0;
	return (
		<Shell
			beside={running && at > 0 ? `Step ${at} of ${steps.length}` : undefined}
		>
			{running ? (
				<Title
					text={
						kind === "update"
							? found.title.replace("Update", "Updating")
							: doing[kind]
					}
					note="You can close this page. Croft carries on."
				/>
			) : (
				<Title text={first} note={rest.join(" ")} />
			)}
			<p role="status" className="sr-only">
				{running && steps[at - 1]?.say}
			</p>
			{!next && (
				<section className="mt-10">
					<Run steps={steps} />
				</section>
			)}
			{next && (
				<section className="mt-10 max-w-[36em] space-y-3">
					<h2 className="mb-1 text-xl leading-[1.3] font-bold tracking-[-0.01em]">
						What is left for you to do
					</h2>
					{found.finish.map((line) => (
						<p key={line} className="text-pretty wrap-anywhere">
							<Linked text={curly(line)} />
						</p>
					))}
				</section>
			)}
			{found.more.length > 0 && (
				<section className="mt-10 max-w-[36em] space-y-2">
					{found.more.map((line) => (
						<p key={line} className="wrap-anywhere">
							{curly(line)}
						</p>
					))}
				</section>
			)}
			{!running && (
				<section className="mt-8">
					<Actions>
						<Home />
						{kind === "update" && (
							<Button onClick={() => go({ page: "updates" })}>
								See the other updates
							</Button>
						)}
						{found.can_undo && (
							<Button
								onClick={() => go({ page: "plan", kind: "undo", of: "" })}
							>
								{kind === "setup" ? "Take it away again" : "Put it back"}
							</Button>
						)}
						{next && (
							<More name="See what Croft did">
								<div className="mt-4 text-foreground">
									<Run steps={steps} />
								</div>
							</More>
						)}
					</Actions>
				</section>
			)}
		</Shell>
	);
}

/** Linked makes the addresses in a text clickable. Only an app on this machine has one. */
function Linked({ text }: { text: string }) {
	return text.split(/(http:\/\/localhost:\d+(?:\/\w+)?)/).map((part, i) =>
		i % 2 === 1 ? (
			<a
				key={part}
				href={part}
				target="_blank"
				rel="noreferrer"
				className="underline decoration-1 underline-offset-[5px] hover:decoration-2"
			>
				{part}
			</a>
		) : (
			part
		),
	);
}

const Home = () => (
	<Button className="font-bold" onClick={() => go({ page: "home" })}>
		Back to Home
	</Button>
);
