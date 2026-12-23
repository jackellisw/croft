import type { ReactNode } from "react";
import { cn } from "@/lib/utils";
import { PickMark } from "./ui/controls";

type Props = {
	kind: "radio" | "checkbox";
	group: string;
	on: boolean;
	onPick: () => void;
	icon: ReactNode;
	title: string;
	line: string;
	note?: string;
	children?: ReactNode;
};

/** A small answer, for a few in one list. */
export function PickRow({
	group,
	on,
	onPick,
	title,
	line,
}: Pick<Props, "group" | "on" | "onPick" | "title" | "line">) {
	return (
		<label
			className={cn(
				"flex cursor-pointer items-center gap-3 border-line px-3.5 py-3 text-sm not-first:border-t has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-accent has-[:focus-visible]:-outline-offset-2",
				on && "bg-accent/6",
			)}
		>
			<input
				type="radio"
				name={group}
				checked={on}
				onChange={onPick}
				className="sr-only"
			/>
			<span className="min-w-0 flex-1">
				<span className="block font-medium">{title}</span>
				<span className="text-soft">{line}</span>
			</span>
			<PickMark on={on} />
		</label>
	);
}

/** A big answer in the wizard. It is a real radio button or checkbox, so the keyboard works. */
export function Choice({
	kind,
	group,
	on,
	onPick,
	icon,
	title,
	line,
	note,
	children,
}: Props) {
	return (
		<label
			className={cn(
				"flex cursor-pointer items-center gap-4 rounded-card border bg-card p-4 transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-accent has-[:focus-visible]:outline-offset-2",
				on
					? "border-accent bg-accent/6"
					: "border-line hover:border-line-strong hover:bg-raised/50",
			)}
		>
			<input
				type={kind}
				name={group}
				checked={on}
				onChange={onPick}
				className="sr-only"
			/>
			{icon}
			<span className="min-w-0 flex-1">
				<span className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
					<span className="font-medium text-lg">{title}</span>
					{note && (
						<span className="rounded-full bg-accent/14 px-2 py-0.5 font-medium text-accent text-xs">
							{note}
						</span>
					)}
				</span>
				<span className="block text-soft">{line}</span>
				{children}
			</span>
			<PickMark on={on} square={kind === "checkbox"} />
		</label>
	);
}
