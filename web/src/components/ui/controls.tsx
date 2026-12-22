import { Check } from "lucide-react";
import { RadioGroup, Switch as RadixSwitch } from "radix-ui";
import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

export function Switch({
	label,
	checked,
	onChange,
	disabled,
}: {
	label: string;
	checked: boolean;
	onChange: (on: boolean) => void;
	disabled?: boolean;
}) {
	return (
		<RadixSwitch.Root
			aria-label={label}
			checked={checked}
			onCheckedChange={onChange}
			disabled={disabled}
			className="relative h-6 w-10 shrink-0 rounded-full border border-line-strong bg-raised transition-colors before:absolute before:-inset-2.5 disabled:cursor-not-allowed disabled:opacity-45 data-[state=checked]:border-transparent data-[state=checked]:bg-accent"
		>
			<RadixSwitch.Thumb className="block size-4 translate-x-[3px] rounded-full bg-soft transition-transform data-[state=checked]:translate-x-[19px] data-[state=checked]:bg-on-accent" />
		</RadixSwitch.Root>
	);
}

type Option<T extends string> = { value: T; label: ReactNode };

/** Two to four short choices in one line. */
export function Segmented<T extends string>({
	label,
	value,
	onChange,
	options,
	className,
}: {
	label: string;
	value: T;
	onChange: (value: T) => void;
	options: Option<T>[];
	className?: string;
}) {
	return (
		<RadioGroup.Root
			aria-label={label}
			value={value}
			onValueChange={(v) => onChange(v as T)}
			orientation="horizontal"
			className={cn(
				"inline-flex rounded-control border border-line bg-raised/60 p-0.5",
				className,
			)}
		>
			{options.map((o) => (
				<RadioGroup.Item
					key={o.value}
					value={o.value}
					className="inline-flex h-7.5 flex-1 items-center justify-center gap-1.5 whitespace-nowrap rounded-[0.375rem] px-3 font-medium text-sm text-soft transition-colors hover:text-ink data-[state=checked]:bg-card data-[state=checked]:text-ink data-[state=checked]:shadow-[0_0_0_1px_var(--line-strong)] max-md:h-10 [&_svg]:size-4"
				>
					{o.label}
				</RadioGroup.Item>
			))}
		</RadioGroup.Root>
	);
}

/** The mark at the end of a card that you can pick. */
export function PickMark({ on, square }: { on: boolean; square?: boolean }) {
	return (
		<span
			className={cn(
				"grid size-5 shrink-0 place-items-center border transition-colors",
				square ? "rounded-md" : "rounded-full",
				on ? "border-accent bg-accent text-on-accent" : "border-faint",
			)}
		>
			{on && <Check className="size-3.5 stroke-3" />}
		</span>
	);
}
