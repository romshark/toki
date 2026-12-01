import type { Reader } from "./tokibundle/bundle_gen.js";

/**
 * defineInboxCounter defines <inbox-counter count="1">, which shows the number
 * of unread messages, and buttons that change it, in the language of tr.
 */
export function defineInboxCounter(tr: Reader): void {
	customElements.define("inbox-counter", class extends HTMLElement {
		#count = 0;

		connectedCallback(): void {
			this.#count = Number(this.getAttribute("count") ?? 0);
			this.#render();
		}

		#render(): void {
			const status = document.createElement("p");
			// The number of messages in the inbox that the user hasn't read.
			status.textContent = tr.t("You have {# unread messages}", this.#count);

			const read = document.createElement("button");
			// A button that marks a message of the inbox as read.
			read.textContent = tr.t("Read a message");
			read.disabled = this.#count === 0;
			read.onclick = () => this.#set(this.#count - 1);

			const receive = document.createElement("button");
			// A button that adds an unread message to the inbox.
			receive.textContent = tr.t("Receive a message");
			receive.onclick = () => this.#set(this.#count + 1);

			this.replaceChildren(status, read, receive);
		}

		#set(count: number): void {
			this.#count = count;
			this.#render();
		}
	});
}
