import { match } from "./tokibundle/bundle_gen.js";
import { defineInboxCounter } from "./inbox-counter.js";
import { defineOrderSummary } from "./order-summary.js";
import { defineTeamMember } from "./team-member.js";

// The server wrote the page in the language of its lang attribute,
// which the web components write their texts in as well.
const tr = await match(document.documentElement.lang);

defineInboxCounter(tr);
defineTeamMember(tr);
defineOrderSummary(tr);
