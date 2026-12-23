import { X } from "lucide-react";
import { Dialog } from "radix-ui";
import { type ReactNode, useEffect } from "react";
import { cn } from "@/lib/utils";
import { Button } from "./button";

const places = {
	side: "md:inset-y-2 md:right-2 md:w-[29rem] md:data-[state=closed]:animate-sheet-out md:data-[state=open]:animate-sheet-in",
	middle:
		"md:top-1/2 md:left-1/2 md:max-h-[calc(100dvh-4rem)] md:w-[33rem] md:-translate-x-1/2 md:-translate-y-1/2 md:rounded-panel",
};

/** Keeps the page behind a dialog still. Radix does this with a <style> tag, which Croft's
    security header blocks. The space on the right is where the scrollbar was. */
function useStillPage(open: boolean) {
	useEffect(() => {
		if (!open) return;
		const { style, clientWidth } = document.documentElement;
		style.paddingRight = `${innerWidth - clientWidth}px`;
		style.overflow = "hidden";
		return () => {
			style.paddingRight = "";
			style.overflow = "";
		};
	}, [open]);
}

/** Where the keyboard was on the page. One panel can lead to another, and they share this. */
let place: Element | null = null;

function start(e: Event) {
	const now = document.activeElement;
	// The panel that led here can be gone already, and then nothing has the keyboard.
	if (now !== document.body && !now?.closest("[role=dialog]")) place = now;
	// A person who comes back goes on at the button that they left with.
	const left =
		e.currentTarget instanceof Element &&
		e.currentTarget.querySelector<HTMLElement>("[data-back]");
	if (!left) return;
	e.preventDefault();
	left.focus();
}

function goBack(e: Event) {
	e.preventDefault();
	// Another panel may have opened, and then the keyboard is there.
	if (document.activeElement !== document.body) return;
	if (place instanceof HTMLElement) place.focus({ preventScroll: true });
}

type Props = {
	place: keyof typeof places;
	open: boolean;
	onClose: () => void;
	title: string;
	line?: string;
	before?: ReactNode;
	footer?: ReactNode;
	children?: ReactNode;
};

/** A panel over the page. On phones both kinds come up from the bottom. */
export function Overlay({
	place,
	open,
	onClose,
	title,
	line,
	before,
	footer,
	children,
}: Props) {
	useStillPage(open);
	return (
		<Dialog.Root open={open} onOpenChange={(next) => !next && onClose()}>
			<Dialog.Portal>
				{/* A plain div, because Dialog.Overlay would add a <style> tag. */}
				<div
					aria-hidden
					data-state={open ? "open" : "closed"}
					className="fixed inset-0 z-40 bg-[oklch(0.1_0.01_240/55%)] data-[state=closed]:animate-fade-out data-[state=open]:animate-fade-in"
				/>
				<Dialog.Content
					onOpenAutoFocus={start}
					onCloseAutoFocus={goBack}
					{...(line ? {} : { "aria-describedby": undefined })}
					className={cn(
						"fixed z-50 flex flex-col overflow-hidden rounded-panel bg-card shadow-float outline-none data-[state=closed]:animate-rise-out data-[state=open]:animate-rise-in max-md:inset-x-0 max-md:bottom-0 max-md:max-h-[92dvh] max-md:rounded-b-none",
						places[place],
					)}
				>
					<div className="flex items-start gap-3.5 border-line border-b p-5">
						{before}
						<div className="min-w-0 flex-1 self-center">
							<Dialog.Title className="font-semibold text-lg tracking-tight">
								{title}
							</Dialog.Title>
							{line && (
								<Dialog.Description className="mt-0.5 text-soft">
									{line}
								</Dialog.Description>
							)}
						</div>
						<Dialog.Close asChild>
							<Button
								look="ghost"
								size="icon"
								className="-mt-1 -mr-1.5"
								aria-label="Close"
							>
								<X />
							</Button>
						</Dialog.Close>
					</div>
					{children && (
						<div className="flex-1 overflow-y-auto overscroll-contain p-5">
							{children}
						</div>
					)}
					{footer && (
						<div className="flex flex-wrap items-center gap-2 border-line border-t p-4 max-md:pb-[max(1rem,env(safe-area-inset-bottom))]">
							{footer}
						</div>
					)}
				</Dialog.Content>
			</Dialog.Portal>
		</Dialog.Root>
	);
}
