import type { ReactNode } from "react";
import { useLast, useMedia } from "@/lib/hooks";
import { linkTo, useRoute } from "@/lib/router";
import { cn } from "@/lib/utils";
import { Card } from "./ui/card";
import { Overlay } from "./ui/overlay";

/** One row of a list whose details show beside it. */
export function PickRow({
	page,
	id,
	picked,
	children,
}: {
	page: string;
	id: string;
	picked: boolean;
	children: ReactNode;
}) {
	return (
		<a
			href={linkTo(page, id)}
			aria-current={picked ? "true" : undefined}
			className={cn(
				"flex min-h-14 items-center gap-3 rounded-[0.5625rem] px-3 py-2.5 transition-colors hover:bg-raised/50",
				picked && "lg:bg-raised lg:hover:bg-raised",
			)}
		>
			{children}
		</a>
	);
}

type Props<T> = {
	page: string;
	items: T[];
	/** Something that isn't in the list, made from what is picked in the address. */
	other?: (id: string) => T | undefined;
	idOf: (item: T) => string;
	titleOf: (item: T) => string;
	list: (picked: T | undefined) => ReactNode;
	detail: (item: T) => ReactNode;
};

/** A list with the picked item beside it. On smaller screens the item opens over the list. */
export function ListDetail<T>({
	page,
	items,
	other,
	idOf,
	titleOf,
	list,
	detail,
}: Props<T>) {
	const { path, pick } = useRoute();
	const wide = useMedia("(min-width: 64rem)");
	const chosen =
		path === page && pick
			? (items.find((i) => idOf(i) === pick) ?? other?.(pick))
			: undefined;
	const shown = useLast(chosen);
	const beside = chosen ?? items[0];
	return (
		<div className="grid items-start gap-6 lg:grid-cols-[20rem_minmax(0,1fr)] xl:grid-cols-[28rem_minmax(0,1fr)]">
			<div className="min-w-0">{list(beside)}</div>
			{wide ? (
				beside && (
					<Card className="sticky top-20 overflow-hidden">
						<div key={idOf(beside)} className="animate-fade-in p-6">
							<h2 className="mb-5 break-words font-semibold text-xl tracking-tight">
								{titleOf(beside)}
							</h2>
							{detail(beside)}
						</div>
					</Card>
				)
			) : (
				<Overlay
					place="side"
					open={!!chosen}
					onClose={() => {
						location.hash = linkTo(page);
					}}
					title={shown ? titleOf(shown) : ""}
				>
					{shown && <div key={idOf(shown)}>{detail(shown)}</div>}
				</Overlay>
			)}
		</div>
	);
}
