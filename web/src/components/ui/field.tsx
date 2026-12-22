import { Search } from "lucide-react";
import { type ComponentProps, useId } from "react";
import { cn } from "@/lib/utils";

const box =
	"h-9 w-full rounded-control border border-line-strong bg-canvas px-3 text-ink transition-colors placeholder:text-faint hover:border-faint/60 aria-invalid:border-bad max-md:h-11 max-md:text-lg";

export function Field({
	label,
	hint,
	note,
	error,
	className,
	...props
}: ComponentProps<"input"> & {
	label: string;
	/** A few words at the end of the label's line. */
	hint?: string;
	/** Below the field. What doesn't fit in a sentence or two opens on a click. */
	note?: string;
	error?: string;
}) {
	const id = useId();
	const [first, ...more] = note?.split(/(?<=\.) (?=[A-Z])/) ?? [];
	const about = [hint && "hint", note && "note", error && "error"]
		.filter(Boolean)
		.map((part) => id + part);
	return (
		<div className={className}>
			<div className="mb-1.5 flex justify-between gap-3 text-sm">
				<label htmlFor={id} className="font-medium">
					{label}
				</label>
				{hint && (
					<span id={`${id}hint`} className="text-faint">
						{hint}
					</span>
				)}
			</div>
			<input
				id={id}
				aria-describedby={about.join(" ") || undefined}
				className={cn(
					box,
					props.type === "file" &&
						"cursor-pointer py-1.5 text-soft text-sm file:mr-3 file:cursor-pointer file:border-0 file:bg-transparent file:font-medium file:text-ink max-md:py-2.5",
				)}
				autoComplete="off"
				autoCapitalize="none"
				spellCheck={false}
				{...props}
			/>
			{note && (
				<div id={`${id}note`} className="mt-1.5 text-soft text-sm">
					{more.length > 1 ? (
						<details>
							<summary className="cursor-pointer hover:text-ink">
								{first}
							</summary>
							<p className="mt-1">{more.join(" ")}</p>
						</details>
					) : (
						note
					)}
				</div>
			)}
			{error && (
				<p
					id={`${id}error`}
					role="alert"
					className="mt-1.5 break-words font-medium text-bad text-sm"
				>
					{error}
				</p>
			)}
		</div>
	);
}

export function Select({
	label,
	options,
	onValue,
	...props
}: Omit<ComponentProps<"select">, "onChange"> & {
	label: string;
	options: { id: string; name: string }[];
	onValue: (id: string) => void;
}) {
	const id = useId();
	return (
		<div className="text-sm">
			<label htmlFor={id} className="mb-1.5 block font-medium">
				{label}
			</label>
			<select
				id={id}
				className={box}
				onChange={(e) => onValue(e.target.value)}
				{...props}
			>
				{options.map((o) => (
					<option key={o.id} value={o.id}>
						{o.name}
					</option>
				))}
			</select>
		</div>
	);
}

export function SearchField({
	label,
	value,
	onValue,
	className,
}: {
	label: string;
	value: string;
	onValue: (value: string) => void;
	className?: string;
}) {
	return (
		<div className={cn("relative", className)}>
			<Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-faint" />
			<input
				type="search"
				aria-label={label}
				placeholder={label}
				value={value}
				onChange={(e) => onValue(e.target.value)}
				className={cn(box, "pl-9")}
			/>
		</div>
	);
}
