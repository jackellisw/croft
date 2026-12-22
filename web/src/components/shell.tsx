import { type ReactNode, type Ref, useEffect, useRef } from "react";
import { Button } from "@/components/ui/button";
import { go } from "@/use-place";
import { curly } from "@/words";

type Props = {
	/** beside is what stands across from Croft's name, such as "Nothing has changed yet". */
	beside?: ReactNode;
	children: ReactNode;
};

/** Shell is the frame that every page after Home shares. Croft's name leads back. */
export function Shell({ beside, children }: Props) {
	return (
		<div className="mx-auto max-w-[744px] px-10 pt-5 pb-9 max-[480px]:px-5 max-[480px]:pt-3.5 max-[480px]:pb-7">
			<header className="flex min-h-11 items-center justify-between gap-4">
				<Button
					className="font-bold text-[17px] no-underline hover:underline"
					onClick={() => go({ page: "home" })}
				>
					Croft
				</Button>
				<div className="text-muted-foreground">{beside}</div>
			</header>
			<main>{children}</main>
		</div>
	);
}

/** Title is the one sentence a page is about. A new title takes the keyboard's place. */
export function Title({ text, note }: { text: string; note?: string }) {
	const heading = useRef<HTMLHeadingElement>(null);
	// biome-ignore lint/correctness/useExhaustiveDependencies: a new title is a new page.
	useEffect(() => {
		heading.current?.focus({ preventScroll: true });
	}, [text]);
	return (
		<>
			<Headline ref={heading}>{curly(text)}</Headline>
			{note && (
				<p className="mt-2.5 max-w-[34em] text-[17px] text-muted-foreground text-pretty wrap-anywhere">
					{curly(note)}
				</p>
			)}
		</>
	);
}

function Headline(props: {
	ref: Ref<HTMLHeadingElement>;
	children: ReactNode;
}) {
	return (
		<h1
			tabIndex={-1}
			className="mt-10 text-[clamp(29px,5.2vw,37px)] leading-[1.13] font-bold tracking-[-0.022em] text-balance outline-none wrap-anywhere narrow:mt-7"
			{...props}
		/>
	);
}
