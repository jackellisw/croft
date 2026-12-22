import { useStore } from "@/lib/store";

export function Toast() {
	const { message } = useStore();
	return (
		<div
			role="status"
			className="pointer-events-none fixed inset-x-0 bottom-20 z-50 flex justify-center px-4 md:bottom-6"
		>
			{message && (
				<p className="animate-rise-in rounded-full bg-ink px-4 py-2.5 font-medium text-canvas text-sm shadow-float">
					{message}
				</p>
			)}
		</div>
	);
}
