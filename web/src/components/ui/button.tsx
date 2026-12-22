import { Slot } from "radix-ui";
import type { ComponentProps } from "react";
import { cn } from "@/lib/utils";

const looks = {
	primary: "bg-accent text-on-accent hover:bg-accent-hover",
	secondary: "border border-line-strong bg-raised/50 text-ink hover:bg-raised",
	ghost: "text-soft hover:bg-raised hover:text-ink",
};

const sizes = {
	sm: "h-8 px-3 text-sm",
	md: "h-9 px-3.5 text-base",
	lg: "h-11 px-5 text-lg",
	icon: "size-8",
};

export type ButtonProps = ComponentProps<"button"> & {
	look?: keyof typeof looks;
	size?: keyof typeof sizes;
	asChild?: boolean;
};

export function Button({
	look = "secondary",
	size = "md",
	asChild,
	className,
	...props
}: ButtonProps) {
	const Tag = asChild ? Slot.Root : "button";
	return (
		<Tag
			type={asChild ? undefined : "button"}
			className={cn(
				"inline-flex shrink-0 select-none items-center justify-center gap-1.5 whitespace-nowrap rounded-control font-medium transition-colors duration-100 disabled:pointer-events-none disabled:opacity-45 aria-disabled:opacity-45 max-md:min-h-11 [&_svg]:size-4 [&_svg]:shrink-0",
				size === "icon" && "max-md:min-w-11",
				looks[look],
				sizes[size],
				className,
			)}
			{...props}
		/>
	);
}
