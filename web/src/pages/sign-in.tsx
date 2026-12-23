import { LogIn } from "lucide-react";
import { type FormEvent, useRef, useState } from "react";
import { Mark } from "@/components/mark";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { croft, No, or } from "@/work";

/** The name that this browser used. Croft tells its own only to somebody who has signed in. */
const server = ["localhost", "127.0.0.1"].includes(location.hostname)
	? "this server"
	: location.hostname.replace(/\.local$/, "");

/** What somebody sees on a phone or laptop at home before anything else. */
export function SignIn() {
	const [password, setPassword] = useState("");
	const [no, setNo] = useState<No>();
	const [busy, setBusy] = useState(false);
	const field = useRef<HTMLInputElement>(null);
	const submit = async (e: FormEvent) => {
		e.preventDefault();
		if (!password || busy) return;
		setBusy(true);
		const refused = await or(croft.signIn(password));
		setBusy(false);
		if (!(refused instanceof No)) return; // The page behind this one is there now.
		setNo(refused);
		if (refused.why === "wrong") setPassword("");
		field.current?.focus();
	};
	return (
		<main className="grid min-h-dvh place-items-center bg-canvas p-6">
			<form onSubmit={submit} className="w-full max-w-80 pb-[10vh]">
				<Mark className="size-11" />
				<h1 className="mt-5 font-semibold text-2xl tracking-tight">Sign in</h1>
				<p className="mt-0.5 mb-6 break-words text-soft">Croft on {server}</p>
				<Field
					ref={field}
					label="Croft password"
					type="password"
					name="password"
					autoComplete="current-password"
					value={password}
					error={no?.message}
					aria-invalid={no?.why === "wrong" || undefined}
					onChange={(e) => setPassword(e.target.value)}
				/>
				<Button
					look="primary"
					size="lg"
					type="submit"
					disabled={!password || busy}
					className="mt-4 w-full"
				>
					<LogIn />
					Sign in
				</Button>
			</form>
		</main>
	);
}
