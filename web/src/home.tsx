import { useCallback, useEffect, useRef, useState } from "react";
import { SourceRow } from "@/components/source-row";
import { Button } from "@/components/ui/button";
import { Unknown } from "@/components/unknown";
import { useJob } from "@/job-page";
import { check, type Overview, Problem } from "@/overview";
import { go } from "@/use-place";
import { ago, curly } from "@/words";
import { No } from "@/work";

export function Home() {
	const [found, setFound] = useState<Overview | Problem>();
	const [checking, setChecking] = useState(true);
	const heading = useRef<HTMLHeadingElement>(null);
	const now = useNow(found);
	const job = useJob();
	const working = job && !(job instanceof No) && job.running;

	const look = useCallback(async (readMedia: boolean) => {
		setChecking(true);
		// A failed check replaces the last answer, because that may no longer be true.
		setFound(await check(readMedia).catch((e: Problem) => e));
		setChecking(false);
	}, []);

	const looked = useRef(false);
	useEffect(() => {
		if (looked.current) return;
		looked.current = true;
		look(false);
	}, [look]);

	// The button that started a check can be gone when it ends. Then the keyboard
	// carries on from the new headline instead of the top of the page.
	const checks = useRef(0);
	useEffect(() => {
		if (checking) return;
		checks.current++;
		if (checks.current > 1 && document.activeElement === document.body)
			heading.current?.focus({ preventScroll: true });
	}, [checking]);

	const overview = found instanceof Problem ? undefined : found;
	const headline =
		found instanceof Problem ? [found.headline] : (found?.headline ?? []);
	const note = found instanceof Problem ? found.message : found?.note;
	// One source is open to start with, and only if something is wrong with it.
	const first = overview?.sources.find(
		(s) => s.status !== "ok" && s.status === overview.status,
	);

	return (
		<div className="mx-auto max-w-[744px] px-10 pt-5 pb-9 max-[480px]:px-5 max-[480px]:pt-3.5 max-[480px]:pb-7">
			<header className="flex min-h-11 items-center justify-between gap-4">
				<b className="text-[17px]">Croft</b>
				<div className="flex items-center gap-3.5 text-muted-foreground">
					<span>
						{checking
							? "Checking…"
							: overview &&
								`Checked ${ago(new Date(overview.checked_at), now)}`}
					</span>
					<Button
						className="text-foreground aria-disabled:cursor-default aria-disabled:text-muted-foreground aria-disabled:no-underline"
						aria-disabled={checking}
						onClick={() => checking || look(false)}
					>
						Check again
					</Button>
				</div>
			</header>
			<main>
				<p role="status" className="sr-only">
					{checking ? "Checking…" : `Checked. ${headline.join(" ")}`}
				</p>
				<div>
					<h1
						ref={heading}
						tabIndex={-1}
						className="outline-none mt-10 text-[clamp(29px,5.2vw,37px)] leading-[1.13] font-bold tracking-[-0.022em] text-balance narrow:mt-7"
					>
						{found
							? headline.map((line) => (
									<span key={line} className="block">
										{`${curly(line)} `}
									</span>
								))
							: "Checking your stack."}
					</h1>
					{note && (
						<p className="mt-2.5 text-[17px] text-muted-foreground">
							{curly(note)}
						</p>
					)}
				</div>
				<div className="mt-10 space-y-6.5">
					{overview?.sources.map((source) => (
						<SourceRow
							key={source.name}
							source={source}
							startOpen={source === first}
							checking={checking}
							now={now}
							onTest={() => checking || look(true)}
						/>
					))}
				</div>
			</main>
			<nav aria-label="More" className="mt-9">
				{working ? (
					<Button className="font-bold" onClick={() => go({ page: "job" })}>
						Croft is changing something. See how far it is
					</Button>
				) : overview?.sources.length === 0 ? (
					<Button
						className="font-bold"
						onClick={() => go({ page: "setup", step: "choose" })}
					>
						Set up a new stack
					</Button>
				) : (
					<Button onClick={() => go({ page: "updates" })}>
						Look for updates
					</Button>
				)}
			</nav>
			{overview && <Unknown names={overview.not_checked} />}
		</div>
	);
}

/** useNow keeps "2 minutes ago" true while the page stays open. */
function useNow(reset: unknown): Date {
	const [now, setNow] = useState(() => new Date());
	// biome-ignore lint/correctness/useExhaustiveDependencies: a new answer restarts the clock.
	useEffect(() => {
		setNow(new Date());
		const timer = setInterval(() => setNow(new Date()), 30_000);
		return () => clearInterval(timer);
	}, [reset]);
	return now;
}
