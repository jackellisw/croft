import {
	type Account,
	type Draft,
	isOther,
	provider,
	type Role,
	roleOf,
	withRole,
} from "@/setup";

// A service that Croft doesn't know. A person types all of it in one form, on the step where
// they pick their services.

/** A Form is open. It is in the draft, so it is still there after going back. */
export type Form = {
	site: string;
	values: Record<string, string>;
	/** role is empty until the person chooses one. */
	role?: Role;
	/** tried means that the person wanted to go on, so the form says what is wrong. */
	tried?: boolean;
};

type Field = Account["fields"][number];

const isProvider = (a: Account) => a.id === provider;

/** What an encrypted server listens on. Croft adds it if the address has no port. */
const usualPort = "563";
export const plainPort = "119";

/** The page asks for the port by itself. Croft takes it as a part of the address. */
const port: Field = {
	id: "port",
	name: "Port",
	note: "",
	secret: false,
	usual: usualPort,
};

/** fieldsOf are the fields of the form, in their order. */
export const fieldsOf = (a: Account): Field[] =>
	isProvider(a)
		? a.fields.flatMap((f) =>
				f.id === "address"
					? [f, port]
					: [f.id === "connections" ? { ...f, name: "Connections" } : f],
			)
		: a.fields;

/** kindOf is a word for what this account is, such as "provider". */
export const kindOf = (a: Account) => a.id.replace("usenet-", "");

/** added are the ones that the person typed, in the order in which they did. */
export const added = (draft: Draft, a: Account) =>
	(draft.sites[a.id] ?? []).filter(isOther);

const nameIn = (a: Account, site: string) => `${a.id}@${site}.`;

/** start is the form as it opens, for a new service or for one that is there. */
export function start(draft: Draft, a: Account, site?: string): Form {
	const had = added(draft, a);
	const ids = ["other", ...had.map((_, i) => `other-${i + 2}`)];
	const id = site ?? ids.find((x) => !had.includes(x)) ?? "other";
	const saved = (field: string) => draft.answers[nameIn(a, id) + field];
	const values = Object.fromEntries(
		fieldsOf(a).map((f) => [f.id, saved(f.id) ?? f.usual]),
	);
	if (isProvider(a)) {
		const [host = "", number = usualPort] = (values.address ?? "").split(":");
		values.address = host;
		values.port = number;
	}
	return { site: id, values };
}

/** roleIn is what the form shows. With a single provider there is nothing to choose. */
export function roleIn(draft: Draft, a: Account, form: Form): Role | undefined {
	const others = (draft.sites[a.id] ?? []).filter((s) => s !== form.site);
	if (!isProvider(a) || others.length === 0) return undefined;
	return form.role ?? roleOf(draft, { of: a.id, site: form.site }) ?? "backup";
}

/** touched says whether anything would be lost if the form went away. */
export function touched(draft: Draft, a: Account, form: Form): boolean {
	const { values } = start(draft, a, form.site);
	const role = roleOf(draft, { of: a.id, site: form.site }) ?? "backup";
	return (
		Object.entries(form.values).some(([id, value]) => value !== values[id]) ||
		(roleIn(draft, a, form) ?? role) !== role
	);
}

/** webAddress reads the address of a website. Nobody has to type the start of it. */
function webAddress(typed: string): URL | undefined {
	const text = /^[a-z][a-z\d+.-]*:\/\//i.test(typed)
		? typed
		: `https://${typed}`;
	return URL.canParse(text) ? new URL(text) : undefined;
}

/** clean is the address as Croft takes it. */
function clean(a: Account, typed: string): string {
	const text = typed.trim();
	if (isProvider(a)) return text.toLowerCase();
	const at = webAddress(text);
	return at ? at.origin + at.pathname.replace(/\/+$/, "") : text;
}

/** hostIn is the server in an address that Croft has taken. */
const hostIn = (a: Account, address: string) =>
	isProvider(a)
		? (address.split(":")[0] ?? "")
		: (webAddress(address)?.hostname ?? address);

const addressOf = (draft: Draft, a: Account, site: string) =>
	a.known?.find((k) => k.id === site)?.values.address ??
	draft.answers[`${nameIn(a, site)}address`] ??
	"";

/** nameOf is what a person calls a service: its name, or the server that they typed. */
export function nameOf(draft: Draft, a: Account, site: string): string {
	const known = a.known?.find((k) => k.id === site);
	if (known) return known.name;
	const address = addressOf(draft, a, site);
	const host = hostIn(a, address);
	const twice = added(draft, a).some(
		(s) => s !== site && hostIn(a, addressOf(draft, a, s)) === host,
	);
	return twice ? address.replace(/^https?:\/\//, "") : host;
}

/** Two providers on one server are one for Croft, and so are two indexers with one address. */
function isThere(draft: Draft, a: Account, form: Form, address: string) {
	const same = (one: string) =>
		isProvider(a) ? hostIn(a, clean(a, one)) : clean(a, one);
	return (draft.sites[a.id] ?? []).some(
		(s) => s !== form.site && same(addressOf(draft, a, s)) === same(address),
	);
}

function wrongServer(address: string): string {
	const scheme = address.match(/^[a-z][a-z\d+.-]*:\/\//i)?.[0];
	if (scheme) return `Leave out ${scheme}`;
	if (/\s/.test(address)) return "An address has no spaces";
	if (/:\d*$/.test(address)) return "The port has its own field";
	return /^[a-z\d]([a-z\d.-]*[a-z\d])?$/i.test(address)
		? ""
		: "Use a name such as news.example.com";
}

function wrongSite(address: string): string {
	if (/\s/.test(address)) return "An address has no spaces";
	const at = webAddress(address);
	// "https//example.com" would be a server with the name "https".
	if (!at || !/^https?:$/.test(at.protocol) || /^https?$/.test(at.hostname))
		return "Use an address such as https://example.com";
	return at.search || at.hash || at.username || at.password
		? "Only the address, without a key in it"
		: "";
}

const wrongNumber = (value: string, most: number) =>
	/^\d+$/.test(value) && Number(value) >= 1 && Number(value) <= most
		? ""
		: `A number from 1 to ${most}`;

/** wrong says in a few words what is wrong with a field, or nothing. Croft checks it all again. */
export function wrong(draft: Draft, a: Account, form: Form, f: Field): string {
	const typed = form.values[f.id] ?? "";
	const value = f.secret ? typed : typed.trim();
	if (!value) return f.optional ? "" : "Fill this in";
	if (f.id === "address")
		return (
			(isProvider(a) ? wrongServer(value) : wrongSite(value)) ||
			(isThere(draft, a, form, value) ? "You have this one already" : "")
		);
	if (f.id === "port") return wrongNumber(value, 65535);
	if (f.id === "connections") return wrongNumber(value, 500);
	return value === value.trim() ? "" : "No space at the start or the end";
}

export const isRight = (draft: Draft, a: Account, form: Form) =>
	fieldsOf(a).every((f) => !wrong(draft, a, form, f));

/** opened keeps a form in the draft, and without one it closes it. */
export const opened = (draft: Draft, a: Account, form?: Form) => {
	const { [a.id]: _, ...rest } = draft.forms;
	return { forms: form ? { ...rest, [a.id]: form } : rest };
};

/** save puts the service from a form with the others, or says in the form what is wrong. */
export function save(draft: Draft, a: Account, form: Form): Partial<Draft> {
	if (!isRight(draft, a, form))
		return opened(draft, a, { ...form, tried: true });
	const at = nameIn(a, form.site);
	const { port: number, ...values } = form.values;
	const typed = a.fields.map((f): [string, string] => {
		const value = values[f.id] ?? "";
		return [at + f.id, f.secret ? value : value.trim()];
	});
	const address = clean(a, values.address ?? "");
	const answers = {
		...draft.answers,
		...Object.fromEntries(typed),
		[`${at}address`]:
			number === undefined || Number(number) === Number(usualPort)
				? address
				: `${address}:${Number(number)}`,
	};
	const had = draft.sites[a.id] ?? [];
	const sites = {
		...draft.sites,
		[a.id]: had.includes(form.site) ? had : [...had, form.site],
	};
	const next = { ...draft, ...opened(draft, a), answers, sites };
	const role = roleIn(draft, a, form) && form.role;
	const now = roleOf(next, { of: a.id, site: form.site });
	return role && role !== now
		? { ...next, ...withRole(next, form, role) }
		: next;
}

/** without takes a service away. If it was the main one, the first of the others is that now. */
export const without = (
	draft: Draft,
	a: Account,
	site: string,
): Partial<Draft> => ({
	sites: {
		...draft.sites,
		[a.id]: (draft.sites[a.id] ?? []).filter((s) => s !== site),
	},
	...(isProvider(a) && draft.main === site && { main: undefined }),
	// Croft knows nothing else about this one, so nothing of it stays behind.
	...(isOther(site) && {
		answers: Object.fromEntries(
			Object.entries(draft.answers).filter(
				([id]) => !id.startsWith(nameIn(a, site)),
			),
		),
	}),
});

/** goOn closes the forms that nobody typed in. The others stay, and say what to do. */
export function goOn(draft: Draft, accounts: Account[]) {
	const open = accounts.flatMap((a) => {
		const form = draft.forms[a.id];
		return form ? [{ a, form }] : [];
	});
	const half = open.filter(({ a, form }) => touched(draft, a, form));
	const forms = { ...draft.forms };
	for (const { a } of open) delete forms[a.id];
	for (const { a, form } of half) forms[a.id] = { ...form, tried: true };
	return { stopped: half[0]?.a, forms };
}

/** forgotten is the draft without anything that the person typed. */
export const forgotten = (draft: Draft): Draft => ({
	...draft,
	typed: {},
	answers: {},
	forms: {},
	// A service that Croft doesn't know is nothing but what the person typed.
	sites: Object.fromEntries(
		Object.entries(draft.sites).map(([id, sites]) => [
			id,
			sites.filter((s) => !isOther(s)),
		]),
	),
});
