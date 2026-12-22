import icon from "../../../assets/icon.svg?url";

/** Croft's mark, the same file as the icon in the browser tab. */
export function Mark({ className }: { className?: string }) {
	return <img src={icon} alt="" className={className} />;
}
