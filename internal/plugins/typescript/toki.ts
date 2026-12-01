// The runtime of the bundle. Its types check the TIKs and arguments of Reader.t
// as the source code is written, and its readers write the messages of the
// catalogs.

/**
 * Gender is the grammatical gender of what a {@link TString} names, a person or
 * a thing. Translations choose their wording by it: "male" picks the male option,
 * "female" the female one and "neutral" the other one, which covers the remaining
 * genders, such as neuter.
 */
export type Gender = "neutral" | "male" | "female";

/** TString is a string with the gender of what it names: the argument of a {name}. */
export interface TString {
	readonly value: string;
	readonly gender: Gender;
}

/** Currency is an amount of money in a currency: the argument of a {currency}. */
export interface Currency {
	readonly amount: number;

	/** currency is the ISO 4217 code of the currency, as "EUR". */
	readonly currency: string;
}

/**
 * Placeholders maps each placeholder of a TIK to the type of its argument.
 * "#" stands for the {# ...} of a cardinal plural.
 */
export interface Placeholders {
	text: string;
	name: TString;
	integer: number;
	number: number;
	"#": number;
	ordinal: number;
	"date-full": Date;
	"date-long": Date;
	"date-medium": Date;
	"date-short": Date;
	"time-full": Date;
	"time-long": Date;
	"time-medium": Date;
	"time-short": Date;
	currency: Currency;
}

/**
 * Args is the tuple of the types of the arguments of the TIK T, in the order of
 * its placeholders. The argument of an unknown or unclosed placeholder has a type
 * that names the error, which no value has.
 */
export type Args<T extends string, A extends unknown[] = []> =
	T extends `${infer Head}{${infer Rest}`
		? Escaped<Head> extends true
			? Args<Rest, A>
			: Rest extends `#${infer After}`
				? Args<After, [...A, Placeholders["#"]]>
				: Rest extends `${infer P}}${infer After}`
					? Args<After, [...A, P extends keyof Placeholders
						? Placeholders[P]
						: { error: `unknown placeholder {${P}}` }]>
					: [...A, { error: "unclosed placeholder" }]
		: A;

/** Escaped is true if S ends with an odd number of backslashes. */
type Escaped<S extends string> = S extends `${infer P}\\`
	? Escaped<P> extends true ? false : true
	: false;

/**
 * TIK is T if T is the type of a string constant, which a TIK must be,
 * and otherwise the type of the error.
 */
export type TIK<T extends string> = string extends T
	? "error: a TIK must be a string constant"
	: IsUnion<T> extends true
		? "error: a TIK must be a single string constant"
		: T;

type IsUnion<T> = [T] extends [UnionToIntersection<T>] ? false : true;

type UnionToIntersection<U> =
	(U extends unknown ? (u: U) => void : never) extends (i: infer I) => void
		? I
		: never;

/** Reader writes the messages of a locale. */
export interface Reader {
	/** locale is the BCP 47 locale of the messages. */
	readonly locale: string;

	/**
	 * t returns the message of tik with args in place of its placeholders.
	 * tik must be a string constant, which toki generate finds in the source code.
	 */
	t<const T extends string>(tik: TIK<T>, ...args: Args<T>): string;
}

/** Message returns the message of a TIK with the arguments a. */
export type Message = (a: readonly unknown[], f: Formatter) => string;

/** Catalog holds the messages of a locale. Each catalog file exports one. */
export interface Catalog {
	/** locale is the BCP 47 locale of the messages. */
	readonly locale: string;

	/** fallback is the catalog of the default locale, which the reader of this
	 * catalog falls back to for the messages that this catalog lacks. */
	readonly fallback?: Catalog;

	/** messages maps each TIK to its message. */
	readonly messages: { readonly [tik: string]: Message };
}

/** Style is the style of a date or a time. */
export type Style = "full" | "long" | "medium" | "short";

/** Formatter writes the arguments of the messages of a locale. */
export class Formatter {
	readonly #locale: string;
	readonly #cardinal: Intl.PluralRules;
	readonly #ordinal: Intl.PluralRules;
	readonly #dates = new Map<string, Intl.DateTimeFormat>();
	readonly #currencies = new Map<string, Intl.NumberFormat>();

	constructor(locale: string) {
		this.#locale = locale;
		this.#cardinal = new Intl.PluralRules(locale);
		this.#ordinal = new Intl.PluralRules(locale, { type: "ordinal" });
	}

	/**
	 * text returns the text of v, the argument of a {text} or a {name},
	 * or the string of another argument that a translation writes as text.
	 */
	text(v: unknown): string {
		if (typeof v === "object" && v !== null && "value" in v) {
			return String(v.value);
		}
		return String(v);
	}

	/** gender returns the gender of v, the argument of a {name}. */
	gender(v: unknown): Gender {
		return typeof v === "string" ? "neutral" : (v as TString).gender;
	}

	/** number returns the number v minus offset. */
	number(v: unknown, offset = 0): string {
		return String((v as number) - offset);
	}

	/** integer returns the integer part of the number v. */
	integer(v: unknown): string {
		return String(Math.trunc(v as number));
	}

	/** cardinal returns the cardinal plural category of the number v minus offset. */
	cardinal(v: unknown, offset = 0): string {
		return this.#cardinal.select((v as number) - offset);
	}

	/** ordinal returns the ordinal plural category of the number v minus offset. */
	ordinal(v: unknown, offset = 0): string {
		return this.#ordinal.select((v as number) - offset);
	}

	/** date returns the date of v, a Date, in style. */
	date(v: unknown, style: Style): string {
		return this.#dateTime("d" + style, { dateStyle: style }).format(v as Date);
	}

	/** time returns the time of day of v, a Date, in style. */
	time(v: unknown, style: Style): string {
		return this.#dateTime("t" + style, { timeStyle: style }).format(v as Date);
	}

	/** currency returns the amount of money v, a {@link Currency}. */
	currency(v: unknown): string {
		const c = v as Currency;
		let f = this.#currencies.get(c.currency);
		if (!f) {
			f = new Intl.NumberFormat(this.#locale, {
				style: "currency",
				currency: c.currency,
			});
			this.#currencies.set(c.currency, f);
		}
		return f.format(c.amount);
	}

	#dateTime(key: string, options: Intl.DateTimeFormatOptions): Intl.DateTimeFormat {
		let f = this.#dates.get(key);
		if (!f) {
			f = new Intl.DateTimeFormat(this.#locale, options);
			this.#dates.set(key, f);
		}
		return f;
	}
}

/**
 * MissingTranslation returns the text of a TIK that the catalog of the default
 * locale lacks: a TIK that toki generate hasn't added to the catalogs yet.
 */
export type MissingTranslation = (
	locale: string,
	tik: string,
	args: readonly unknown[],
) => string;

let missingTranslation: MissingTranslation = (locale, tik) => {
	throw new Error(`toki: missing translation for TIK ${JSON.stringify(tik)} (${locale})`);
};

/**
 * setMissingTranslation sets the function that returns the text of a TIK that
 * the catalog of the default locale lacks. By default, it throws.
 */
export function setMissingTranslation(f: MissingTranslation): void {
	missingTranslation = f;
}

class CatalogReader implements Reader {
	readonly locale: string;
	readonly #catalog: Catalog;
	readonly #formatter: Formatter;
	readonly #fallback: CatalogReader | undefined;

	constructor(catalog: Catalog) {
		this.locale = catalog.locale;
		this.#catalog = catalog;
		this.#formatter = new Formatter(catalog.locale);
		if (catalog.fallback) {
			this.#fallback = new CatalogReader(catalog.fallback);
		}
	}

	t<const T extends string>(tik: TIK<T>, ...args: Args<T>): string {
		return this.#message(tik, args);
	}

	#message(tik: string, args: readonly unknown[]): string {
		const messages = this.#catalog.messages;
		if (Object.hasOwn(messages, tik)) {
			return messages[tik]!(args, this.#formatter);
		}
		if (this.#fallback) {
			return this.#fallback.#message(tik, args);
		}
		return missingTranslation(this.locale, tik, args);
	}
}

/** Loaders maps each locale to the function that imports its catalog file. */
export interface Loaders {
	readonly [locale: string]: () => Promise<{ readonly default: Catalog }>;
}

/** Bundle holds the catalogs of a bundle, which it imports as readers need them. */
export class Bundle {
	/** defaultLocale is the locale of the TIKs. */
	readonly defaultLocale: string;

	/** locales lists the locales of the catalogs. */
	readonly locales: readonly string[];

	readonly #loaders: Loaders;
	readonly #readers = new Map<string, Promise<Reader>>();

	constructor(defaultLocale: string, loaders: Loaders) {
		this.defaultLocale = defaultLocale;
		this.locales = Object.keys(loaders);
		this.#loaders = loaders;
	}

	/**
	 * match returns the reader of the catalog that best matches locales,
	 * which lists BCP 47 locales in the order of preference,
	 * as navigator.languages does. Without a match, it returns the reader
	 * of the default locale.
	 */
	match(...locales: readonly string[]): Promise<Reader> {
		const locale = this.#best(locales);
		let r = this.#readers.get(locale);
		if (!r) {
			r = this.#loaders[locale]!().then((m) => new CatalogReader(m.default));
			this.#readers.set(locale, r);
		}
		return r;
	}

	/** best returns the locale of the catalog that best matches locales. */
	#best(locales: readonly string[]): string {
		for (const l of locales) {
			let tag: string;
			try {
				tag = Intl.getCanonicalLocales(l)[0] ?? "";
			} catch {
				continue; // Not a BCP 47 locale.
			}
			// Fall back from the locale to its parents, as from de-CH to de.
			for (;;) {
				const match = this.locales.find((c) => c.toLowerCase() === tag.toLowerCase());
				if (match) {
					return match;
				}
				const i = tag.lastIndexOf("-");
				if (i < 0) {
					break;
				}
				tag = tag.slice(0, i);
			}
		}
		return this.defaultLocale;
	}
}
