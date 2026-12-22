import { CircleCheck, Coins, LoaderCircle, Undo2 } from "lucide-react";
import { useState } from "react";
import { type Open, useStore } from "@/lib/store";
import type { Picture } from "@/model";
import { No } from "@/work";
import { StatusIcon } from "./status";
import { Button } from "./ui/button";
import { Overlay } from "./ui/overlay";

type Wanted = Extract<Open, { kind: "test" }>;

/** A test changes nothing, so it needs a yes and no password. It can cost something, so it says what. */
export function TestDialog() {
	const { open, show, check } = useStore();
	const [last, setLast] = useState<Wanted>();
	const [found, setFound] = useState<Picture | No | "running">();
	const wanted = open?.kind === "test" ? open : undefined;
	if (wanted && wanted !== last) {
		setLast(wanted);
		setFound(undefined);
	}
	const run = async () => {
		setFound("running");
		setFound(await check(true));
	};
	const close = () => show(null);
	const props = { place: "middle", open: !!wanted, onClose: close } as const;
	if (found === "running")
		return (
			<Overlay
				{...props}
				title="Testing playback"
				line="Croft reads the start of one film."
			>
				<p role="status" className="flex items-center gap-3 text-soft">
					<LoaderCircle
						aria-hidden
						className="size-5 animate-spin text-accent"
					/>
					This can take a minute
				</p>
			</Overlay>
		);
	if (found) {
		const no = found instanceof No ? found : undefined;
		const now = found instanceof No ? undefined : found;
		const route = now?.routes.find((r) => r.id === last?.route) ?? now;
		const line = route && "line" in route ? route.line : now?.headline;
		const plays = route?.health === "ok";
		return (
			<Overlay
				{...props}
				title={plays ? "The film plays" : (line ?? "Croft couldn't test it")}
				line={no?.message ?? "Croft checked it just now."}
				before={
					plays ? (
						<CircleCheck className="mt-1 size-8 shrink-0 text-ok" />
					) : (
						<StatusIcon
							health={route?.health ?? "unknown"}
							className="mt-1 size-8"
						/>
					)
				}
				footer={
					<Button look="primary" onClick={close} className="ml-auto">
						Done
					</Button>
				}
			/>
		);
	}
	return (
		<Overlay
			{...props}
			title="Test playback"
			line="Croft reads the start of one film, the way your TV would."
			footer={
				<Button look="primary" onClick={run} className="ml-auto">
					Test playback
				</Button>
			}
		>
			<dl className="divide-y divide-line rounded-card border border-line text-sm">
				<div className="flex gap-3 px-3.5 py-3">
					<Coins aria-hidden className="mt-0.5 size-4 shrink-0 text-faint" />
					<dt className="w-28 shrink-0 text-soft">Uses</dt>
					<dd>{last?.costs || "About 1 MB, which a paid provider counts"}</dd>
				</div>
				<div className="flex gap-3 px-3.5 py-3">
					<Undo2 aria-hidden className="mt-0.5 size-4 shrink-0 text-faint" />
					<dt className="w-28 shrink-0 text-soft">To undo</dt>
					<dd>Nothing to undo. A test changes nothing.</dd>
				</div>
			</dl>
		</Overlay>
	);
}
