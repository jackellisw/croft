import { BookOpen, Film, type LucideIcon, Music, Tv } from "lucide-react";
import type { Kind } from "@/model";

/** What to call each kind, and its picture. */
export const kinds: Record<
	Kind,
	{ name: string; one: string; many: string; Icon: LucideIcon }
> = {
	tv: { name: "TV", one: "show", many: "shows", Icon: Tv },
	film: { name: "Films", one: "film", many: "films", Icon: Film },
	music: { name: "Music", one: "album", many: "albums", Icon: Music },
	book: { name: "Books", one: "book", many: "books", Icon: BookOpen },
};

/** An address names what is picked with its kind, because a film and a show can have the same title. */
export const pickOf = (kind: Kind, title: string) => `${kind}/${title}`;

/** wantedIn is what an address asks for. A title that somebody typed has no kind. */
export function wantedIn(pick: string): { kind: Kind | ""; title: string } {
	const [, kind, title] = pick.match(/^(tv|film|music|book)\/(.+)$/) ?? [];
	return kind && title
		? { kind: kind as Kind, title }
		: { kind: "", title: pick };
}
