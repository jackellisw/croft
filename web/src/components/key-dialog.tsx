import { ArrowUpRight } from "lucide-react";
import { type FormEvent, useRef, useState } from "react";
import { useLast } from "@/lib/hooks";
import { pageOf } from "@/lib/router";
import { useAnswer, useApp, useStore, useWorld } from "@/lib/store";
import { croft, No, or } from "@/work";
import { Logo } from "./logo";
import { Button } from "./ui/button";
import { Field } from "./ui/field";
import { Overlay } from "./ui/overlay";

export function KeyDialog() {
	const { open } = useStore();
	const picked = open?.kind === "key" ? open.app : undefined;
	const id = useLast(picked);
	return id && <Ask key={id} id={id} open={!!picked} />;
}

function Ask({ id, open }: { id: string; open: boolean }) {
	const { show, say, check } = useStore();
	const settings = useAnswer("settings");
	const [key, setKey] = useState("");
	const [no, setNo] = useState<No>();
	const [busy, setBusy] = useState(false);
	const field = useRef<HTMLInputElement>(null);
	const app = useApp()(id);
	const port = useWorld().apps.find((a) => a.id === id)?.port;
	const where =
		settings instanceof No
			? undefined
			: settings?.keys.find((k) => k.app === id)?.where;
	const close = () => {
		setKey("");
		setNo(undefined);
		show(null);
	};
	const save = async (e: FormEvent) => {
		e.preventDefault();
		if (!key || busy) return;
		setBusy(true);
		const refused = await or(croft.key(id, key));
		setBusy(false);
		if (refused) {
			setNo(refused);
			field.current?.focus();
			return;
		}
		say(`${app.name}'s key works`);
		close();
		check();
	};
	return (
		<Overlay
			place="middle"
			open={open}
			onClose={close}
			title={`API key for ${app.name}`}
			line="It lets Croft look inside the app."
			before={<Logo app={app} />}
			footer={
				<Button
					look="primary"
					type="submit"
					form="key"
					disabled={!key || busy}
					className="ml-auto"
				>
					{busy ? "Trying it" : "Save key"}
				</Button>
			}
		>
			<div className="mb-5 flex items-center justify-between gap-4 rounded-card border border-line px-3.5 py-3">
				<span className="min-w-0 break-words text-soft">
					{where || `Copy the key from ${app.name}'s settings`}
				</span>
				{!!port && (
					<Button size="sm" asChild>
						<a href={pageOf(port)} target="_blank" rel="noreferrer">
							Open {app.name}
							<ArrowUpRight />
						</a>
					</Button>
				)}
			</div>
			<form id="key" onSubmit={save}>
				<Field
					ref={field}
					label="API key"
					hint="Stored on this server only"
					error={no?.message}
					type="password"
					aria-invalid={!!no || undefined}
					value={key}
					onChange={(e) => setKey(e.target.value)}
				/>
			</form>
		</Overlay>
	);
}
