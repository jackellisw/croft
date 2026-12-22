import { type FormEvent, useRef, useState } from "react";
import { useAnswer, useStore } from "@/lib/store";
import { clock } from "@/words";
import { croft, No, or, type Plan } from "@/work";
import { Button } from "./ui/button";
import { Field } from "./ui/field";

/** The least that Croft takes as a new password. */
export const shortest = 8;

/** The password approves one plan, once. If there is no password yet, the person chooses one here. */
export function useApproval(plan: Plan | undefined, approved: () => void) {
	const { follow, renew } = useStore();
	const settings = useAnswer("settings");
	const [password, setPassword] = useState("");
	const [no, setNo] = useState<No>();
	const [busy, setBusy] = useState(false);
	const field = useRef<HTMLInputElement>(null);
	const isNew =
		settings !== undefined && !(settings instanceof No) && !settings.password;
	const enough = password.length >= (isNew ? shortest : 1);

	const submit = async (e: FormEvent) => {
		e.preventDefault();
		if (!plan || busy || !enough || !settings) return;
		setBusy(true);
		setNo(undefined);
		const made = isNew ? await or(croft.password("", password)) : null;
		if (isNew && !made) await renew("settings");
		const job = made ?? (await or(croft.approve(plan.id, password)));
		setBusy(false);
		if (job instanceof No) {
			setNo(job);
			if (job.why === "wrong") setPassword("");
			field.current?.focus();
			return;
		}
		setPassword("");
		approved();
		follow(job);
	};
	return {
		submit,
		isNew,
		password,
		setPassword,
		no,
		clear: () => setNo(undefined),
		field,
		ready: !!plan && !!settings && enough && !busy,
	};
}

export function ApprovalField({
	plan,
	approval,
	onAgain,
}: {
	plan?: Plan;
	approval: ReturnType<typeof useApproval>;
	/** Makes a new plan, for when this one is too old. */
	onAgain: () => void;
}) {
	const { isNew, no, clear, password, setPassword, field } = approval;
	const wrong = no?.why === "wrong";
	return (
		<>
			<Field
				ref={field}
				label={isNew ? "Choose a Croft password" : "Croft password"}
				hint={
					isNew
						? `At least ${shortest} characters`
						: plan && `Plan is good until ${clock(new Date(plan.expires))}`
				}
				error={no?.message}
				type="password"
				name="password"
				autoComplete={isNew ? "new-password" : "current-password"}
				aria-invalid={wrong || undefined}
				value={password}
				onChange={(e) => setPassword(e.target.value)}
			/>
			{wrong && (
				<details className="mt-2 text-soft text-sm">
					<summary className="cursor-pointer font-medium hover:text-ink">
						Forgotten it?
					</summary>
					<p className="mt-1">
						Delete Croft's file password.json on your server. Then you can
						choose a new one here.
					</p>
				</details>
			)}
			{no && !wrong && (
				<Button
					size="sm"
					className="mt-3"
					onClick={() => {
						clear();
						onAgain();
					}}
				>
					Make a new plan
				</Button>
			)}
		</>
	);
}
