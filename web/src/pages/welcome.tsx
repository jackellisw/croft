import { ArrowRight, Layers } from "lucide-react";
import { useState } from "react";
import { MoveRow } from "@/components/move-row";
import { type Stop, Track } from "@/components/track";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { go, linkTo } from "@/lib/router";
import { useStore } from "@/lib/store";
import { No, ours, stackTitle } from "@/work";

const stop = (name: string, pack: string): Stop => ({
	name,
	apps: [{ id: pack, pack, name: pack }],
	health: "unknown",
});
const way = [
	stop("Ask for a film", "seerr"),
	stop("Croft finds it", "radarr"),
	stop("It downloads", "sabnzbd"),
	stop("You watch it", "jellyfin"),
];

/** Stacks lists what runs here already. Croft only knows the names, until the person picks one. */
function Stacks() {
	const { scope, choose } = useStore();
	const [open, setOpen] = useState(false);
	const [busy, setBusy] = useState(false);
	const [no, setNo] = useState("");
	if (!scope || scope instanceof No || scope.built) return null;
	const stacks = scope.stacks.filter((s) => s.name !== ours);
	if (!stacks.length) return null;
	const pick = async (name: string) => {
		setBusy(true);
		setNo("");
		try {
			await choose(name);
			go("/");
		} catch (e) {
			setNo((e as No).message);
		}
		setBusy(false);
	};
	if (!open)
		return (
			<Button look="ghost" className="mt-10" onClick={() => setOpen(true)}>
				<Layers />
				Look after one I already have
			</Button>
		);
	return (
		<section className="mt-10 w-full max-w-lg animate-fade-in text-left">
			<h2 className="mb-2 pl-0.5 font-medium text-soft text-sm">
				Already on this machine
			</h2>
			<Card className="divide-y divide-line">
				{stacks.map((s) => (
					<div key={s.name} className="flex items-center gap-3.5 px-4 py-3">
						<span className="grid size-10 shrink-0 place-items-center rounded-[23%] bg-raised text-soft">
							<Layers aria-hidden className="size-4.5" />
						</span>
						<div className="min-w-0 flex-1">
							<p className="break-words font-medium">{stackTitle(s.name)}</p>
							<p className="break-all text-soft text-sm">
								{s.apps} {s.apps === 1 ? "app" : "apps"}
								{s.folder && ` in ${s.folder}`}
							</p>
						</div>
						{s.name === scope.chosen ? (
							<span className="text-soft text-sm">Chosen</span>
						) : (
							<Button
								size="sm"
								disabled={busy}
								onClick={() => pick(s.name)}
								aria-label={`Choose ${stackTitle(s.name)}`}
							>
								Choose
							</Button>
						)}
					</div>
				))}
			</Card>
			<p
				role={no ? "alert" : undefined}
				className="mt-2 pl-0.5 text-soft text-sm"
			>
				{no ||
					"Croft only looks at first. It changes nothing without your yes."}
			</p>
		</section>
	);
}

/** Nothing is chosen yet, so Croft hasn't looked at anything. */
export function Welcome() {
	return (
		<div className="m-auto flex w-full max-w-2xl flex-col items-center pb-[8vh] text-center">
			<div className="mb-14 w-full max-w-xl px-8 sm:px-0">
				<Track plain stops={way} />
			</div>
			<h1 className="font-semibold text-[2rem] leading-tight tracking-tight">
				Your own film library, on your TV
			</h1>
			<p className="mt-2 text-lg text-soft">
				Five short questions. Croft does the rest.
			</p>
			<Button look="primary" size="lg" className="mt-8" asChild>
				<a href={linkTo("/setup")}>
					Set up a new server
					<ArrowRight />
				</a>
			</Button>
			<p className="mt-4 text-faint text-sm">
				It gets its own folder and leaves everything else on this machine alone.
			</p>
			<MoveRow unsure className="mt-10 w-full max-w-lg text-left" />
			<Stacks />
		</div>
	);
}
