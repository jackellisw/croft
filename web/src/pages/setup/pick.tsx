import { ChevronDown } from "lucide-react";
import { type ComponentProps, type ReactNode, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { Choice } from "@/components/choice";
import { Logo } from "@/components/logo";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import {
	type Account,
	type Choice as App,
	type Choices,
	type Draft,
	isOther,
	nameOf,
	others,
} from "@/setup";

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

/** The first few of a list. The keyboard goes on where the rest opens. */
function Some({
	first,
	open,
	className,
	children,
}: {
	first: number;
	/** open is true if the person picked something further down. */
	open: boolean;
	className?: string;
	children: ReactNode[];
}) {
	const [all, setAll] = useState(open);
	const list = useRef<HTMLDivElement>(null);
	const more = children.length - first;
	const show = () => {
		flushSync(() => setAll(true));
		list.current?.querySelectorAll("input")[first]?.focus();
	};
	return (
		<>
			<div ref={list} className={cn("grid gap-3", className)}>
				{all || more <= 0 ? children : children.slice(0, first)}
			</div>
			{!all && more > 0 && (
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
export const familiar = 4;

/** Services are small cards, two beside each other. */
export const Services = (
	props: Omit<ComponentProps<typeof Some>, "className">,
) => <Some {...props} className="sm:grid-cols-2" />;

/** The services of one account to pick by name. */
export function Sites({
	account,
	lineOf,
	draft,
	change,
}: Omit<StepProps, "found"> & {
	account: Account;
	lineOf: (site: string) => string;
}) {
	const { id, known = [], many } = account;
	const picked = draft.sites[id] ?? [];
	const pick = (site: string) => {
		const rest = picked.filter((s) => s !== site);
		const next = rest.length < picked.length ? rest : [...rest, site];
		change({ sites: { ...draft.sites, [id]: many ? next : [site] } });
	};
	const other = many ? others(picked) : ["other"];
	return (
		<Services
			first={known.length > familiar ? familiar : known.length + other.length}
			open={picked.some(
				(site) =>
					isOther(site) || known.findIndex((k) => k.id === site) >= familiar,
			)}
		>
			{[...known.map((k) => k.id), ...other].map((site) => (
				<Choice
					key={site}
					kind={many ? "checkbox" : "radio"}
					group={id}
					on={picked.includes(site)}
					onPick={() => pick(site)}
					icon={null}
					title={nameOf(account, site)}
					line={isOther(site) ? "You type its address" : lineOf(site)}
				/>
			))}
		</Services>
	);
}
