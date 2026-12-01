import type { Gender, Reader } from "./tokibundle/bundle_gen.js";

/**
 * defineTeamMember defines <team-member name="Ada" gender="female"
 * joined="2026-03-02">, which announces a new member of the team in the language
 * of tr. Some languages word the announcement by the gender of the member.
 */
export function defineTeamMember(tr: Reader): void {
	customElements.define("team-member", class extends HTMLElement {
		connectedCallback(): void {
			const name = {
				value: this.getAttribute("name") ?? "",
				gender: (this.getAttribute("gender") ?? "neutral") as Gender,
			};
			const joined = new Date(this.getAttribute("joined") ?? Date.now());
			const p = document.createElement("p");
			// Announces a new member of the team and the day the member joined.
			p.textContent = tr.t("{name} joined the team on {date-long}", name, joined);
			this.replaceChildren(p);
		}
	});
}
