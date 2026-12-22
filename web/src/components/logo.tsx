import type { AppRef } from "@/lib/store";
import { cn } from "@/lib/utils";

const files = import.meta.glob<string>("../icons/*.{svg,png}", {
	eager: true,
	query: "?url",
	import: "default",
});

/** Two letters for an app without a logo: its capitals, or else its first two. */
function lettersOf(name: string) {
	const capitals = name.match(/[A-Z]/g) ?? [];
	return capitals.length > 1 ? capitals.slice(0, 2).join("") : name.slice(0, 2);
}

type LogoProps = { app: Omit<AppRef, "id">; className?: string };

/** Every logo sits on the same light tile, because many are drawn for a light background. */
export function Logo({ app: { pack, name }, className }: LogoProps) {
	const logo = files[`../icons/${pack}.svg`] ?? files[`../icons/${pack}.png`];
	return (
		<span
			aria-hidden
			className={cn(
				"grid size-10 shrink-0 select-none place-items-center overflow-hidden rounded-[23%] bg-tile shadow-[inset_0_0_0_1px_var(--tile-edge)]",
				className,
			)}
		>
			{logo ? (
				<img src={logo} alt="" className="size-[68%] object-contain" />
			) : (
				// The letters are a picture of the name, so they aren't text, and they grow with the tile.
				<svg aria-hidden="true" viewBox="0 0 100 100" className="size-full">
					<foreignObject width="100" height="100">
						<span
							data-letters={lettersOf(name)}
							className="grid h-full place-items-center font-semibold text-[42px] text-[oklch(0.33_0.03_262)] leading-none tracking-tighter before:content-[attr(data-letters)]"
						/>
					</foreignObject>
				</svg>
			)}
		</span>
	);
}

/** Logos side by side, for "who uses this". */
export function LogoRow({
	apps,
	className,
}: {
	apps: AppRef[];
	className?: string;
}) {
	return (
		<span className={cn("flex gap-1", className)}>
			<span className="sr-only">{apps.map((a) => a.name).join(", ")}</span>
			{apps.map((a) => (
				<Logo key={a.id} app={a} className="size-6" />
			))}
		</span>
	);
}
