import {
	Check,
	ChevronRight,
	CircleDashed,
	Gauge,
	KeyRound,
	Layers,
	Lock,
	LogOut,
	type LucideIcon,
	Monitor,
	Moon,
	Sun,
	TriangleAlert,
	UserRound,
	Wifi,
} from "lucide-react";
import { RadioGroup } from "radix-ui";
import { type FormEvent, type ReactNode, useState } from "react";
import { shortest } from "@/components/approve";
import { Logo } from "@/components/logo";
import { Loading, Trouble } from "@/components/trouble";
import { Button } from "@/components/ui/button";
import { Card, Empty, Group, PageHead } from "@/components/ui/card";
import { Switch } from "@/components/ui/controls";
import { Field } from "@/components/ui/field";
import { Overlay } from "@/components/ui/overlay";
import { linkTo } from "@/lib/router";
import { useAnswer, useStore, useWorld } from "@/lib/store";
import { savedTheme, saveTheme, type Theme } from "@/lib/theme";
import { cn } from "@/lib/utils";
import type { Settings as Found } from "@/model";
import { croft, No, or, stackTitle } from "@/work";

function Row({
	icon,
	title,
	line,
	children,
}: {
	icon: ReactNode;
	title: string;
	line: ReactNode;
	children: ReactNode;
}) {
	return (
		<div className="flex min-h-16 flex-wrap items-center gap-x-3.5 gap-y-3 px-4 py-3">
			{icon}
			<div className="min-w-0 flex-1">
				<p className="font-medium">{title}</p>
				<p className="flex items-center gap-1.5 text-soft text-sm">{line}</p>
			</div>
			{children}
		</div>
	);
}

function IconTile({ children }: { children: ReactNode }) {
	return (
		<span className="grid size-10 shrink-0 place-items-center rounded-[23%] bg-raised text-soft [&_svg]:size-4.5">
			{children}
		</span>
	);
}

function PasswordDialog({
	open,
	has,
	onClose,
}: {
	open: boolean;
	/** Whether there is a password now. */
	has: boolean;
	onClose: () => void;
}) {
	const { renew, say } = useStore();
	const [old, setOld] = useState("");
	const [next, setNext] = useState("");
	const [no, setNo] = useState<No>();
	const close = () => {
		setOld("");
		setNext("");
		setNo(undefined);
		onClose();
	};
	const save = async (e: FormEvent) => {
		e.preventDefault();
		const refused = await or(croft.password(old, next));
		if (refused) {
			setNo(refused);
			if (refused.why === "wrong") setOld("");
			return;
		}
		say("Password saved");
		close();
		await renew("settings");
	};
	const wrong = no?.why === "wrong";
	return (
		<Overlay
			place="middle"
			open={open}
			onClose={close}
			title={has ? "Change password" : "Set a password"}
			line="Croft asks for it before every change."
			footer={
				<Button
					look="primary"
					type="submit"
					form="password"
					disabled={next.length < shortest || (has && !old)}
					className="ml-auto"
				>
					Save password
				</Button>
			}
		>
			<form id="password" className="flex flex-col gap-4" onSubmit={save}>
				{has && (
					<Field
						label="Current password"
						type="password"
						autoComplete="current-password"
						error={wrong ? no.message : undefined}
						aria-invalid={wrong || undefined}
						value={old}
						onChange={(e) => setOld(e.target.value)}
					/>
				)}
				<Field
					label="New password"
					hint={`At least ${shortest} characters`}
					type="password"
					autoComplete="new-password"
					error={wrong ? undefined : no?.message}
					value={next}
					onChange={(e) => setNext(e.target.value)}
				/>
			</form>
		</Overlay>
	);
}

const onlyHere = "Only this server can open Croft";

/** Turning access on needs the password, and signs this browser in. */
function AccessDialog({
	open,
	onClose,
}: {
	open: boolean;
	onClose: () => void;
}) {
	const { renew, say } = useStore();
	const [password, setPassword] = useState("");
	const [no, setNo] = useState<No>();
	const [busy, setBusy] = useState(false);
	const close = () => {
		setPassword("");
		setNo(undefined);
		onClose();
	};
	const turnOn = async (e: FormEvent) => {
		e.preventDefault();
		if (!password || busy) return;
		setBusy(true);
		const refused = await or(croft.setAccess(true, password));
		setBusy(false);
		if (refused) {
			setNo(refused);
			if (refused.why === "wrong") setPassword("");
			return;
		}
		close();
		const now = await or(croft.access());
		if (!(now instanceof No) && now.address)
			say(`Open ${now.address} on any device at home`);
		await renew("access");
	};
	return (
		<Overlay
			place="middle"
			open={open}
			onClose={close}
			title="Open from other devices"
			line="Every device has to sign in, this one too."
			footer={
				<Button
					look="primary"
					type="submit"
					form="access"
					disabled={!password || busy}
					className="ml-auto"
				>
					Turn on
				</Button>
			}
		>
			<form id="access" onSubmit={turnOn}>
				<Field
					label="Croft password"
					type="password"
					autoComplete="current-password"
					note="The connection isn't encrypted. Somebody on your home network could read the password."
					error={no?.message}
					aria-invalid={no?.why === "wrong" || undefined}
					value={password}
					onChange={(e) => setPassword(e.target.value)}
				/>
			</form>
		</Overlay>
	);
}

/** Whether phones and laptops at home can open Croft. */
function AccessRows({ password }: { password: boolean }) {
	const { renew, say } = useStore();
	const access = useAnswer("access");
	const [asking, setAsking] = useState(false);
	const known = access instanceof No ? undefined : access;
	const turnOff = async () => {
		const refused = await or(croft.setAccess(false, ""));
		say(refused ? refused.message : onlyHere);
		await renew("access");
	};
	let line: ReactNode = onlyHere;
	if (!access) line = "Looking";
	else if (access instanceof No) line = access.message;
	else if (!password) line = "Set a password first";
	else if (access.on && access.address)
		line = (
			<span className="min-w-0">
				Phones and laptops at home can open Croft
				<span className="block break-all text-ink">{access.address}</span>
			</span>
		);
	else if (access.on)
		line = (
			<>
				<TriangleAlert aria-hidden className="size-3.5 shrink-0 text-warn" />
				{access.problem}
			</>
		);
	return (
		<>
			<Row
				icon={
					<IconTile>
						<Wifi />
					</IconTile>
				}
				title="Open from other devices"
				line={line}
			>
				{known && (
					<Switch
						label="Open from other devices"
						checked={known.on}
						disabled={!password}
						onChange={(on) => (on ? setAsking(true) : turnOff())}
					/>
				)}
			</Row>
			{known?.on && (
				<Row
					icon={
						<IconTile>
							<UserRound />
						</IconTile>
					}
					title="Signed in"
					line="On this device, for up to a week"
				>
					<Button
						size="sm"
						onClick={async () => {
							const refused = await or(croft.signOut());
							if (refused) say(refused.message);
						}}
					>
						<LogOut />
						Sign out
					</Button>
				</Row>
			)}
			<AccessDialog open={asking} onClose={() => setAsking(false)} />
		</>
	);
}

/** What Croft knows about an app's key. A key that it has isn't green, because having one proves nothing. */
const keys: Record<
	Found["keys"][number]["state"],
	{ line: string; Icon: LucideIcon; look: string }
> = {
	found: { line: "Croft found the key itself", Icon: Check, look: "" },
	saved: { line: "You gave Croft a key", Icon: Check, look: "" },
	missing: { line: "No key yet", Icon: CircleDashed, look: "" },
	refused: {
		line: "The app refuses this key",
		Icon: TriangleAlert,
		look: "text-warn",
	},
};
const wanting = (state: keyof typeof keys) =>
	state === "missing" || state === "refused";

const looks: { theme: Theme; name: string; Icon: LucideIcon }[] = [
	{ theme: "dark", name: "Dark", Icon: Moon },
	{ theme: "light", name: "Light", Icon: Sun },
	{ theme: "system", name: "System", Icon: Monitor },
];

/** Croft in small, drawn in the colours of either look. */
function Picture({
	theme,
	className,
}: {
	theme: "dark" | "light";
	className?: string;
}) {
	return (
		<span
			data-theme={theme}
			className={cn("flex h-20 bg-canvas sm:h-24", className)}
		>
			<span className="flex w-1/4 flex-col gap-1.5 border-line border-r bg-side p-2">
				<span className="h-1.5 rounded-full bg-accent" />
				<span className="h-1.5 rounded-full bg-raised" />
				<span className="h-1.5 rounded-full bg-raised" />
			</span>
			<span className="flex flex-1 flex-col gap-1.5 p-2">
				<span className="h-2 w-1/2 rounded-full bg-faint" />
				<span className="flex-1 rounded-[0.25rem] border border-line bg-card" />
				<span className="flex-1 rounded-[0.25rem] border border-line bg-card" />
			</span>
		</span>
	);
}

function Preview({ theme }: { theme: Theme }) {
	return (
		<span
			aria-hidden
			className="relative block overflow-hidden rounded-control border border-line"
		>
			<Picture theme={theme === "light" ? "light" : "dark"} />
			{theme === "system" && (
				<Picture
					theme="light"
					className="absolute inset-0 [clip-path:polygon(0_0,58%_0,42%_100%,0_100%)]"
				/>
			)}
		</span>
	);
}

/** Which of the stacks on this machine Croft looks after. */
function StackRow() {
	const { scope } = useStore();
	// Croft doesn't turn away from a stack that it built.
	if (!scope || scope instanceof No || !scope.chosen || scope.built)
		return null;
	if (scope.stacks.every((s) => s.name === scope.chosen)) return null;
	return (
		<Row
			icon={
				<IconTile>
					<Layers />
				</IconTile>
			}
			title="What Croft looks after"
			line={stackTitle(scope.chosen)}
		>
			<Button size="sm" asChild>
				<a href={linkTo("/choose")} aria-label="Change what Croft looks after">
					Change
				</a>
			</Button>
		</Row>
	);
}

export function Settings() {
	const { show, check, scope } = useStore();
	const { server, checked_at } = useWorld();
	const found = useAnswer("settings");
	const [theme, setTheme] = useState(savedTheme);
	const [asking, setAsking] = useState(false);
	if (!found) return <Loading>Reading the settings</Loading>;
	const chosen = scope && !(scope instanceof No) && scope.chosen;
	if (found instanceof No && chosen)
		return (
			<Trouble
				title="Croft couldn't read its settings"
				no={found}
				onAgain={check}
			/>
		);
	// Before the person has chosen a stack, there is only the look to set.
	const known = found instanceof No ? undefined : found;
	const apps = (known?.keys ?? []).toSorted(
		(a, b) => Number(wanting(b.state)) - Number(wanting(a.state)),
	);
	return (
		<>
			<PageHead
				title="Settings"
				line={checked_at ? `Croft on ${server}` : "How Croft works here"}
			/>
			<div className="flex flex-col gap-6">
				{chosen && (
					<Card className="md:hidden">
						<a
							href={linkTo("/performance")}
							className="flex min-h-16 items-center gap-3.5 px-4 py-3"
						>
							<IconTile>
								<Gauge />
							</IconTile>
							<span className="min-w-0 flex-1">
								<span className="block font-medium">Performance</span>
								<span className="block text-soft text-sm">
									How fast your films play
								</span>
							</span>
							<ChevronRight aria-hidden className="size-4 text-faint" />
						</a>
					</Card>
				)}
				{known && (
					<>
						{" "}
						<Group title="Access">
							<Card className="divide-y divide-line">
								<Row
									icon={
										<IconTile>
											<Lock />
										</IconTile>
									}
									title="Croft password"
									line={
										known.password ? "Asked before every change" : "Not set yet"
									}
								>
									<Button
										look={known.password ? "secondary" : "primary"}
										size="sm"
										onClick={() => setAsking(true)}
										aria-label={
											known.password ? "Change the Croft password" : undefined
										}
									>
										{known.password ? "Change" : "Set password"}
									</Button>
								</Row>
								<AccessRows password={known.password} />
								<StackRow />
							</Card>
						</Group>
						<Group title="API keys" line="Let Croft look inside apps">
							<Card className="grid gap-px overflow-hidden bg-line *:bg-card xl:grid-cols-2 xl:*:last:odd:col-span-2">
								{apps.map(({ app, pack, name, state }) => {
									const { line, Icon, look } = keys[state];
									const action = state === "missing" ? "Add" : "Replace";
									return (
										<Row
											key={app}
											icon={<Logo app={{ pack, name }} />}
											title={name}
											line={
												<>
													<Icon aria-hidden className={cn("size-3.5", look)} />
													{line}
												</>
											}
										>
											{state !== "found" && (
												<Button
													size="sm"
													look={wanting(state) ? "secondary" : "ghost"}
													onClick={() => show({ kind: "key", app })}
													aria-label={`${action} key for ${name}`}
												>
													{action === "Add" ? "Add key" : action}
												</Button>
											)}
										</Row>
									);
								})}
								{!apps.length && (
									<Empty
										icon={<KeyRound />}
										title="No apps yet"
										line="Croft fetches most keys itself."
									/>
								)}
							</Card>
						</Group>
					</>
				)}

				<Group title="Appearance" line="Only on this device">
					<RadioGroup.Root
						aria-label="Appearance"
						value={theme}
						onValueChange={(next) => {
							setTheme(next as Theme);
							saveTheme(next as Theme);
						}}
						className="grid grid-cols-3 gap-2 sm:gap-3"
					>
						{looks.map(({ theme: value, name, Icon }) => (
							<RadioGroup.Item
								key={value}
								value={value}
								className="rounded-card border border-line bg-card p-2 text-left transition-colors hover:border-line-strong data-[state=checked]:border-accent data-[state=checked]:bg-accent/6"
							>
								<Preview theme={value} />
								<span className="flex items-center gap-2 px-1 pt-2.5 pb-1 font-medium">
									<Icon aria-hidden className="size-4 text-soft" />
									{name}
								</span>
							</RadioGroup.Item>
						))}
					</RadioGroup.Root>
				</Group>
			</div>
			<PasswordDialog
				open={asking}
				has={!!known?.password}
				onClose={() => setAsking(false)}
			/>
		</>
	);
}
