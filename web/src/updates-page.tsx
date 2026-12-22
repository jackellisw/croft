import { useCallback, useEffect, useState } from "react";
import { Shell, Title } from "@/components/shell";
import { Button } from "@/components/ui/button";
import { go } from "@/use-place";
import { curly, list } from "@/words";
import { No, type Update, updates } from "@/work";

const numbers = ["No", "One", "Two", "Three", "Four", "Five", "Six", "Seven"];

function headline(newer: number): string {
	if (newer === 0) return "No updates found.";
	return newer === 1
		? "One app has an update."
		: `${numbers[newer] ?? newer} apps have updates.`;
}

/** UpdatesPage lists what is newer. It never starts an update by itself. */
export function UpdatesPage() {
	const [found, setFound] = useState<Update[] | No>();
	const look = useCallback(async () => {
		setFound(undefined);
		setFound(await updates().catch((e: No) => e));
	}, []);
	useEffect(() => {
		look();
	}, [look]);

	const again = (
		<Button className="text-foreground" onClick={look}>
			Look again
		</Button>
	);
	if (!found)
		return (
			<Shell>
				<Title text="Looking for updates." note="This can take a minute." />
			</Shell>
		);
	if (found instanceof No)
		return (
			<Shell beside={again}>
				<Title text="Croft couldn't look for updates." note={found.message} />
			</Shell>
		);
	const newer = found.filter((u) => u.newer);
	const refused = found.filter((u) => u.why);
	const current = found.filter((u) => !u.newer && !u.why).map((u) => u.app);
	return (
		<Shell beside={again}>
			<Title
				text={headline(newer.length)}
				note="Croft updates one app at a time, so you know which update did what. It never starts one by itself."
			/>
			<ul className="mt-10">
				{newer.map((u) => (
					<li key={u.container}>
						<button
							type="button"
							onClick={() =>
								go({ page: "plan", kind: "update", of: u.container })
							}
							className="group flex min-h-12 w-full cursor-pointer flex-wrap items-baseline gap-x-3 py-2.5 text-left"
						>
							<b className="text-lg tracking-[-0.008em]">{u.app}</b>
							{found.filter((o) => o.app === u.app).length > 1 && (
								<span className="text-muted-foreground">{u.container}</span>
							)}
							<span className="flex-1" />
							<span className="text-muted-foreground underline decoration-1 underline-offset-[5px] group-hover:text-foreground">
								See the update
							</span>
						</button>
					</li>
				))}
			</ul>
			{refused.length > 0 && (
				<section className="mt-10 max-w-[36em] space-y-2">
					{refused.map((u) => (
						<p key={u.container} className="wrap-anywhere">
							{curly(u.why)}
						</p>
					))}
				</section>
			)}
			{current.length > 0 && (
				<p className="mt-11 text-[15px] text-muted-foreground">
					{list(current)} {current.length > 1 ? "are" : "is"} up to date.
				</p>
			)}
		</Shell>
	);
}
