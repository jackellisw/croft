import {
	ArrowRight,
	Box,
	CircleCheck,
	Clapperboard,
	Download,
	HardDrive,
	type LucideIcon,
	Undo2,
} from "lucide-react";
import { type ReactNode, useState } from "react";
import { CopyLine } from "@/components/copy-line";
import { Logo } from "@/components/logo";
import { Status, StatusIcon } from "@/components/status";
import { Loading, Trouble } from "@/components/trouble";
import { Button } from "@/components/ui/button";
import { Card, Empty, Section } from "@/components/ui/card";
import { Overlay } from "@/components/ui/overlay";
import { linkTo } from "@/lib/router";
import { useAnswer, useStore, useWorld } from "@/lib/store";
import { cn } from "@/lib/utils";
import type { Move as Found } from "@/model";
import { list } from "@/words";
import { type Kind, No } from "@/work";

function Head({ found }: { found: Found }) {
	const { show } = useStore();
	const { moved, gone } = found;
	const plan = (kind: Kind) =>
		show({ kind: "plan", ask: { kind, of: "", reads: false } });
	const Icon = moved ? CircleCheck : Box;
	return (
		<header className="flex flex-wrap items-center gap-x-4 gap-y-4">
			<span className="grid size-14 shrink-0 place-items-center rounded-[23%] bg-raised text-soft">
				<Icon aria-hidden className={cn("size-7", moved && "text-ok")} />
			</span>
			<div className="min-w-0 flex-1 basis-56">
				<h1 className="font-semibold text-2xl tracking-tight">
					{moved ? "You've moved" : "Move to separate apps"}
				</h1>
				<p className="mt-0.5 text-soft">
					{!moved
						? "Croft can then check, fix and update each one."
						: gone
							? "The old one isn't there any more."
							: "The old one is stopped and still complete."}
				</p>
			</div>
			<div className="flex flex-wrap gap-2 max-sm:w-full max-sm:*:flex-1">
				{moved && !gone && (
					<Button onClick={() => plan("move-back")}>
						<Undo2 />
						Go back
					</Button>
				)}
				{moved && (
					<Button look="primary" asChild>
						<a href={linkTo("/")}>Go to Home</a>
					</Button>
				)}
				{!moved && !found.why && (
					<Button look="primary" onClick={() => plan("move")}>
						See the steps
						<ArrowRight />
					</Button>
				)}
			</div>
		</header>
	);
}

/** Why nothing can move, and what helps. */
function Refused({ found }: { found: Found }) {
	return (
		<Card className="flex flex-col gap-3 p-4">
			<Status health="warning">{found.why}</Status>
			{found.command && (
				<CopyLine text={found.command} what="the command that helps" />
			)}
		</Card>
	);
}

function Apps({ found }: { found: Found }) {
	const { apps } = useWorld();
	const title = found.moved
		? "Moved over"
		: found.why
			? "Would move over"
			: "Moves over";
	return (
		<Section title={title} count={found.apps.length} className="lg:col-span-7">
			<Card>
				<ul className="grid sm:grid-cols-2">
					{found.apps.map((a, i) => {
						// The check decides how an app does. Without one, nobody knows.
						const now = apps.find((b) => b.id === a.container);
						return (
							<li
								key={a.pack}
								className={cn(
									"flex items-center gap-3.5 px-4 py-3",
									i && "border-line border-t",
									i === 1 && "sm:border-t-0",
									i % 2 && "sm:border-l",
								)}
							>
								<Logo app={a} />
								<div className="min-w-0 flex-1">
									<p className="font-medium">{a.name}</p>
									<p className="text-soft text-sm">{a.what}</p>
								</div>
								{found.moved && (
									<StatusIcon health={now?.health ?? "unknown"} />
								)}
							</li>
						);
					})}
				</ul>
			</Card>
		</Section>
	);
}

function Row({
	Icon,
	title,
	line,
	children,
}: {
	Icon: LucideIcon;
	title: string;
	line: string;
	children?: ReactNode;
}) {
	return (
		<li className="flex min-h-14 items-center gap-3.5 px-4 py-2.5">
			<Icon aria-hidden className="size-4.5 shrink-0 text-faint" />
			<div className="min-w-0 flex-1">
				<p className="font-medium">{title}</p>
				<p className="break-words text-soft text-sm">{line}</p>
			</div>
			{children}
		</li>
	);
}

const count = (n: number, one: string) => `${n} ${one}${n === 1 ? "" : "s"}`;

/** What Croft leaves in the old container, and where it couldn't look. */
function Behind({ found }: { found: Found }) {
	const [open, setOpen] = useState(false);
	const { stay, unseen } = found;
	if (!stay.length && !unseen.length) return null;
	const lines = [
		stay.length &&
			`${count(stay.length, "app")} ${stay.length === 1 ? "stays" : "stay"} behind`,
		unseen.length && `${count(unseen.length, "folder")} not checked`,
	];
	return (
		<Row
			Icon={Download}
			title="In the old one"
			line={list(lines.filter((l) => typeof l === "string"))}
		>
			<Button size="sm" onClick={() => setOpen(true)}>
				See them
			</Button>
			<Overlay
				place="middle"
				open={open}
				onClose={() => setOpen(false)}
				title="These stay behind"
				line="They stop with the old one."
				footer={
					<Button
						look="primary"
						onClick={() => setOpen(false)}
						className="ml-auto"
					>
						Close
					</Button>
				}
			>
				<ul className="divide-y divide-line rounded-card border border-line">
					{stay.map((a) => (
						<li key={a.pack} className="flex items-center gap-3.5 px-3.5 py-3">
							<Logo app={a} />
							<div className="min-w-0 flex-1">
								<p className="font-medium">{a.name}</p>
								<p className="break-words text-soft text-sm">{a.why}</p>
							</div>
						</li>
					))}
					{unseen.map((folder) => (
						<li key={folder} className="flex items-center gap-3.5 px-3.5 py-3">
							<span className="grid size-10 shrink-0 place-items-center">
								<StatusIcon health="unknown" />
							</span>
							<div className="min-w-0 flex-1">
								<p className="break-all font-medium">{folder}</p>
								<p className="text-soft text-sm">Croft can't look in here</p>
							</div>
						</li>
					))}
				</ul>
			</Overlay>
		</Row>
	);
}

/** From one container that holds several apps to a container for each. */
export function Move() {
	const found = useAnswer("move");
	const { renew } = useStore();
	if (!found) return <Loading>Looking for your apps</Loading>;
	if (found instanceof No)
		return (
			<Trouble
				title="Croft couldn't look for your apps"
				no={found}
				onAgain={() => renew("move")}
			/>
		);
	if (!found.container)
		return (
			<Card>
				<Empty
					icon={<Box />}
					title={
						found.unseen.length
							? "Croft can't tell whether something can move"
							: "Nothing to move here"
					}
					line={
						found.unseen.length
							? `It couldn't look into ${list(found.unseen)}.`
							: "Croft found no container that holds several apps."
					}
					heading
				/>
			</Card>
		);
	return (
		<>
			<Head found={found} />
			{found.why && <Refused found={found} />}
			<div className="grid items-start gap-x-6 gap-y-8 lg:grid-cols-12">
				{found.apps.length > 0 && <Apps found={found} />}
				<Section title="Good to know" className="lg:col-span-5">
					<Card>
						<ul className="divide-y divide-line">
							<Row
								Icon={Clapperboard}
								title="Your films"
								line={found.moved ? "Didn't move" : "Don't move"}
							/>
							{found.folder && (
								<Row
									Icon={HardDrive}
									title="New folder"
									line={
										found.moved || !found.room
											? found.folder
											: `${found.folder}, ${found.room}`
									}
								/>
							)}
							<Behind found={found} />
						</ul>
					</Card>
				</Section>
			</div>
		</>
	);
}
