import { ChevronRight, LoaderCircle, Terminal } from "lucide-react";
import { Collapsible } from "radix-ui";
import { type ReactNode, useState } from "react";
import { nameOf } from "@/another";
import { ApprovalField, type useApproval } from "@/components/approve";
import { LogoRow } from "@/components/logo";
import { Steps } from "@/components/steps";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { paceName } from "@/lib/pace";
import {
	asked,
	type Choices,
	type Draft,
	extras,
	finds,
	has,
	hasPace,
	listed,
	options,
	paceOf,
	partsOf,
	picked,
	pickedAll,
	pickedSites,
	qualityLacks,
	qualityOf,
	rowOf,
	scraperSites,
	wants,
} from "@/setup";
import { list } from "@/words";
import { No, type Plan } from "@/work";
import { hasAccounts, missing, within } from "./accounts";
import { kindsOf, titleOf } from "./steps";

/** One choice, and the step where the person can change it. */
const row = (title: string, value: ReactNode, step: string) => ({
	title,
	value,
	step,
});

/** Review shows the choices, then everything that Croft would do. Nothing exists before the password. */
export function Review({
	found,
	draft,
	edit,
	plan,
	again,
	approval,
}: {
	found: Choices;
	draft: Draft;
	edit: (step: string) => void;
	plan: Plan | No | undefined;
	again: () => void;
	approval: ReturnType<typeof useApproval>;
}) {
	const [commands, setCommands] = useState(false);
	const { skipped } = missing(found, draft);
	const scrapers = [
		...pickedAll(found.apps, draft, "scraper"),
		...pickedSites(found, draft),
	];
	const quality = qualityOf(found, draft);
	const lacks = qualityLacks(found, draft).map(within);
	const names = (all: { name: string }[]) => all.map((a) => a.name).join(", ");
	const rows = [
		row("For", kindsOf(draft).join(", "), "library"),
		wants(draft, "films") &&
			row(
				"Watch with",
				picked(found.apps, draft, "media-server")?.name,
				"watch",
			),
		wants(draft, "music") &&
			row(
				"Listen with",
				picked(found.apps, draft, "music-server")?.name,
				"music",
			),
		wants(draft, "books") &&
			row(
				"Read with",
				names(pickedAll(found.apps, draft, "book-server")),
				"books",
			),
		finds(draft) && row("Files from", titleOf(draft.from), "source"),
		has(draft, "torrents") &&
			row(
				"Torrents with",
				picked(found.apps, draft, "torrents")?.name,
				"torrents",
			),
		options(found.apps, draft, "scraper").length +
			scraperSites(found, draft).length >
			0 && row("Scrapers", names(scrapers) || "None yet", "torrents"),
		...listed(found, draft).map((a) =>
			row(
				a.id === "usenet-provider" ? "Providers" : "Indexers",
				(draft.sites[a.id] ?? [])
					.map((site) => nameOf(draft, a, site))
					.join(", ") || "None yet",
				"usenet",
			),
		),
		row(
			"Apps",
			<LogoRow apps={rowOf(found, draft)} className="flex-wrap" />,
			extras(found.apps, draft).length ? "extras" : "library",
		),
		// Without that login, Croft would promise something that it can't do.
		quality &&
			row(
				"Quality",
				lacks.length
					? `${quality.name}, but it needs ${list(lacks)}`
					: `${quality.name}, with ${found.quality?.name}`,
				"quality",
			),
		// Without anything to ask, there is no such step.
		hasAccounts(found, draft) &&
			row(
				"Accounts",
				skipped
					? `${skipped} skipped, add later`
					: asked(found, draft).length
						? "All added"
						: "None needed yet",
				"accounts",
			),
		row("Stored in", draft.folder ?? found.folder, "server"),
		hasPace(found, draft) &&
			row("Speed", paceName(paceOf(found, draft)), "server"),
	].filter((r) => !!r);
	return (
		<>
			<Card className="divide-y divide-line">
				{rows.map(({ title, value, step }) => (
					<div
						key={title}
						className="flex min-h-13 items-center gap-4 py-2 pr-2 pl-4"
					>
						<span className="w-28 shrink-0 text-soft">{title}</span>
						<span className="min-w-0 flex-1 break-words font-medium">
							{value}
						</span>
						<Button
							look="ghost"
							size="sm"
							onClick={() => edit(step)}
							aria-label={`Change ${title.toLowerCase()}`}
						>
							Change
						</Button>
					</div>
				))}
			</Card>
			{!plan && (
				<Card className="flex items-center gap-3 p-4 text-soft">
					<LoaderCircle
						aria-hidden
						className="size-5 animate-spin text-accent"
					/>
					Working out the steps
				</Card>
			)}
			{plan instanceof No && (
				<Card role="alert" className="border-warn/60 p-4">
					<h2 className="font-medium">Croft can't build this yet</h2>
					<p className="mt-1 break-words text-soft">{plan.message}</p>
					<Button className="mt-4" onClick={again}>
						Try again
					</Button>
				</Card>
			)}
			{plan && !(plan instanceof No) && (
				<>
					<Card className="p-4">
						<div className="mb-4 flex items-center justify-between gap-3">
							<h2 className="font-medium">What Croft will do</h2>
							<Button
								look="ghost"
								size="sm"
								onClick={() => setCommands(!commands)}
								aria-expanded={commands}
							>
								<Terminal />
								{commands ? "Hide commands" : "Show commands"}
							</Button>
						</div>
						<Steps lines={partsOf(plan.steps)} commands={commands} />
					</Card>
					<Details plan={plan} />
					<Card className="p-4">
						<ApprovalField plan={plan} approval={approval} onAgain={again} />
						{approval.isNew && (
							<p className="mt-2 text-soft text-sm">
								Croft asks for it before every change.
							</p>
						)}
					</Card>
				</>
			)}
		</>
	);
}

/** What the steps come down to. Each line opens for the whole of it. */
function Details({ plan }: { plan: Plan }) {
	const { review } = plan;
	if (!review) return null;
	const open = review.open ?? [];
	const links = [...(review.links ?? []), ...(review.accounts ?? [])];
	const access = review.access ?? [];
	const shut = review.shut ?? [];
	return (
		<Card className="divide-y divide-line overflow-hidden">
			<Detail
				title="Folders"
				value={`${review.folders.length} places`}
				lines={review.folders.map((f) => `${f.path} ${f.say}`)}
			/>
			<Detail
				title="Connections"
				value={links.length ? `${links.length} made for you` : "None"}
				lines={links}
			/>
			<Detail
				title="Ports"
				value={
					review.ports?.length
						? review.ports.map((p) => p.port).join(", ")
						: "None"
				}
				lines={(review.ports ?? []).map((p) => `${p.app} on port ${p.port}`)}
			/>
			<Detail
				title="Extra access"
				value={
					access.length
						? list(access.map((a) => a.split(" gets ")[0] ?? a))
						: "None"
				}
				lines={access}
			/>
			<Detail
				title="Opens at home"
				value={open.length ? list(open) : "Nothing"}
				lines={[
					"Other devices at home can open these.",
					shut.length
						? `Only on this server, because Croft can't set a login: ${list(shut)}.`
						: "Any other app answers only on this server.",
					"Croft opens nothing to the internet.",
				]}
			/>
			{review.warm_up && (
				<Detail
					title="Warm up"
					value="Starts on"
					lines={[
						"Croft reads the start of what you are likely to play next.",
						"That takes a few MB for each film. An app that reads ahead can take more.",
						"The Performance page has a switch and a data limit.",
					]}
				/>
			)}
			<Detail
				title="Compose file"
				value="Yours to read and edit"
				lines={[review.compose]}
			/>
			<Detail
				title="To undo"
				value="Your files stay"
				lines={[plan.undo, ...plan.back]}
			/>
			{plan.why && (
				<Detail title="Good to know" value="Read this" lines={[plan.why]} />
			)}
		</Card>
	);
}

function Detail({
	title,
	value,
	lines,
}: {
	title: string;
	value: string;
	lines: string[];
}) {
	return (
		<Collapsible.Root disabled={!lines.length}>
			<Collapsible.Trigger className="group flex min-h-13 w-full items-center gap-4 py-2 pr-4 pl-4 text-left transition-colors enabled:hover:bg-raised/50">
				<span className="w-28 shrink-0 text-soft">{title}</span>
				<span className="min-w-0 flex-1 break-words font-medium">{value}</span>
				{lines.length > 0 && (
					<ChevronRight
						aria-hidden
						className="size-4 shrink-0 text-faint transition-transform group-data-[state=open]:rotate-90"
					/>
				)}
			</Collapsible.Trigger>
			<Collapsible.Content>
				<ul className="mx-4 mb-4 divide-y divide-line rounded-control border border-line bg-canvas">
					{lines.map((line) => (
						<li
							key={line}
							className="whitespace-pre-wrap break-words px-3 py-2.5 font-mono text-soft text-xs"
						>
							{line}
						</li>
					))}
				</ul>
			</Collapsible.Content>
		</Collapsible.Root>
	);
}
