import { LoaderCircle } from "lucide-react";
import { useAnswer, useApp, usePage, useStore, useWorld } from "@/lib/store";
import type { App, Connected } from "@/model";
import { list, taskOf } from "@/words";
import { type Job, No } from "@/work";
import { Logo } from "./logo";
import { Status } from "./status";
import { Button } from "./ui/button";
import { Card } from "./ui/card";

type Row = {
	app: App;
	ok: boolean;
	line: string;
	shortcut: Connected["shortcut"];
};

const order = ["Request", "Watch", "Find", "Extras"];
const place = ({ app }: Row) => {
	const at = order.indexOf(app.group);
	return at < 0 ? order.length : at;
};

/** useReady says what Croft tested about each app with a page. It is undefined until the check
    after the setup is done. An app that is left for the person isn't in it. */
export function useReady(left: string[]): Row[] | undefined {
	const { checking, picture } = useStore();
	const { apps } = useWorld();
	const found = useAnswer("connected");
	const nameOf = useApp();
	if (checking || !picture || !found) return undefined;
	const asked = found instanceof No ? [] : found;
	return apps
		.flatMap((app): Row[] => {
			const one = asked.find((c) => c.app === app.id);
			const links = app.links.filter((l) => l.health === "ok").map((l) => l.to);
			const names = [...new Set([...(one?.to ?? []), ...links])].map(
				(id) => nameOf(id).name,
			);
			const missing = one?.missing.map((id) => nameOf(id).name) ?? [];
			const added = one?.added ?? [];
			if (left.some((line) => taskOf(line).app === app.name)) return [];
			if (!app.port || names.length + missing.length + added.length === 0)
				return [];
			const row = { app, shortcut: one?.shortcut ?? null };
			if (app.health === "broken")
				return [{ ...row, ok: false, line: app.line }];
			if (missing.length)
				return [
					{ ...row, ok: false, line: `Not connected to ${list(missing)}` },
				];
			if (app.group === "Watch" && added.length)
				return [{ ...row, ok: true, line: `${list(added)} added` }];
			if (app.group === "Request" && names.length)
				return [{ ...row, ok: true, line: "Ask for a film or show here" }];
			return names.length ? [{ ...row, ok: true, line: list(names) }] : [];
		})
		.sort((a, b) => place(a) - place(b));
}

/** headOf says how a new server is. It is ready only if Croft saw every connection. */
export function headOf(rows: Row[] | undefined, job: Job, rest: string) {
	const set = "Your server is set up";
	if (job.finish.length)
		return { title: set, line: rest || "Open these first, in this order." };
	if (!rows) return { title: set, line: "Croft tests every connection now." };
	if (!rows.length) return { title: set, line: rest };
	if (rows.some((row) => !row.ok) || job.more.length)
		return { title: set, line: "Some of it needs a look." };
	return {
		title: "Your server is ready",
		line: "Croft tested every connection.",
	};
}

/** The apps of a new server, each with what Croft saw that it is connected to. Its buttons are
    quieter while other apps wait for the person, because those are the ones to open first. */
export function Ready({
	rows,
	quiet = false,
}: {
	rows: Row[] | undefined;
	quiet?: boolean;
}) {
	const page = usePage();
	if (!rows)
		return (
			<Card className="flex items-center gap-3 p-4 text-soft">
				<LoaderCircle aria-hidden className="size-4 animate-spin text-accent" />
				Testing the connections
			</Card>
		);
	if (!rows.length) return null;
	return (
		<Card className="divide-y divide-line">
			{rows.map(({ app, ok, line, shortcut }, i) => (
				<div
					key={app.id}
					className="flex flex-wrap items-center gap-x-3.5 gap-y-2.5 px-4 py-3.5"
				>
					<Logo app={app} className="size-10" />
					<div className="min-w-0 flex-1">
						<h2 className="font-medium">{app.name}</h2>
						<Status health={ok ? "ok" : "warning"} className="text-base">
							{line}
						</Status>
					</div>
					{page(app.port) ? (
						<Button
							look={quiet ? "ghost" : i === 0 && ok ? "primary" : "secondary"}
							className="max-sm:ml-13.5"
							asChild
						>
							<a
								href={page(app.port, shortcut?.path)}
								target="_blank"
								rel="noreferrer"
								aria-label={`${shortcut?.say ?? "Open"} in ${app.name}`.replace(
									/^Open in /,
									"Open ",
								)}
							>
								{shortcut?.say ?? "Open"}
							</a>
						</Button>
					) : (
						<span className="text-faint text-sm max-sm:ml-13.5">
							On the server only
						</span>
					)}
				</div>
			))}
		</Card>
	);
}
