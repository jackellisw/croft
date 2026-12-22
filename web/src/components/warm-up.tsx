import { Flame } from "lucide-react";
import { useEffect, useState } from "react";
import { Status } from "@/components/status";
import { Card, Section } from "@/components/ui/card";
import { Segmented, Switch } from "@/components/ui/controls";
import { useAnswer, useStore } from "@/lib/store";
import { croft, No, or } from "@/work";

const limits = [
	{ value: "0", label: "None" },
	{ value: "5", label: "5 GB" },
	{ value: "1", label: "1 GB" },
];

const row = "flex min-h-16 items-center gap-x-3.5 px-4 py-3";

/** Croft reads the start of what somebody is likely to play next, once a person has switched this on. */
export function WarmUp() {
	const { renew, say } = useStore();
	const found = useAnswer("warm");
	const [busy, setBusy] = useState(false);
	const on = !!found && !(found instanceof No) && found.on;
	// What people play changes the list, so the page keeps asking.
	useEffect(() => {
		if (!on) return;
		const timer = setInterval(() => renew("warm"), 10_000);
		return () => clearInterval(timer);
	}, [on, renew]);

	if (!found) return null;
	if (found instanceof No)
		return (
			<Section title="Warm up">
				<Card className="px-4 py-3">
					<p>
						<Status health="unknown">Croft can't tell how this goes</Status>
					</p>
					<p className="mt-0.5 break-words text-soft text-sm">
						{found.message}
					</p>
				</Card>
			</Section>
		);
	if (!found.shown) return null;

	const choose = async (next: boolean, limit: number, done?: string) => {
		if (busy) return;
		setBusy(true);
		const said = await or(croft.setWarm(next, limit));
		await renew("warm");
		setBusy(false);
		if (said instanceof No) say(said.message);
		else if (done) say(done);
	};
	return (
		<Section title="Warm up">
			<Card className="divide-y divide-line">
				<div className={row}>
					<span className="grid size-10 shrink-0 place-items-center rounded-[23%] bg-raised text-soft">
						<Flame aria-hidden className="size-4.5" />
					</span>
					<div className="min-w-0 flex-1">
						<p className="font-medium">Warm up what's next</p>
						<p className="break-words text-soft text-sm">{found.line}</p>
					</div>
					<Switch
						label="Warm up what's next"
						checked={on}
						disabled={!found.can && !on}
						onChange={(next) =>
							choose(
								next,
								found.limit,
								next ? "Warm up is on" : "Warm up is off",
							)
						}
					/>
				</div>
				{on && (
					<div className={`${row} flex-wrap gap-y-3`}>
						<div className="min-w-0 flex-1">
							<p className="font-medium">Data limit per day</p>
							<p className="text-soft text-sm tabular-nums">{found.used}</p>
						</div>
						<Segmented
							label="Data limit per day"
							value={String(found.limit)}
							onChange={(limit) => choose(true, Number(limit))}
							options={limits}
							className="max-sm:w-full"
						/>
					</div>
				)}
				{on &&
					found.films.map((f) => (
						<div key={`${f.title} ${f.why}`} className={row}>
							<div className="min-w-0 flex-1 break-words">
								<p className="font-medium">{f.title}</p>
								<p className="text-soft text-sm">{f.why}</p>
							</div>
							<Status health={f.ready ? "ok" : "unknown"} className="shrink-0">
								{f.ready ? "Ready" : "Waiting"}
							</Status>
						</div>
					))}
			</Card>
		</Section>
	);
}
