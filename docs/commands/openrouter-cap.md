# goblins openrouter-cap

`goblins openrouter-cap [<monthly-usd> <task-usd> | off]`

Say the dollars goblins may spend over OpenRouter, as the home's `config/fleet.json` sets them in `openrouter_cap`, set them there, keeping every other setting in the file, or take them out with `off`.
The first amount is the month's cap: once the key's spend this month, as OpenRouter counts it, reaches it, the lane table's [last resort lane](../contract/dispatch.md#model-routing) takes no work, `goblins spawn` refuses it, and a queued start that only it could take waits.
The second is one task's: once a live Pi goblin's session has spent it, the supervisor tells that goblin once to stop at a safe point and ask with `goblins notify --blocked` whether to go on.
With no cap set the last resort lane takes no work at all, so the fleet spends nothing over OpenRouter until the Overlord names the amount.
The key is the one the lane's Pi profile reads, from Pi's own sign-in or the environment, and none ships with the product.
It is the Supreme Overlord's setting, which you change on his word, and a goblin's or a gate agent's terminal, or an agent session that is not [the CEO's own](../contract/supervision.md#the-ceos-own-session), can read it but never change it.
