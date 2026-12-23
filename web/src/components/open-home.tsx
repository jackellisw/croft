import { type FormEvent, useState } from "react";
import { useAnswer, useStore } from "@/lib/store";
import type { App, Opening } from "@/model";
import { No } from "@/work";
import { Logo, LogoRow } from "./logo";
import { Button } from "./ui/button";
import { Card } from "./ui/card";
import { Field } from "./ui/field";

/** Why an app stays on the server, if Croft can't open it. */
function whyNot(id: string, found: Opening | No | undefined): string {
	if (!found) return "";
	if (found instanceof No) return found.message;
	if (found.apps.some((a) => a.container === id)) return "";
	return (
		found.stay.find((a) => a.container === id)?.why ||
		found.why ||
		"Croft didn't set up this app, so it can't open it."
	);
}

/** On the page of an app that other devices at home can't open. */
export function OpenAtHome({ app }: { app: App }) {
	const found = useAnswer("open");
	const [asking, setAsking] = useState(false);
	if (!app.port || app.everywhere) return null;
	const why = whyNot(app.id, found);
	const can = !!found && !(found instanceof No) && !why;
	return (
		<div className="flex flex-col gap-3">
			<Card className="flex flex-wrap items-center gap-x-3.5 gap-y-3 px-4 py-3">
				<Logo app={app} />
				<div className="min-w-0 flex-1 basis-48">
					<p className="font-medium">Opens only on the server itself</p>
					{why && <p className="break-words text-soft text-sm">{why}</p>}
				</div>
				{can && !asking && (
					<Button size="sm" onClick={() => setAsking(true)}>
						Open on my network
					</Button>
				)}
			</Card>
			{can && asking && <Login found={found} />}
		</div>
	);
}

/** The login for all of these apps, before Croft says what it would do. */
function Login({ found }: { found: Opening }) {
	const { show } = useStore();
	const [name, setName] = useState("");
	const [password, setPassword] = useState("");
	const see = (e: FormEvent) => {
		e.preventDefault();
		if (!name || !password) return;
		const typed = { "login.name": name, "login.password": password };
		setPassword("");
		show({ kind: "plan", ask: { kind: "open", of: "", reads: false, typed } });
	};
	return (
		<Card className="animate-fade-in divide-y divide-line">
			<div className="p-4">
				<h2 className="font-medium">Open these on your home network?</h2>
				<LogoRow
					apps={found.apps.map((a) => ({ ...a, id: a.container }))}
					className="mt-2 flex-wrap"
				/>
			</div>
			<form onSubmit={see}>
				<div className="grid gap-4 p-4 sm:grid-cols-2">
					<Field
						label="Name"
						required
						value={name}
						onChange={(e) => setName(e.target.value)}
					/>
					<Field
						label="New password"
						note="At least 8 characters."
						required
						type="password"
						autoComplete="new-password"
						value={password}
						onChange={(e) => setPassword(e.target.value)}
					/>
				</div>
				<div className="flex items-center justify-between gap-3 border-line border-t p-4">
					<p className="text-soft text-sm">They restart once</p>
					<Button look="primary" type="submit" disabled={!name || !password}>
						See the plan
					</Button>
				</div>
			</form>
		</Card>
	);
}
