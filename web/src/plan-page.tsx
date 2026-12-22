import { type FormEvent, useCallback, useEffect, useState } from "react";
import { Actions, More } from "@/components/more";
import { Run } from "@/components/run";
import { Shell, Title } from "@/components/shell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { go } from "@/use-place";
import { curly, list, when } from "@/words";
import { type Ask, approve, type Kind, No, type Plan, plan } from "@/work";

const looking: Record<Kind, string> = {
	fix: "Working out how to fix it.",
	update: "Working out what the update does.",
	undo: "Working out how to put it back.",
	setup: "Working out what Croft will create.",
	restart: "Working out what the restart stops.",
};

/** PlanPage shows everything Croft would do. Nothing happens before the password. */
export function PlanPage({ kind, of }: { kind: Kind; of: string }) {
	const [found, setFound] = useState<Plan | No>();
	const [asking, setAsking] = useState(false);
	// A test that reads a film is on unless the person leaves it out. They see it first.
	const look = useCallback(
		async (reads: boolean) => {
			const ask: Ask = { kind, of, reads };
			let made = await plan(ask).catch((e: No) => e);
			if (reads && !(made instanceof No) && !made.can_read)
				made = await plan({ ...ask, reads: false }).catch((e: No) => e);
			setFound(made);
		},
		[kind, of],
	);
	useEffect(() => {
		look(kind !== "undo");
	}, [look, kind]);

	if (!found)
		return (
			<Shell beside="Nothing has changed yet">
				<Title text={looking[kind]} />
			</Shell>
		);
	if (found instanceof No)
		return (
			<Shell beside="Nothing has changed yet">
				<Title text="Croft can't do this." note={found.message} />
				<Actions>
					<Button className="font-bold" onClick={() => go({ page: "home" })}>
						Back to Home
					</Button>
				</Actions>
			</Shell>
		);
	const again = () => {
		setAsking(false);
		setFound(undefined);
		look(found.reads);
	};
	return (
		<Shell beside="Nothing has changed yet">
			<Title text={found.title} note={asking ? undefined : found.why} />
			<section className="mt-10">
				<Run steps={found.steps} plan short={asking}>
					{found.can_read && <Reading plan={found} onChange={look} />}
				</Run>
				{asking && (
					<Actions>
						<Button onClick={() => setAsking(false)}>Show the details</Button>
					</Actions>
				)}
			</section>
			{asking ? (
				<Approve plan={found} onAgain={again} />
			) : (
				<section className="mt-10 max-w-[36em]">
					<h2 className="mb-1 text-xl leading-[1.3] font-bold tracking-[-0.01em]">
						If you change your mind later
					</h2>
					<p className="text-pretty wrap-anywhere">{curly(found.undo)}</p>
					{found.stops.length > 0 && (
						<p className="mt-2 text-pretty wrap-anywhere">
							{list(found.stops)} {found.stops.length > 1 ? "stop" : "stops"}{" "}
							for a while.
						</p>
					)}
					{found.back.length > 0 && (
						<Actions>
							<More name="Commands to go back">
								Croft uses only the ones it needs.
								{found.back.map((command) => (
									<code key={command} className="block whitespace-pre-wrap">
										{command}
									</code>
								))}
							</More>
						</Actions>
					)}
					<div className="mt-6">
						<Actions>
							<Button className="font-bold" onClick={() => setAsking(true)}>
								Approve this plan
							</Button>
							<Button onClick={() => go({ page: "home" })}>Cancel</Button>
						</Actions>
					</div>
				</section>
			)}
		</Shell>
	);
}

function Reading(props: { plan: Plan; onChange: (reads: boolean) => void }) {
	const { reads } = props.plan;
	return (
		<>
			<p className="max-w-[36em] text-pretty">
				{reads
					? "Croft also reads about 1 MB of a film, to see whether it plays. If the film comes from a paid provider, this can cost you. Your mount may fetch more."
					: "Croft doesn’t read a film, so it can’t say whether films play."}
			</p>
			<Button onClick={() => props.onChange(!reads)}>
				{reads ? "Don’t read a film" : "Read part of a film too"}
			</Button>
		</>
	);
}

/** Approve asks for the password. The answer is good for this plan, once. */
export function Approve({
	plan,
	onAgain,
}: {
	plan: Plan;
	onAgain: () => void;
}) {
	const [no, setNo] = useState<No>();
	const [busy, setBusy] = useState(false);
	const send = async (e: FormEvent<HTMLFormElement>) => {
		e.preventDefault();
		if (busy) return;
		const field = e.currentTarget.elements.namedItem(
			"password",
		) as HTMLInputElement;
		if (!field.value) return field.focus();
		setBusy(true);
		try {
			await approve(plan.id, field.value);
			go({ page: "job" });
		} catch (e) {
			setNo(e as No);
			setBusy(false);
			field.value = "";
			field.focus();
		}
	};
	return (
		<form onSubmit={send} className="mt-10 max-w-[36em]">
			<h2 className="mb-1 text-xl leading-[1.3] font-bold tracking-[-0.01em]">
				Approve {plan.steps.length > 2 ? "these steps" : "this"}
			</h2>
			<p>Your password approves this plan, once. A new plan needs it again.</p>
			<label htmlFor="password" className="mt-4 block max-w-[22em]">
				<b>Croft password</b>
				<Input
					id="password"
					type="password"
					name="password"
					autoComplete="current-password"
					autoFocus
					aria-invalid={no?.wrong || undefined}
					aria-describedby="about-password"
				/>
			</label>
			<p id="about-password" role={no ? "alert" : undefined} className="mt-1.5">
				{no ? (
					<b className="wrap-anywhere">{curly(no.message)}</b>
				) : (
					<span className="text-[15px] text-muted-foreground">
						The one you set with croft password.
					</span>
				)}
			</p>
			<div className="mt-2">
				<Actions>
					<Button
						type="submit"
						className="font-bold aria-disabled:cursor-default aria-disabled:text-muted-foreground aria-disabled:no-underline"
						aria-disabled={busy}
					>
						Approve and run
					</Button>
					{no && !no.wrong && (
						<Button onClick={onAgain}>Make a new plan</Button>
					)}
					<Button onClick={() => go({ page: "home" })}>Cancel</Button>
					{no?.wrong ? (
						<More name="Forgotten it?">
							Croft can’t show it to you. To start over, delete Croft’s file
							password.json on your server. Then set a new one in a terminal
							with
							<code className="block">croft password</code>
						</More>
					) : (
						<More name="Why a password?">
							So that only a person can say yes. An AI agent or a web page can
							suggest a change, but it doesn’t have your password. A password
							can’t stop a program on your server that already controls Docker.
						</More>
					)}
				</Actions>
			</div>
			<p className="text-muted-foreground">
				This plan expires {when(new Date(plan.expires), new Date())}. After
				that, Croft looks again and makes a new one.
			</p>
		</form>
	);
}
