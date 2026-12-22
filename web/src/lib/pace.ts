import { Feather, Gauge, type LucideIcon, Zap } from "lucide-react";

/** How much of the server the apps may use to play films fast. */
export type Pace = "fastest" | "balanced" | "light";

export const paces: {
	id: Pace;
	name: string;
	line: string;
	Icon: LucideIcon;
}[] = [
	{
		id: "fastest",
		name: "Fastest",
		line: "Uses the memory and disk you have",
		Icon: Zap,
	},
	{
		id: "balanced",
		name: "Balanced",
		line: "Leaves room for other things",
		Icon: Gauge,
	},
	{
		id: "light",
		name: "Light",
		line: "For a Raspberry Pi or an old PC",
		Icon: Feather,
	},
];

export const paceName = (id: Pace) =>
	paces.find((p) => p.id === id)?.name ?? id;

export const fitsNote = "Fits this server";
