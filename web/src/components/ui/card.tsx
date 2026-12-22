import type { ComponentProps, ReactNode } from "react";
import { cn } from "@/lib/utils";

export function Card({ className, ...props }: ComponentProps<"div">) {
	return (
		<div
			className={cn(
				"rounded-card border border-line bg-card shadow-card",
				className,
			)}
			{...props}
		/>
	);
}

/** A titled part of a page. The action sits at the end of the title's line. */
export function Section({
	title,
	count,
	action,
	className,
	children,
}: {
	title: string;
	count?: number;
	action?: ReactNode;
	className?: string;
	children: ReactNode;
}) {
	return (
		<section className={cn("flex min-w-0 flex-col", className)}>
			<div className="mb-2 flex min-h-8 items-center gap-2 pl-0.5">
				<h2 className="font-semibold">{title}</h2>
				{count !== undefined && (
					<span className="text-faint text-sm tabular-nums">{count}</span>
				)}
				<div className="ml-auto has-[a,button]:-mr-3">{action}</div>
			</div>
			{children}
		</section>
	);
}

/** A group of rows with its name beside it on wide screens, and above it on phones. */
export function Group({
	title,
	line,
	children,
}: {
	title: string;
	line?: string;
	children: ReactNode;
}) {
	return (
		<section className="grid gap-x-6 gap-y-2 xl:grid-cols-[9.5rem_minmax(0,1fr)]">
			<div className="px-0.5 xl:pt-4">
				<h2 className="font-medium text-soft">{title}</h2>
				{line && <p className="mt-0.5 text-faint text-sm">{line}</p>}
			</div>
			{children}
		</section>
	);
}

export function PageHead({
	title,
	line,
	children,
}: {
	title: string;
	line: ReactNode;
	children?: ReactNode;
}) {
	return (
		<header className="flex flex-wrap items-end justify-between gap-x-6 gap-y-4">
			<div>
				<h1 className="font-semibold text-2xl tracking-tight">{title}</h1>
				<p className="mt-0.5 text-soft">{line}</p>
			</div>
			{children && (
				<div className="flex items-center gap-2 max-sm:w-full max-sm:flex-wrap">
					{children}
				</div>
			)}
		</header>
	);
}

export function Empty({
	icon,
	title,
	line,
	heading,
	children,
}: {
	icon: ReactNode;
	title: string;
	line: string;
	/** True if this is all there is on the page. */
	heading?: boolean;
	children?: ReactNode;
}) {
	const Title = heading ? "h1" : "p";
	return (
		<div className="flex flex-col items-center gap-1 px-6 py-14 text-center">
			<div className="mb-3 text-faint [&_svg]:size-7 [&_svg]:stroke-[1.5]">
				{icon}
			</div>
			<Title className="font-medium">{title}</Title>
			<p className="max-w-[60ch] break-words text-soft text-sm">{line}</p>
			{children && <div className="mt-4">{children}</div>}
		</div>
	);
}
