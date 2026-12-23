import { ChevronDown } from "lucide-react";
import { type ReactNode, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { without } from "@/another";
import { Choice, PickRow } from "@/components/choice";
import { Logo } from "@/components/logo";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import type { Account, Choice as App, Choices, Draft } from "@/setup";
import { Another } from "./another";

export type StepProps = {
	found: Choices;
	draft: Draft;
	change: (next: Partial<Draft>) => void;
};

export const logoOf = ({ id, name }: { id: string; name: string }) => ({
	pack: id,
	name,
});

/** Two or three apps on top of each other, beside what they do together. */
export const Logos = ({ apps }: { apps: App[] }) => (
	<span className="flex w-18 shrink-0 justify-center -space-x-3">
		{apps.map((a) => (
			<Logo key={a.id} app={logoOf(a)} className="size-11 ring-2 ring-card" />
		))}
	</span>
);

/** A question inside a step. */
export function Question({ title, line }: { title: string; line?: string }) {
	return (
		<div className="mt-6 mb-1 first:mt-0">
			<h2 className="font-semibold text-lg">{title}</h2>
			{line && <p className="text-soft">{line}</p>}
		</div>
	);
}

type SomeProps = {
	first: number;
	/** open is true if the person picked something further down. */
	open: boolean;
	children: ReactNode[];
};

/** useSome shows the first few of a list. The keyboard goes on where the rest opens. */
function useSome({ first, open, children }: SomeProps) {
	const [all, setAll] = useState(open);
	const list = useRef<HTMLDivElement>(null);
	const more = all ? 0 : Math.max(children.length - first, 0);
	const show = () => {
		flushSync(() => setAll(true));
		list.current?.querySelectorAll("input")[first]?.focus();
	};
	return {
		list,
		more,
		show,
		shown: more ? children.slice(0, first) : children,
	};
}

function Some(props: SomeProps) {
	const { list, more, show, shown } = useSome(props);
	return (
		<>
			<div ref={list} className="grid gap-3">
				{shown}
			</div>
			{more > 0 && (
				<Button look="ghost" className="self-start" onClick={show}>
					<ChevronDown />
					Show {more} more
				</Button>
			)}
		</>
	);
}

/** Up to this many apps fit without hiding any. */
const few = 3;

/** The apps for one job, with the usual one first. */
export function Apps({
	kind,
	group,
	apps,
	on,
	onPick,
	best = "Best for most",
	lineOf = (a) => a.short,
	size = "size-12",
}: {
	kind: "radio" | "checkbox";
	group: string;
	apps: App[];
	on: App[];
	onPick: (app: App) => void;
	/** best is what to call the usual one, if there is one that stands out. */
	best?: string;
	lineOf?: (app: App) => string;
	size?: string;
}) {
	const first = apps.length > few ? 1 : apps.length;
	return (
		<Some first={first} open={apps.slice(first).some((a) => on.includes(a))}>
			{apps.map((a, i) => (
				<Choice
					key={a.id}
					kind={kind}
					group={group}
					on={on.includes(a)}
					onPick={() => onPick(a)}
					icon={<Logo app={logoOf(a)} className={size} />}
					title={a.name}
					line={lineOf(a)}
					note={a.usual && i === 0 ? best : undefined}
				/>
			))}
		</Some>
	);
}

/** As many services as a person sees at first. */
export const familiar = 3;

/** Services are rows in one card. */
export function Services({
	label,
	...props
}: Omit<SomeProps, "first"> & { label: string }) {
	const { list, more, show, shown } = useSome({ ...props, first: familiar });
	return (
		<Card role="group" aria-label={label} className="overflow-hidden">
			<div ref={list}>{shown}</div>
			{more > 0 && (
				<Button
					look="ghost"
					className="h-11 w-full rounded-none border-line border-t focus-visible:-outline-offset-2"
					onClick={show}
				>
					Show {more} more
				</Button>
			)}
		</Card>
	);
}

/** The services of one account to pick by name, and those that the person adds. */
export function Sites({
	account,
	label,
	draft,
	change,
}: Omit<StepProps, "found"> & { account: Account; label: string }) {
	const { id, known = [] } = account;
	const picked = draft.sites[id] ?? [];
	const pick = (site: string) =>
		change(
			picked.includes(site)
				? without(draft, account, site)
				: { sites: { ...draft.sites, [id]: [...picked, site] } },
		);
	return (
		<>
			<Services
				label={label}
				open={known.slice(familiar).some((k) => picked.includes(k.id))}
			>
				{known.map((k) => (
					<PickRow
						key={k.id}
						kind="checkbox"
						group={id}
						on={picked.includes(k.id)}
						onPick={() => pick(k.id)}
						title={k.name}
						line={k.site}
					/>
				))}
			</Services>
			<Another account={account} draft={draft} change={change} />
		</>
	);
}
