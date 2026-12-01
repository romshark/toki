import type { Reader } from "./tokibundle/bundle_gen.js";

/**
 * defineOrderSummary defines <order-summary items="3" amount="1234.5"
 * currency="EUR" position="2">, which sums up an order in the language of tr.
 */
export function defineOrderSummary(tr: Reader): void {
	customElements.define("order-summary", class extends HTMLElement {
		connectedCallback(): void {
			const items = Number(this.getAttribute("items") ?? 0);
			const total = {
				amount: Number(this.getAttribute("amount") ?? 0),
				currency: this.getAttribute("currency") ?? "EUR",
			};
			const position = Number(this.getAttribute("position") ?? 1);

			const summary = document.createElement("p");
			// The number of items in the order and their total price.
			summary.textContent = tr.t("{# items} for {currency}", items, total);
			const queue = document.createElement("p");
			// The position of the order in the queue of orders to ship, as 2nd.
			queue.textContent = tr.t("Your order is {ordinal} in line to ship", position);
			this.replaceChildren(summary, queue);
		}
	});
}
