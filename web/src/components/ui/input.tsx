import type * as React from "react";
import { cn } from "@/lib/utils";

// A field is a tinted line to write on. A wrong answer makes the line thicker,
// because red is only for what is broken in the stack.
function Input({ className, ...props }: React.ComponentProps<"input">) {
	return (
		<input
			data-slot="input"
			className={cn(
				"mt-1 h-11 w-full rounded-t-sm border-muted-foreground border-b-2 bg-accent px-2.5 aria-invalid:border-foreground aria-invalid:border-b-4",
				className,
			)}
			{...props}
		/>
	);
}

export { Input };
