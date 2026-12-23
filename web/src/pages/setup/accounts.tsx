import { Check } from "lucide-react";
import { type ReactNode, useState } from "react";
import { LogoRow } from "@/components/logo";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Switch } from "@/components/ui/controls";
import { Field, Select } from "@/components/ui/field";
import { cn } from "@/lib/utils";
import {
	answer,
	asked,
	type Choice,
	type Choices,
	chosen,
	type Draft,
	type Entry,
	entries,
	filled,
	has,
	login,
	type Role,
	roleOf,
	stackOf,
	withRole,
} from "@/setup";
import { list } from "@/words";
import type { StepProps } from "./pick";

/** What each account is for, in fewer words than Croft's own. A service has a name of its own, so
    its line says what it is. */
const why: Record<string, string> = {
	"usenet-provider": "Where the files come from",
	"usenet-indexer": "Where your apps look for files",
	"usenet-provider@": "Usenet provider",
	"usenet-indexer@": "Usenet indexer",
	debrid: "Streams your torrents",
	"debrid-account": "Streams your torrents",
};

function whyOf(found: Choices, draft: Draft, e: Entry) {
	const users = stackOf(found, draft).filter((a) => a.accounts.includes(e.of));
	const say =
		e.why ??
		why[e.site ? `${e.of}@` : e.of] ??
		`${e.of.startsWith("sign-in-") ? "Unlocks the download of" : "For"} ${list(users.map((a) => a.name))}`;
	return roleOf(draft, e) === "backup" ? `${say}, as a backup` : say;
}

/** within is a name inside a sentence. */
export const within = (name: string) => name.replace(/^Your/, "your");

const takersOf = (found: Choices, draft: Draft) =>
	chosen(found.apps, draft).filter((a) => a.takes);

/** What is still empty. Most accounts can wait. What an app needs to start can't. */
export function missing(found: Choices, draft: Draft) {
	const accounts = asked(found, draft);
	const takers = takersOf(found, draft);
	const needed = accounts.filter((a) => a.needed);
	const names = [
		...takers.flatMap((a) => a.takes?.name ?? []),
		...needed.map((a) => a.name),
	];
	return {
		skipped: accounts.filter((a) => filled(draft, a) !== "all").length,
		blocked:
			accounts.some((a) => filled(draft, a) === "some") ||
			needed.some((a) => filled(draft, a) !== "all") ||
			takers.some((a) => !draft.typed[a.id]),
		/** What to say if the person can't skip everything. */
		must: names.length
			? `Croft needs ${list(names.map(within))} now. The rest can wait.`
			: "",
	};
}

/** later names what the person does in the apps, because Croft can't or doesn't know theirs. */
function later(found: Choices, draft: Draft) {
	const ids = entries(found, draft).map((a) => a.of);
	return [
		has(draft, "usenet") &&
			!ids.includes("usenet-provider") &&
			"your usenet provider",
		has(draft, "usenet") && !ids.includes("usenet-indexer") && "your indexer",
		has(draft, "torrents") && "your torrent site",
	].filter((s) => s !== false);
}

/** hasAccounts says whether this step has anything to show. */
export const hasAccounts = (found: Choices, draft: Draft) =>
	takersOf(found, draft).length +
		asked(found, draft).length +
		later(found, draft).length >
	0;

export function Accounts(props: StepProps) {
	const { found, draft } = props;
	const rest = later(found, draft);
	return (
		<>
			{takersOf(found, draft).map((a) => (
				<Handing key={a.id} app={a} {...props} />
			))}
			{asked(found, draft).map((a) =>
				a.of === login ? (
					<OneLogin key={a.id} account={a} {...props} />
				) : (
					<Typing key={a.id} account={a} {...props} />
				),
			)}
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
						aria-label={`${added ? "Remove" : "Add"} ${within(name)}`}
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

/** OneLogin is the login that a person makes up. Croft puts it in all of these apps. */
function OneLogin({
	account,
	found,
	draft,
	change,
}: StepProps & { account: Entry }) {
	const users = stackOf(found, draft).filter((a) =>
		a.accounts.includes(account.of),
	);
	return (
		<Card className="divide-y divide-line">
			<div className="p-4">
				<h2 className="font-medium text-lg">{account.name}</h2>
				<LogoRow
					apps={users.map(({ id, name }) => ({ id, pack: id, name }))}
					className="mt-2 flex-wrap"
				/>
			</div>
			<div className="grid gap-4 p-4 sm:grid-cols-2">
				{answer(draft, account).map(([id, value], i) => {
					const field = account.fields[i];
					return (
						field && (
							<Answer
								key={id}
								field={field}
								value={value}
								onValue={(next) =>
									change({ answers: { ...draft.answers, [id]: next } })
								}
							/>
						)
					);
				})}
				<p
					role="status"
					className="text-sm text-soft empty:hidden sm:col-span-2"
				>
					{filled(draft, account) === "some" &&
						"Fill in both, or leave both empty."}
				</p>
			</div>
			<div className="flex items-center justify-between gap-4 p-4">
				<div>
					<p className="font-medium">Open on your home network</p>
					<p className="text-soft text-sm">
						From your phone or laptop, with this login
					</p>
				</div>
				<Switch
					label="Open on your home network"
					checked={draft.home}
					onChange={(home) => change({ home })}
				/>
			</div>
		</Card>
	);
}

/** Typing is one account. An empty one is fine, and half of one isn't. */
function Typing({
	account,
	found,
	draft,
	change,
}: StepProps & { account: Entry }) {
	const role = roleOf(draft, account);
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
			line={added ? "Added" : whyOf(found, draft, account)}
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
				{account.say && (
					<p className="text-soft text-sm sm:col-span-2">{account.say}</p>
				)}
				{role && (
					<Select
						label="Use it as"
						value={role}
						options={[
							{ id: "main", name: "Main" },
							{ id: "backup", name: "Backup" },
						]}
						onValue={(next) => change(withRole(draft, account, next as Role))}
					/>
				)}
				{answer(draft, account).map(([id, value], i) => {
					const field = account.fields[i];
					return (
						field && (
							<Answer
								key={id}
								field={field}
								value={value}
								onValue={(next) =>
									change({ answers: { ...draft.answers, [id]: next } })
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

/** Answer is one field of an account: something to type, to choose, or to switch on. */
function Answer({
	field: { name, note, secret, options, optional },
	value,
	onValue,
}: {
	field: Entry["fields"][number];
	value: string;
	onValue: (value: string) => void;
}) {
	const [only, ...more] = options ?? [];
	if (only && !more.length && optional)
		return (
			<div className="flex items-center justify-between gap-3 text-sm sm:col-span-2">
				<span>
					<span className="block font-medium">{name}</span>
					<span className="text-soft">{note}</span>
				</span>
				<Switch
					label={name}
					checked={value === only.id}
					onChange={(on) => onValue(on ? only.id : "")}
				/>
			</div>
		);
	if (options?.length)
		return (
			<Select
				label={name}
				value={value}
				options={value ? options : [{ id: "", name: "Choose" }, ...options]}
				required={!optional}
				onValue={onValue}
			/>
		);
	return (
		<Field
			label={name}
			note={note || undefined}
			required={!optional}
			type={secret ? "password" : "text"}
			autoComplete={secret ? "new-password" : "off"}
			value={value}
			onChange={(e) => onValue(e.target.value)}
		/>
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
