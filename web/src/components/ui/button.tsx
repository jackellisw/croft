import type * as React from "react";
import { cn } from "@/lib/utils";

// Croft has one kind of button. It is underlined text, never a box.
function Button({ className, ...props }: React.ComponentProps<"button">) {
	return (
		<button
			type="button"
			data-slot="button"
			className={cn(
				"cursor-pointer py-2.5 text-left underline decoration-1 underline-offset-[5px] hover:decoration-2 disabled:cursor-default disabled:no-underline",
				className,
			)}
			{...props}
		/>
	);
}

export { Button };
