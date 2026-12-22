import { type ReactNode, useCallback, useEffect, useState } from "react";
import { Actions, More } from "@/components/more";
import { Run } from "@/components/run";
import { Shell, Title } from "@/components/shell";
import { Stages } from "@/components/stages";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { cn } from "@/lib/utils";
import { Approve } from "@/plan-page";
import {
	type Account,
	answer,
	asked,
	type Choice,
	type Choices,
	choices,
	chosen,
	type Draft,
	type From,
	filled,
	needed,
	options,
	picked,
	planSetup,
	type Way,
} from "@/setup";
import { go, type SetupStep } from "@/use-place";
import { curly, list } from "@/words";
import { No, type Plan } from "@/work";

type Props = {
	found: Choices;
	draft: Draft;
	onChange: (change: Partial<Draft>) => void;
};

/** SetupPage puts a new stack together. Nothing exists before the password. */
export function SetupPage(props: {
	step: SetupStep;
	draft: Draft;
	onChange: (change: Partial<Draft>) => void;
}) {
	const [found, setFound] = useState<Choices | No>();
	useEffect(() => {
		choices().then(setFound, setFound);
	}, []);
	if (!found) return <Shell beside="Nothing has changed yet">{null}</Shell>;
	if (found instanceof No || found.why)
		return (
			<Shell beside="Nothing has changed yet">
				<Title
					text="Croft can't build a stack here."
					note={found instanceof No ? found.message : found.why}
				/>
				<Actions>
					<Button className="font-bold" onClick={() => go({ page: "home" })}>
						Back to Home
					</Button>
				</Actions>
			</Shell>
		);
	const all = { found, draft: props.draft, onChange: props.onChange };
	// Without a first choice, the later steps have nothing to show. This is so after a reload.
	switch (props.draft.from ? props.step : "choose") {
		case "apps":
			return <Apps {...all} />;
		case "accounts":
			return <Accounts {...all} />;
		case "review":
			return <ReviewPlan {...all} />;
		default:
			return <Choose {...all} />;
	}
}

const to = (step: SetupStep) => go({ page: "setup", step });

function Frame(props: {
	at: number;
	title: string;
	note?: string;
	children: ReactNode;
}) {
	return (
		<Shell beside="Nothing has changed yet">
			<Stages at={props.at} />
			<Title text={props.title} note={props.note} />
			<div className="mt-10">{props.children}</div>
		</Shell>
	);
}

function Next(props: {
	next: SetupStep;
	back?: SetupStep;
	name?: string;
	ready?: boolean;
}) {
	const { ready = true } = props;
	return (
		<div className="mt-10">
			<Actions>
				<Button
					className="font-bold disabled:text-muted-foreground"
					disabled={!ready}
					onClick={() => to(props.next)}
				>
					{props.name ?? "Continue"}
				</Button>
				{props.back && (
					<Button onClick={() => to(props.back as SetupStep)}>Back</Button>
				)}
			</Actions>
		</div>
	);
}

function Choose({ draft, onChange }: Props) {
	return (
		<Frame
			at={0}
			title="How do you want to get films and TV?"
			note="You bring your own accounts. Croft doesn't supply any films, or tell you where to sign up."
		>
			<RadioGroup
				aria-label="How do you want to get films and TV?"
				value={draft.from ?? ""}
				onValueChange={(from) => onChange({ from: from as From })}
			>
				<RadioGroupItem
					value="usenet"
					name="Usenet"
					say="Films come from a company you pay. You need an account with a usenet provider, and one with an indexer, which is a search site for usenet."
				/>
				<RadioGroupItem
					value="torrents"
					name="Torrents"
					say="Films come from other people, and your server shares them back. You need a torrent site to search. Croft sets up a VPN, so those people don’t see your home address."
				/>
				<RadioGroupItem
					value="both"
					name="Both"
					say="Your apps search both, and take the best copy they find."
				/>
			</RadioGroup>
			<p className="mt-6 text-muted-foreground">
				You can add or drop either one later.
			</p>
			<Next next="apps" ready={draft.from !== undefined} />
		</Frame>
	);
}

function Apps({ found, draft, onChange }: Props) {
	const folder = draft.folder ?? found.folder;
	return (
		<Frame
			at={1}
			title="These apps will do the work."
			note="If you're not sure, leave them as they are. You can change any of them later."
		>
			<dl>
				{needed(draft).map(([way, name]) => (
					<AppRow
						key={way}
						way={way}
						name={name}
						{...{ found, draft, onChange }}
					/>
				))}
				<Row
					name="Keep files in"
					value={folder}
					short={folder === found.folder ? found.room : ""}
				>
					<label htmlFor="folder" className="block max-w-[22em]">
						<b>Folder on your server</b>
						<Input
							id="folder"
							value={folder}
							spellCheck={false}
							onChange={(e) => onChange({ folder: e.currentTarget.value })}
						/>
					</label>
				</Row>
			</dl>
			<Next next="accounts" back="choose" ready={folder !== ""} />
		</Frame>
	);
}

const none = "none";

function AppRow({
	way,
	name,
	found,
	draft,
	onChange,
}: Props & { way: Way; name: string }) {
	const list = options(found.apps, way);
	const app = picked(found.apps, draft, way);
	const optional = way === "vpn";
	return (
		<Row
			name={name}
			value={app?.name ?? "No app"}
			short={app?.short ?? "Others see your home address"}
		>
			{(list.length > 1 || optional) && (
				<RadioGroup
					aria-label={name}
					className="gap-3.5"
					value={app?.id ?? none}
					onValueChange={(id) =>
						onChange({
							picks: { ...draft.picks, [way]: id === none ? "" : id },
						})
					}
				>
					{list.map((o) => (
						<RadioGroupItem
							key={o.id}
							value={o.id}
							name={o.name}
							say={curly(o.say)}
						/>
					))}
					{optional && (
						<RadioGroupItem
							value={none}
							name="Don’t use a VPN"
							say="Everyone sharing the same torrent can see your home address."
						/>
					)}
				</RadioGroup>
			)}
		</Row>
	);
}

/** Row is one line of the stack. If there is a choice, it opens below the line. */
function Row(props: {
	name: string;
	value: string;
	short: string;
	children?: ReactNode;
}) {
	const [open, setOpen] = useState(false);
	return (
		<div className="grid grid-cols-[190px_minmax(0,1fr)_auto] items-baseline gap-x-0 narrow:grid-cols-[minmax(0,1fr)_auto]">
			<dt className="py-2.5 font-bold narrow:pb-0">{props.name}</dt>
			<dd className="py-2.5 wrap-anywhere narrow:order-3 narrow:col-span-2 narrow:pt-0">
				{props.value}{" "}
				<span className="ml-1.5 text-muted-foreground">
					{curly(props.short)}
				</span>
			</dd>
			{props.children && (
				<dd className="narrow:order-2">
					<Button
						className="text-muted-foreground hover:text-foreground"
						aria-expanded={open}
						aria-label={`${open ? "Close" : "Change"}: ${props.name}`}
						onClick={() => setOpen(!open)}
					>
						{open ? "Close" : "Change"}
					</Button>
				</dd>
			)}
			{props.children && open && (
				<dd className="col-start-2 col-end-4 pt-1 pb-5 narrow:order-4 narrow:col-start-1">
					{props.children}
				</dd>
			)}
		</div>
	);
}

/** tooBig is far more than any file that Croft asks for. */
const tooBig = 32 * 1024;

function Accounts({ found, draft, onChange }: Props) {
	const [refused, setRefused] = useState("");
	const apps = chosen(found.apps, draft);
	const takers = apps.filter((a) => a.takes);
	const read = async (id: string, file?: File) => {
		const { [id]: _, ...others } = draft.typed;
		setRefused("");
		if (file && file.size > tooBig) {
			setRefused("This file is too big to be the right one.");
			file = undefined;
		}
		onChange({
			typed: file
				? { ...others, [id]: { name: file.name, text: await file.text() } }
				: others,
		});
	};
	const accounts = asked(found, draft);
	const has = (id: string) => accounts.some((a) => a.id === id);
	const later = [
		draft.from !== "torrents" &&
			!has("usenet-provider") &&
			"your usenet provider",
		draft.from !== "torrents" && !has("usenet-indexer") && "your indexer",
		draft.from !== "usenet" && "your torrent site",
	].filter((s) => s !== false);
	return (
		<Frame
			at={2}
			title={
				accounts.length > 0
					? "Enter your accounts."
					: takers.length > 0
						? "Hand over one file."
						: "Nothing to enter yet."
			}
			note={
				accounts.length > 0
					? "Croft puts what you type in the apps on this server, and keeps no copy. You can leave a part empty and add it later."
					: takers.length > 0
						? "Croft keeps it on this server, and puts it only where the app reads it."
						: undefined
			}
		>
			{accounts.map((a) => (
				<Typing
					key={a.id}
					account={a}
					apps={apps.filter((app) => app.accounts.includes(a.id))}
					draft={draft}
					onChange={onChange}
				/>
			))}
			{takers.map(({ id, takes }) => (
				<section key={id} className="mb-10 max-w-[36em]">
					<h2 className="mb-1 text-xl leading-[1.3] font-bold tracking-[-0.01em]">
						{takes?.name}
					</h2>
					<p className="text-pretty">{curly(takes?.say ?? "")}</p>
					<label htmlFor={`file-${id}`} className="mt-4 block max-w-[26em]">
						<b>{takes?.file}</b>
						<Input
							id={`file-${id}`}
							type="file"
							className="h-auto cursor-pointer py-2.5 file:mr-3 file:cursor-pointer file:underline file:underline-offset-[5px]"
							aria-invalid={refused !== "" || undefined}
							aria-describedby={`about-${id}`}
							onChange={(e) => read(id, e.currentTarget.files?.[0])}
						/>
					</label>
					<p
						id={`about-${id}`}
						role={refused ? "alert" : undefined}
						className="mt-1.5 text-[15px] text-muted-foreground wrap-anywhere"
					>
						{refused ||
							(draft.typed[id]
								? `Croft has ${draft.typed[id].name}. It looks inside before it makes the plan.`
								: "It holds a key, so Croft never shows what is in it.")}
					</p>
				</section>
			))}
			<section className="max-w-[36em]">
				<h2 className="mb-1 text-xl leading-[1.3] font-bold tracking-[-0.01em]">
					What you enter later
				</h2>
				<p className="text-pretty">
					{later.length > 0 && `Croft can’t enter ${list(later)} for you yet. `}
					Some apps want a login of their own. You make it once they run, and
					Croft then shows you where.
				</p>
			</section>
			<Next
				next="review"
				back="apps"
				name="See the plan"
				ready={
					takers.every((a) => draft.typed[a.id]) &&
					accounts.every((a) => filled(draft, a) !== "some")
				}
			/>
		</Frame>
	);
}

/** Typing is one account. An empty one is fine, and half of one isn't. */
function Typing(props: {
	account: Account;
	apps: Choice[];
	draft: Draft;
	onChange: Props["onChange"];
}) {
	const { account, draft } = props;
	const how = filled(draft, account);
	return (
		<section className="mb-10 max-w-[36em]">
			<h2 className="mb-1 text-xl leading-[1.3] font-bold tracking-[-0.01em]">
				{account.name}
			</h2>
			<p className="text-pretty">
				{curly(account.say)} For {list(props.apps.map((a) => a.name))}.
			</p>
			<div className="mt-4 grid grid-cols-2 gap-x-5 gap-y-3.5 narrow:grid-cols-1">
				{answer(draft, account).map(([id, value], i) => {
					const field = account.fields[i];
					if (!field) return null;
					return (
						<div
							key={id}
							className={cn(field.note && !field.secret && "col-span-full")}
						>
							<label htmlFor={id} className="block max-w-[26em]">
								<b>{field.name}</b>
								<Input
									id={id}
									type={field.secret ? "password" : "text"}
									value={value}
									autoComplete={field.secret ? "new-password" : "off"}
									autoCapitalize="none"
									spellCheck={false}
									aria-describedby={field.note ? `about-${id}` : undefined}
									onChange={(e) =>
										props.onChange({
											answers: {
												...draft.answers,
												[id]: e.currentTarget.value,
											},
										})
									}
								/>
							</label>
							{field.note && (
								<p
									id={`about-${id}`}
									className="mt-1.5 text-[15px] text-pretty text-muted-foreground"
								>
									{curly(field.note)}
								</p>
							)}
						</div>
					);
				})}
			</div>
			<p role="status" className="mt-2 text-[15px] font-bold empty:hidden">
				{how === "some" && "Fill in the rest too, or empty all of it."}
			</p>
		</section>
	);
}

function ReviewPlan({ found, draft }: Props) {
	const [plan, setPlan] = useState<Plan | No>();
	const [asking, setAsking] = useState(false);
	const look = useCallback(() => {
		setAsking(false);
		setPlan(undefined);
		planSetup(found, draft).then(setPlan, setPlan);
	}, [found, draft]);
	useEffect(look, [look]);

	if (!plan)
		return (
			<Frame at={3} title="Working out what Croft will create.">
				{null}
			</Frame>
		);
	if (plan instanceof No || !plan.review)
		return (
			<Frame
				at={3}
				title="Croft can't build this yet."
				note={plan instanceof No ? plan.message : undefined}
			>
				<Actions>
					<Button className="font-bold" onClick={() => to("apps")}>
						Change your choices
					</Button>
					<Button onClick={() => to("accounts")}>Back</Button>
				</Actions>
			</Frame>
		);
	const { review } = plan;
	const open = review.open ?? [];
	const withPort = (app: string) => {
		const at = review.ports?.find((p) => p.app === app);
		return at ? `${app} on port ${at.port}` : app;
	};
	return (
		<Frame
			at={asking ? 4 : 3}
			title="Here is everything Croft will create."
			note="Nothing already on this server changes. If you delete Croft, all of this keeps running."
		>
			{asking ? (
				<>
					<Button onClick={() => setAsking(false)}>Show the details</Button>
					<Approve plan={plan} onAgain={look} />
				</>
			) : (
				<>
					<dl className="space-y-3.5">
						<Fact
							name={`${review.apps.length} app${review.apps.length === 1 ? "" : "s"}`}
						>
							{review.apps.map(withPort).join(", ")}
						</Fact>
						<Fact name="Folders">
							{review.folders.map((f) => (
								<div key={f.path}>
									<code>{f.path}</code> {curly(f.say)}
								</div>
							))}
						</Fact>
						<Fact name="Files">
							A Compose file, which lists your apps, and croft.yaml, which holds
							your choices. Both are yours to read and edit.
							<Actions>
								<More name="See the Compose file">
									<code className="block overflow-x-auto whitespace-pre-wrap">
										{review.compose}
									</code>
								</More>
							</Actions>
						</Fact>
						{review.links && (
							<Fact name="Connections">
								Croft connects the apps to each other
								{review.accounts
									? ", and puts in the accounts you entered."
									: "."}
								<Actions>
									<More name="See each connection">
										{[...review.links, ...(review.accounts ?? [])].map(
											(link) => (
												<div key={link}>{link}</div>
											),
										)}
									</More>
								</Actions>
							</Fact>
						)}
						{review.access && (
							<Fact name="Extra access">{review.access.join(" ")}</Fact>
						)}
						<Fact name="Who can reach it">
							{open.length > 0
								? `Other devices at home can open ${list(open)}. `
								: ""}
							The other apps answer only on this server. Croft opens nothing to
							the internet.
						</Fact>
						{plan.why && <Fact name="Good to know">{curly(plan.why)}</Fact>}
						<Fact name="Steps">
							Croft does {plan.steps.length} things, one after the other.
							<Actions>
								<More name="See every step">
									<div className="mt-4 text-foreground">
										<Run steps={plan.steps} plan />
									</div>
								</More>
							</Actions>
						</Fact>
					</dl>
					<section className="mt-10 max-w-[36em]">
						<h2 className="mb-1 text-xl leading-[1.3] font-bold tracking-[-0.01em]">
							Changing your mind
						</h2>
						<p className="text-pretty wrap-anywhere">{curly(plan.undo)}</p>
						<div className="mt-6">
							<Actions>
								<Button className="font-bold" onClick={() => setAsking(true)}>
									Approve this plan
								</Button>
								<Button onClick={() => to("accounts")}>Back</Button>
							</Actions>
						</div>
					</section>
				</>
			)}
		</Frame>
	);
}

function Fact({ name, children }: { name: string; children: ReactNode }) {
	return (
		<div className="grid grid-cols-[190px_minmax(0,1fr)] narrow:grid-cols-1">
			<dt className="font-bold">{name}</dt>
			<dd className="text-pretty wrap-anywhere">{children}</dd>
		</div>
	);
}
