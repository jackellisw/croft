import { Check } from "lucide-react";
import { type ReactNode, useState } from "react";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { cn } from "@/lib/utils";
import {
	type Account,
	answer,
	asked,
	type Choice,
	type Choices,
	chosen,
	type Draft,
	filled,
	has,
} from "@/setup";
import { list } from "@/words";
import type { StepProps } from "./steps";

/** What each account is for, in fewer words than Croft's own. */
const why: Record<string, string> = {
	login: "One login for the apps that need one",
	"usenet-provider": "Where the files come from",
	"usenet-indexer": "Where your apps look for films",
};

const takersOf = (found: Choices, draft: Draft) =>
	chosen(found.apps, draft).filter((a) => a.takes);

/** What is still empty. An account can wait, and a file that an app takes can't. */
export function missing(found: Choices, draft: Draft) {
	const accounts = asked(found, draft);
	const takers = takersOf(found, draft);
	const names = takers.flatMap((a) => a.takes?.name ?? []);
	return {
		skipped: accounts.filter((a) => filled(draft, a) !== "all").length,
		blocked:
			accounts.some((a) => filled(draft, a) === "some") ||
			takers.some((a) => !draft.typed[a.id]),
		/** What to say if the person can't skip everything. */
		must: names.length
			? `Croft needs ${list(names).replace("Your", "your")} now. The rest can wait.`
			: "",
	};
}

/** later names what Croft can't put in the chosen apps, so the person does it there. */
function later(found: Choices, draft: Draft) {
	const ids = asked(found, draft).map((a) => a.id);
	return [
		has(draft, "usenet") &&
			!ids.includes("usenet-provider") &&
			"your usenet provider",
		has(draft, "usenet") && !ids.includes("usenet-indexer") && "your indexer",
		has(draft, "torrents") && "your torrent site",
	].filter((s) => s !== false);
}

export function Accounts(props: StepProps) {
	const { found, draft } = props;
	const rest = later(found, draft);
	return (
		<>
			{takersOf(found, draft).map((a) => (
				<Handing key={a.id} app={a} {...props} />
			))}
			{asked(found, draft).map((a) => (
				<Typing key={a.id} account={a} {...props} />
			))}
			{rest.length > 0 && (
				<p className="mt-1 pl-0.5 text-soft text-sm">
					You add {list(rest)} in the apps, once they run.
				</p>
			)}
		</>
	);
}

/** One thing to hand over. It opens below its line. */
function Item({
	name,
	line,
	added,
	open,
	onOpen,
	onRemove,
	children,
}: {
	name: string;
	line: string;
	added: boolean;
	open: boolean;
	onOpen: () => void;
	onRemove: () => void;
	children: ReactNode;
}) {
	return (
		<Card>
			<div className="flex items-center gap-4 p-4">
				<span
					className={cn(
						"grid size-8 shrink-0 place-items-center rounded-full",
						added
							? "bg-accent text-on-accent"
							: "border border-faint/70 border-dashed",
					)}
				>
					{added && <Check aria-hidden className="size-4 stroke-3" />}
				</span>
				<div className="min-w-0 flex-1">
					<h2 className="font-medium text-lg">{name}</h2>
					<p className="break-words text-soft">{line}</p>
				</div>
				{!open && (
					<Button
						size="sm"
						look={added ? "ghost" : "secondary"}
						onClick={added ? onRemove : onOpen}
						aria-label={`${added ? "Remove" : "Add"} ${name.toLowerCase()}`}
					>
						{added ? "Remove" : "Add"}
					</Button>
				)}
			</div>
			{open && (
				<div className="animate-fade-in border-line border-t p-4">
					{children}
				</div>
			)}
		</Card>
	);
}

/** Typing is one account. An empty one is fine, and half of one isn't. */
function Typing({ account, draft, change }: StepProps & { account: Account }) {
	const how = filled(draft, account);
	const [open, setOpen] = useState(how === "some");
	const added = how === "all" && !open;
	const forget = () => {
		const ids = account.fields.map((f) => `${account.id}.${f.id}`);
		change({
			answers: Object.fromEntries(
				Object.entries(draft.answers).filter(([id]) => !ids.includes(id)),
			),
		});
		setOpen(false);
	};
	return (
		<Item
			name={account.name}
			line={added ? "Added" : (why[account.id] ?? "For your apps")}
			added={added}
			open={open}
			onOpen={() => setOpen(true)}
			onRemove={forget}
		>
			<form
				className="grid gap-4 sm:grid-cols-2"
				onSubmit={(e) => {
					e.preventDefault();
					setOpen(false);
				}}
			>
				<p className="text-soft text-sm sm:col-span-2">{account.say}</p>
				{answer(draft, account).map(([id, value], i) => {
					const field = account.fields[i];
					return (
						field && (
							<Field
								key={id}
								label={field.name}
								note={field.note || undefined}
								required
								type={field.secret ? "password" : "text"}
								autoComplete={field.secret ? "new-password" : "off"}
								value={value}
								onChange={(e) =>
									change({
										answers: { ...draft.answers, [id]: e.target.value },
									})
								}
							/>
						)
					);
				})}
				<div className="flex items-center gap-2 sm:col-span-2 sm:justify-end">
					<p role="status" className="mr-auto text-sm text-soft">
						{how === "some" && "Fill in the rest too, or press Cancel."}
					</p>
					<Button look="ghost" onClick={forget}>
						Cancel
					</Button>
					<Button type="submit">Add account</Button>
				</div>
			</form>
		</Item>
	);
}

/** tooBig is far more than any file that Croft asks for. */
const tooBig = 32 * 1024;

/** Handing is a file that an app can't work without. It holds a key, so the page never shows it. */
function Handing({ app, draft, change }: StepProps & { app: Choice }) {
	const [open, setOpen] = useState(false);
	const [refused, setRefused] = useState("");
	const given = draft.typed[app.id];
	const { takes } = app;
	if (!takes) return null;
	const { [app.id]: _, ...others } = draft.typed;
	const read = async (file?: File) => {
		setRefused("");
		if (!file) return;
		if (file.size > tooBig)
			return setRefused("This file is too big to be the right one.");
		change({
			typed: {
				...others,
				[app.id]: { name: file.name, text: await file.text() },
			},
		});
		setOpen(false);
	};
	return (
		<Item
			name={takes.name}
			line={
				given
					? `Croft has ${given.name}`
					: `Needs its ${takes.file}, or turn it off in Extras`
			}
			added={!!given}
			open={open}
			onOpen={() => setOpen(true)}
			onRemove={() => change({ typed: others })}
		>
			<p className="mb-4 text-soft text-sm">{takes.say}</p>
			<Field
				label={takes.file}
				type="file"
				error={refused || undefined}
				aria-invalid={!!refused || undefined}
				onChange={(e) => read(e.target.files?.[0])}
			/>
			<div className="mt-4 flex justify-end">
				<Button look="ghost" onClick={() => setOpen(false)}>
					Cancel
				</Button>
			</div>
		</Item>
	);
}
