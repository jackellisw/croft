import { cn } from "@/lib/utils";
import type { Storage } from "@/model";

/** The colours of the parts of a bar, the first one strongest. */
export const shades = ["bg-accent", "bg-accent/55", "bg-accent/30"];

type Disk = Storage["disks"][number];

export function DiskBar({
	disk: { used, free },
	className,
}: {
	disk: Disk;
	className?: string;
}) {
	return (
		<div
			aria-hidden
			className={cn("overflow-hidden rounded-full bg-raised", className)}
		>
			<div
				className={cn("h-full bg-accent", used > 0 && "min-w-1.5")}
				style={{ width: `${(used / Math.max(used + free, 1)) * 100}%` }}
			/>
		</div>
	);
}
