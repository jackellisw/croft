import { Plus } from "lucide-react";
import { useId, useRef } from "react";
import { flushSync } from "react-dom";
import {
	added,
	type Form,
	fieldsOf,
	goOn,
	isRight,
	kindOf,
	nameOf,
	opened,
	plainPort,
	roleIn,
	save,
	start,
	without,
	wrong,
} from "@/another";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Field, Select } from "@/components/ui/field";
import { type Account, type Draft, listed, type Role, roleOf } from "@/setup";
import type { StepProps } from "./pick";

type Props = Omit<StepProps, "found"> & { account: Account };

const formOf = (a: Account) => `another-${a.id}`;

/** toWrong goes to the first field that is wrong, or else to the button that adds it all. */
const toWrong = (a: Account) =>
	document
		.getElementById(formOf(a))
		?.querySelector<HTMLElement>("[aria-invalid=true], [type=submit]")
		?.focus();

/** stopAtForm returns true if the person can't go on yet, because a form would be lost. */
export function stopAtForm({ found, draft, change }: StepProps): boolean {
	const { stopped, forms } = goOn(draft, listed(found, draft));
	flushSync(() => change({ forms }));
	if (stopped) toWrong(stopped);
	return !!stopped;
}

/** lineOf says what somebody would want to know about a service that they typed. */
function lineOf(draft: Draft, a: Account, site: string): string {
	const number = draft.answers[`${a.id}@${site}.connections`];
	if (!number) return "API key added";
	const role =
		roleOf(draft, { of: a.id, site }) === "backup" ? "Backup" : "Main";
	return `${role}, ${number} ${number === "1" ? "connection" : "connections"}`;
}

/** Another is for services that Croft doesn't know: those that are there, and a form for one more. */
export function Another({ account: a, draft, change }: Props) {
	const all = useRef<HTMLDivElement>(null);
	const form = draft.forms[a.id];
	const sites = added(draft, a);
	const isNew = !!form && !sites.includes(form.site);
	/** then changes the draft, and moves the keyboard to what is there now. */
	const then = (next: Partial<Draft>, focus: string) => {
		flushSync(() => change(next));
		all.current?.querySelector<HTMLElement>(focus)?.focus();
	};
	const toAdd = "[data-add], form input";
	const edit = (site: string) => `[data-edit="${site}"]`;
	const filling = form && (
		<Filling
			key={form.site}
			account={a}
			draft={draft}
			change={change}
			form={form}
			isNew={isNew}
			onAdd={() => {
				const next = save(draft, a, form);
				then(next, edit(form.site));
				if (next.forms?.[a.id]) toWrong(a);
			}}
			onCancel={() => then(opened(draft, a), isNew ? toAdd : edit(form.site))}
		/>
	);
	return (
		<div
			ref={all}
			// The bars at the top and the bottom must not cover what has the keyboard.
			className="flex flex-col gap-3 [&_:is(input,select,button)]:scroll-my-36"
		>
			{sites.length > 0 && (
				<Card className="divide-y divide-line">
					{sites.map((site) => {
						if (site === form?.site) return filling;
						const name = nameOf(draft, a, site);
						return (
							<div
								key={site}
								className="flex items-center gap-2 py-3 pr-2 pl-3.5 text-sm"
							>
								<div className="min-w-0 flex-1">
									<h3 className="break-words font-medium">{name}</h3>
									<p className="text-soft">{lineOf(draft, a, site)}</p>
								</div>
								{!form && (
									<Button
										size="sm"
										data-edit={site}
										aria-label={`Edit ${name}`}
										onClick={() =>
											then(
												opened(draft, a, start(draft, a, site)),
												"form input",
											)
										}
									>
										Edit
									</Button>
								)}
								<Button
									size="sm"
									look="ghost"
									aria-label={`Remove ${name}`}
									onClick={() => then(without(draft, a, site), toAdd)}
								>
									Remove
								</Button>
							</div>
						);
					})}
				</Card>
			)}
			{isNew && <Card>{filling}</Card>}
			{!form && (
				<Button
					data-add
					className="self-start"
					onClick={() => then(opened(draft, a, start(draft, a)), "form input")}
				>
					<Plus />
					Add another {kindOf(a)}
				</Button>
			)}
		</div>
	);
}

function Filling({
	account: a,
	draft,
	change,
	form,
	isNew,
	onAdd,
	onCancel,
}: Props & {
	form: Form;
	isNew: boolean;
	onAdd: () => void;
	onCancel: () => void;
}) {
	const title = useId();
	const role = roleIn(draft, a, form);
	const set = (next: Partial<Form>) =>
		change(opened(draft, a, { ...form, ...next }));
	const button = isNew ? `Add ${kindOf(a)}` : "Save";
	return (
		<form
			id={formOf(a)}
			aria-labelledby={title}
			noValidate
			className="grid animate-fade-in items-start gap-4 p-3.5 sm:grid-cols-2"
			onSubmit={(e) => {
				e.preventDefault();
				onAdd();
			}}
		>
			<h3 id={title} className="break-words font-medium sm:col-span-2">
				{isNew ? `Another ${kindOf(a)}` : nameOf(draft, a, form.site)}
			</h3>
			{fieldsOf(a).map((f) => {
				const value = form.values[f.id] ?? "";
				const error = form.tried ? wrong(draft, a, form, f) : "";
				return (
					<Field
						key={f.id}
						label={f.name}
						note={
							f.id === "port" && value === plainPort
								? "This port has no encryption"
								: undefined
						}
						error={error || undefined}
						aria-invalid={!!error || undefined}
						required={!f.optional}
						type={f.secret ? "password" : "text"}
						inputMode={/^\d+$/.test(f.usual) ? "numeric" : undefined}
						autoComplete={f.secret ? "new-password" : "off"}
						value={value}
						onChange={(e) =>
							set({ values: { ...form.values, [f.id]: e.target.value } })
						}
					/>
				);
			})}
			{role && (
				<Select
					label="Use it as"
					value={role}
					options={[
						{ id: "main", name: "Main" },
						{ id: "backup", name: "Backup" },
					]}
					onValue={(next) => set({ role: next as Role })}
				/>
			)}
			<div className="flex flex-wrap items-center justify-end gap-2 sm:col-span-2">
				<p role="status" className="mr-auto text-sm text-soft">
					{form.tried &&
						(isRight(draft, a, form)
							? `Press ${button} to keep it.`
							: "Finish it, or press Cancel.")}
				</p>
				<Button look="ghost" onClick={onCancel}>
					Cancel
				</Button>
				<Button type="submit" look="primary">
					{button}
				</Button>
			</div>
		</form>
	);
}
