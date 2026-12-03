---
name: design-method
description: Use when a task designs or redesigns a front end, on the web or on iOS - a mock-up, a redesign, a landing page, a website, a page or an app screen. Runs the whole method in order - real Mobbin references, a live teardown, the product's own design system, concept pictures, critics at phone, tablet and desktop sizes, and a final guidelines review - by loading the skills it names.
---

# design-method

Every front-end design, a website or an iOS app screen, runs these six steps in order.
This skill only routes: each step loads the skill it names, and that skill's own file holds the details.

## Before you start

Check each step's skill, connector or key below, then report in one block what works, what is missing, and which step goes blind.
A blind step is reported as blind and skipped, never filled from memory or made up: no reference you did not open, no token you did not measure, no picture you did not generate, no critic's pass you did not get.
Ask for what is missing in your report, and go on with the steps that can see.

Whenever this method asks the user to act, on a card, a review page or in a message, write the action as numbered steps, one action each, never a block of text.
On a step card that is one `--step` per click, as the `step-card` skill shows.

## 1. References

Uses: the Mobbin connector and its search skill.

- Search Mobbin by the product's nearest premium domains: sections for the web, screens and flows for iOS.
- Drop results from another domain.
- Cite each reference with its Mobbin link and the real product's own address, and open that address live to check it.

Missing: with no Mobbin connector, or a sign-in only the user can give (see `step-card`), the references step goes blind.
Name no reference you did not open.

## 2. Teardown

Uses: `reverse-engineer-ui`, `reverse-engineer-site`.

- Run `reverse-engineer-ui` on each live reference site: computed tokens, type and spacing scales, component specs with their states, and motion with its real easing, captured at phone, tablet and desktop widths.
- Run `reverse-engineer-site` on it for its page structure.
- Study an iOS reference from its Mobbin screens, which are its only live source.

Missing: without `reverse-engineer-ui` or its browser, the teardown step goes blind for tokens, states and motion; without `reverse-engineer-site` or its crawler, it goes blind for page structure.

## 3. System

Uses: `design-system`, `ui-ux-pro-max`, `ui-styling`.

- Build or extend the product's own design system with `design-system`: primitive, semantic and component tokens.
- Use `ui-ux-pro-max` for style, palette, font pairing and UX rules, and `ui-styling` for the components.
- When the product already has a look the user likes, extend it; do not replace it.

Missing: the system step goes blind for what the absent skill covers: tokens without `design-system`, style, palette, type and UX rules without `ui-ux-pro-max`, components without `ui-styling`.

## 4. Concepts

Uses: OpenRouter, with the user's own `OPENROUTER_API_KEY`.

- Read the live models list at `https://openrouter.ai/api/v1/models` and take the newest GPT image model in it, one whose output includes images.
  Never pick a model from memory.
- Give it the reference pictures and teardown captures as input images, with the brand's palette, type and words.
- State a spend cap before the first call, keep a running total from each response's usage, and stop at the cap.
- Concepts set the direction only: they never stand in for the product's real photos.

Missing: with no key in your terminal, the concepts step goes blind.
Never borrow, paste, ship or default a key: ask for the user's own, by name and never by value, the way your instructions say to ask for a credential.

## 5. Build and verify

Uses: `design-loop`.

- Build each piece through `design-loop`, with a brief, a system and a craft critic for it, each in a fresh context.
- Judge every piece at phone, tablet and desktop widths: 390, 768 and 1440 pixels for the web.
  For an iOS screen, judge it at the smallest and largest phone the app supports, and on a tablet when the app supports one.
- A piece passes only when all three critics pass it at every size.

Missing: follow `design-loop`'s own preflight, which names the critic that goes blind.
With no way to render the pages at each size, the craft critic is blind, and no piece passes.

## 6. Final gate

Uses: `web-design-guidelines`.

- Run `web-design-guidelines` on every built web page, and fix every finding before you call the design done.

Missing: without it, the final gate is blind: say so in your report, and do not report the design as passed.

## Deliver

Hand over the references with both their addresses, the teardown captures, the system's tokens, the concepts with their total spend, each piece's critic verdicts at each size, and the guidelines findings with their fixes.
List every blind step with what it missed.
