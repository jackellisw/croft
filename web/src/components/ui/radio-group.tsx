import { RadioGroup as Radio } from "radix-ui";
import type * as React from "react";
import { cn } from "@/lib/utils";

function RadioGroup({
	className,
	...props
}: React.ComponentProps<typeof Radio.Root>) {
	return (
		<Radio.Root
			data-slot="radio-group"
			className={cn("grid gap-6", className)}
			{...props}
		/>
	);
}

/** RadioGroupItem is a ring with its label beside it. The whole label can be clicked. */
function RadioGroupItem({
	name,
	say,
	...props
}: React.ComponentProps<typeof Radio.Item> & { name: string; say?: string }) {
	return (
		// biome-ignore lint/a11y/noLabelWithoutControl: Radix draws the control as a button.
		<label className="grid cursor-pointer grid-cols-[30px_minmax(0,1fr)]">
			<Radio.Item
				data-slot="radio-group-item"
				className="mt-[3px] grid size-[18px] cursor-pointer place-items-center rounded-full border-2 border-muted-foreground data-[state=checked]:border-foreground"
				{...props}
			>
				<Radio.Indicator className="size-2 rounded-full bg-foreground" />
			</Radio.Item>
			<span>
				<b className="block text-lg leading-[1.35] tracking-[-0.008em]">
					{name}
				</b>
				{say && (
					<span className="block max-w-[36em] text-pretty text-muted-foreground">
						{say}
					</span>
				)}
			</span>
		</label>
	);
}

export { RadioGroup, RadioGroupItem };
