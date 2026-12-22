import { ArrowUpRight, ChevronDown } from "lucide-react";
import { useState } from "react";
import { fitsNote, type Pace, paceName, paces } from "@/lib/pace";
import { type Open, useStore } from "@/lib/store";
import { cn } from "@/lib/utils";
import type { Performance } from "@/model";
import { Logo } from "./logo";
import { Status } from "./status";
import { Button } from "./ui/button";
import { Card, Section } from "./ui/card";
import { PickMark } from "./ui/controls";
import { Field } from "./ui/field";
import { Overlay } from "./ui/overlay";

type Speed = NonNullable<Performance["speed"]>;

/** How much of the server the apps may use. Choosing one shows the whole plan first. */
export function SpeedSetting({ speed }: { speed: Speed }) {
	const { show } = useStore();
	const [opened, setOpened] = useState(false);
	const { now, fits, changes, rows } = speed;
	const open = opened || !changes;
	const chosen = now === "custom" || !now ? undefined : now;
	return (
		<Section
			title="Speed setting"
			action={
				changes && (
					<span className="flex items-center gap-2">
						{now === "custom" && (
							<span className="text-soft text-sm">Custom</span>
						)}
						{!now && <Status health="unknown">Can't tell</Status>}
						<Button
							look="ghost"
							size="sm"
							aria-expanded={open}
							onClick={() => setOpened(!opened)}
						>
							{open ? "Hide what it sets" : "See what it sets"}
							<ChevronDown
								className={cn("transition-transform", open && "rotate-180")}
							/>
						</Button>
					</span>
				)
			}
		>
			{changes && (
				<div className="grid gap-3 md:grid-cols-3">
					{paces.map(({ id, name, line, Icon }) => (
						<button
							key={id}
							type="button"
							aria-pressed={chosen === id}
							onClick={() =>
								chosen !== id &&
								show({
									kind: "plan",
									ask: { kind: "pace", of: id, reads: false },
								})
							}
							className={cn(
								"flex items-center gap-4 rounded-card border p-4 text-left transition-colors",
								chosen === id
									? "border-accent bg-accent/6"
									: "border-line bg-card hover:border-line-strong hover:bg-raised/50",
							)}
						>
							<Icon aria-hidden className="size-5 shrink-0 text-soft" />
							<span className="min-w-0 flex-1">
								<span className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
									<span className="font-medium">{name}</span>
									{fits === id && (
										<span className="rounded-full bg-accent/14 px-2 py-0.5 font-medium text-accent text-xs">
											{fitsNote}
										</span>
									)}
								</span>
								<span className="block text-soft text-sm">{line}</span>
							</span>
							<PickMark on={chosen === id} square={false} />
						</button>
					))}
				</div>
			)}
			{open && (
				<Card
					className={cn(
						"animate-fade-in divide-y divide-line",
						changes && "mt-3",
					)}
				>
					{rows.map((row) => (
						<Row
							key={row.container + row.name}
							row={row}
							pace={chosen ?? (fits || "fastest")}
						/>
					))}
				</Card>
			)}
		</Section>
	);
}

/** One setting as it is now. If that isn't what the speed sets, the line says so. */
function Row({ row, pace }: { row: Speed["rows"][number]; pace: Pace }) {
	const { app, pack, name, now, wants, fits, why } = row;
	return (
		<div className="flex items-center gap-3 px-4 py-3">
			<Logo app={{ pack, name: app }} className="size-7" />
			<div className="min-w-0 flex-1 break-words">
				<p>
					<span className="font-medium">{app}</span>{" "}
					<span className="text-soft">
						{name.charAt(0).toLowerCase() + name.slice(1)}
					</span>
				</p>
				{why && <p className="text-soft text-sm">{why}</p>}
			</div>
			<div className="max-w-[45%] shrink-0 text-right tabular-nums">
				{now ? <p>{now}</p> : <Status health="unknown">Not seen</Status>}
				{!fits.includes(pace) && (
					<p className="text-soft text-sm">
						{paceName(pace)}: {wants[pace]}
					</p>
				)}
			</div>
		</div>
	);
}

type Tip = Performance["tips"][number];

/** A plan can allow more connections than the apps use. Only the person can know that. */
export function ConnectionsTip({ tip }: { tip: Tip }) {
	const { show } = useStore();
	const { title, line, helps, provider = "", name = "", pack = "" } = tip;
	return (
		<div className="flex min-h-16 items-center gap-x-3.5 px-4 py-3">
			<Logo app={{ pack, name: title }} />
			<div className="min-w-0 flex-1 break-words">
				<p className="font-medium">{title}</p>
				<p className="text-soft text-sm">{line}</p>
			</div>
			<span className="flex items-center gap-1 text-soft text-sm max-sm:hidden">
				<ArrowUpRight aria-hidden className="size-4 text-accent" />
				{helps}
			</span>
			<Button
				size="sm"
				onClick={() => show({ kind: "connections", provider, name })}
			>
				Use more
			</Button>
		</div>
	);
}

const most = 500;

/** ConnectionsDialog asks for the number in the person's plan, and then shows Croft's plan to use it. */
export function ConnectionsDialog() {
	const { open, show } = useStore();
	const [last, setLast] = useState<Open>();
	const [typed, setTyped] = useState("");
	const wanted = open?.kind === "connections" ? open : undefined;
	if (wanted && wanted !== last) {
		setLast(wanted);
		setTyped("");
	}
	const about = last?.kind === "connections" ? last : undefined;
	const number = /^\d{1,3}$/.test(typed.trim()) ? Number(typed) : 0;
	const fine = number > 0 && number <= most;
	return (
		<Overlay
			place="middle"
			open={!!wanted}
			onClose={() => show(null)}
			title="How many does your plan allow?"
			line={`The account page of ${about?.name} shows the number.`}
			footer={
				<Button
					look="primary"
					type="submit"
					form="connections"
					disabled={!fine}
					className="ml-auto"
				>
					See the plan
				</Button>
			}
		>
			<form
				id="connections"
				onSubmit={(e) => {
					e.preventDefault();
					if (fine && about)
						show({
							kind: "plan",
							ask: {
								kind: "connections",
								of: about.provider,
								connections: number,
								reads: false,
							},
						});
				}}
			>
				<Field
					label="Connections"
					hint={`1 to ${most}`}
					note="Your provider refuses more than your plan allows."
					inputMode="numeric"
					value={typed}
					onChange={(e) => setTyped(e.target.value)}
				/>
			</form>
		</Overlay>
	);
}
